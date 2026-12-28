#define _GNU_SOURCE

#include "wl.h"
#include "xdg-shell-client-protocol.h"
#include "xdg-decoration-client-protocol.h"
#include "primary-selection-client-protocol.h"

#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <linux/input-event-codes.h>
#include <linux/memfd.h>
#include <poll.h>
#include <pthread.h>
#include <stdarg.h>
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>
#include <wayland-client.h>
#include <wayland-cursor.h>
#include <xkbcommon/xkbcommon.h>

#define MAX_DIMENSION 16384
#define MAX_BUFFER_BYTES (256 * 1024 * 1024)
#define MAX_BUFFERS 8
#define MAX_PASTE_BYTES (16 * 1024 * 1024)
#define PASTE_TIMEOUT_MS 10000
#define MAX_WHEEL_STEPS 32
#define MAX_SCALE 16
#define MAX_TRANSFERS 8
#define TRANSFER_TIMEOUT_MS 5000

enum {
	WL_EVENT_KEY = 0,
	WL_EVENT_MOUSE = 1,
	WL_EVENT_RESIZE = 2,
	WL_EVENT_EXPOSE = 3,
	WL_EVENT_CLOSE = 4,
	WL_EVENT_FOCUS = 5,
	WL_EVENT_PASTE = 6,
};

enum {
	MOD_SHIFT = 1 << 0,
	MOD_CTRL = 1 << 1,
	MOD_ALT = 1 << 2,
	MOD_SUPER = 1 << 3,
};

enum {
	MOUSE_PRESS = 0,
	MOUSE_RELEASE = 1,
	MOUSE_MOTION = 2,
};

typedef struct WlBuffer WlBuffer;
typedef struct WlOutput WlOutput;
typedef struct WlOffer WlOffer;
typedef struct WlSelection WlSelection;
typedef struct WlTransfer WlTransfer;

typedef struct {
	int fd;
	unsigned char *data;
	size_t len;
	size_t cap;
	int64_t deadline;
} WlPaste;

struct WlTransfer {
	int fd;
	char *data;
	size_t len;
	size_t offset;
	int64_t deadline;
	WlTransfer *next;
};

struct WlBuffer {
	WlWindow *window;
	struct wl_buffer *buffer;
	unsigned char *data;
	size_t size;
	int width;
	int height;
	int stride;
	int scale; // scale at which the pending pixels were rendered
	bool busy;
	WlBuffer *next;
};

struct WlOutput {
	struct wl_output *output;
	uint32_t name;
	WlWindow *window;
	int scale;
	bool entered;
	WlOutput *next;
};

struct WlOffer {
	int kind; /* 0 clipboard, 1 primary */
	struct wl_data_offer *data_offer;
	struct zwp_primary_selection_offer_v1 *primary_offer;
	unsigned mime; /* 1 text/plain;charset=utf-8, 2 UTF8_STRING, 4 text/plain */
	WlOffer *next;
};

struct WlSelection {
	WlWindow *window;
	int kind;
	struct wl_data_source *data_source;
	struct zwp_primary_selection_source_v1 *primary_source;
	char *text;
	size_t len;
};

typedef struct WlQueuedEvent {
	WlEvent ev;
	struct WlQueuedEvent *next;
} WlQueuedEvent;

struct WlWindow {
	pthread_mutex_t mu;
	uintptr_t handle;
	bool closed;
	bool configured;
	bool maximized;
	int logical_width;
	int logical_height;
	int pending_logical_width;
	int pending_logical_height;
	int width;
	int height;
	int scale;

	struct wl_display *display;
	struct wl_registry *registry;
	struct wl_compositor *compositor;
	struct wl_shm *shm;
	struct xdg_wm_base *wm_base;
	struct wl_surface *surface;
	struct xdg_surface *xdg_surface;
	struct xdg_toplevel *toplevel;
	struct zxdg_decoration_manager_v1 *decoration_manager;
	struct zxdg_toplevel_decoration_v1 *decoration;
	bool server_side_decoration;
	struct wl_seat *seat;
	uint32_t seat_name;
	struct wl_keyboard *keyboard;
	struct wl_pointer *pointer;
	struct wl_data_device_manager *data_manager;
	struct wl_data_device *data_device;
	struct zwp_primary_selection_device_manager_v1 *primary_manager;
	struct zwp_primary_selection_device_v1 *primary_device;

	WlOutput *outputs;
	WlBuffer *buffers;
	WlBuffer *pending_buffer;
	bool frame_pending;
	bool waiting_for_buffer;
	bool have_damage;
	int damage_x;
	int damage_y;
	int damage_w;
	int damage_h;
	struct wl_callback *frame_callback;

	struct xkb_context *xkb_context;
	struct xkb_keymap *keymap;
	struct xkb_state *xkb_state;
	xkb_mod_index_t shift_mod;
	xkb_mod_index_t ctrl_mod;
	xkb_mod_index_t alt_mod;
	xkb_mod_index_t super_mod;
	int repeat_rate;
	int repeat_delay;
	bool repeat_active;
	uint32_t repeat_key;
	int64_t repeat_next;

	uint32_t serial;
	uint32_t pointer_serial;
	bool selection_pending[2];
	bool pointer_inside;
	double pointer_x;
	double pointer_y;
	double axis_value[2];
	int axis_discrete[2];
	bool axis_seen[2];
	struct wl_cursor_theme *cursor_theme;
	struct wl_surface *cursor_surface;

	WlOffer *offers;
	WlOffer *dnd_offer;
	WlOffer *selection_offer[2];
	WlSelection *selection_source[2];
	WlPaste paste[2];
	uint64_t paste_generation[2];
	WlTransfer *transfers;
	int transfer_count;
	WlQueuedEvent *event_head, *event_tail;
	int event_count;
};

static int64_t monotonic_ms(void) {
	struct timespec ts;
	if (clock_gettime(CLOCK_MONOTONIC, &ts) != 0) return 0;
	return (int64_t)ts.tv_sec * 1000 + ts.tv_nsec / 1000000;
}

static void set_error(char **err, const char *fmt, ...) {
	if (!err || *err) return;
	va_list ap;
	va_start(ap, fmt);
	va_list copy;
	va_copy(copy, ap);
	int n = vsnprintf(NULL, 0, fmt, copy);
	va_end(copy);
	if (n >= 0) {
		*err = malloc((size_t)n + 1);
		if (*err) vsnprintf(*err, (size_t)n + 1, fmt, ap);
	}
	va_end(ap);
}

static void send_event(WlWindow *w, WlEvent *ev) {
	// Coalesce geometry within a Wayland dispatch without moving it across input.
	if (ev->event_type == WL_EVENT_RESIZE && w->event_tail &&
	    w->event_tail->ev.event_type == WL_EVENT_RESIZE) {
		w->event_tail->ev.width = ev->width;
		w->event_tail->ev.height = ev->height;
		return;
	}
	if (w->event_count >= 1024 && (ev->event_type == WL_EVENT_RESIZE ||
	    (ev->event_type == WL_EVENT_MOUSE && ev->action == MOUSE_MOTION))) return;
	WlQueuedEvent *q = calloc(1, sizeof(*q));
	if (!q) return;
	q->ev = *ev;
	if (ev->data && ev->data_len > 0) {
		q->ev.data = malloc((size_t)ev->data_len);
		if (!q->ev.data) { free(q); return; }
		memcpy(q->ev.data, ev->data, (size_t)ev->data_len);
	}
	if (w->event_tail) w->event_tail->next = q; else w->event_head = q;
	w->event_tail = q;
	w->event_count++;
}

void wl_window_dispatch_events(WlWindow *w) {
	if (!w) return;
	// Clipboard requests can also enqueue events from the UI thread. Detach
	// the batch under lock, then call Go with no native locks held.
	pthread_mutex_lock(&w->mu);
	WlQueuedEvent *q = w->event_head;
	w->event_head = w->event_tail = NULL;
	w->event_count = 0;
	pthread_mutex_unlock(&w->mu);
	while (q) {
		WlQueuedEvent *next = q->next;
		goWlEvent(w->handle, &q->ev);
		free(q->ev.data);
		free(q);
		q = next;
	}
}

static void send_simple(WlWindow *w, int type) {
	WlEvent ev;
	memset(&ev, 0, sizeof(ev));
	ev.event_type = type;
	send_event(w, &ev);
}

static void publish_selections(WlWindow *w) {
	if (w->serial == 0) return;
	for (int kind = 0; kind < 2; kind++) {
		if (!w->selection_pending[kind] || !w->selection_source[kind]) continue;
		WlSelection *selection = w->selection_source[kind];
		if (kind == 0 && w->data_device && selection->data_source) {
			wl_data_device_set_selection(w->data_device, selection->data_source, w->serial);
			w->selection_pending[kind] = false;
		} else if (kind == 1 && w->primary_device && selection->primary_source) {
			zwp_primary_selection_device_v1_set_selection(w->primary_device, selection->primary_source, w->serial);
			w->selection_pending[kind] = false;
		}
	}
}

static void send_resize(WlWindow *w) {
	WlEvent ev;
	memset(&ev, 0, sizeof(ev));
	ev.event_type = WL_EVENT_RESIZE;
	ev.width = w->width;
	ev.height = w->height;
	send_event(w, &ev);
}

static void send_expose(WlWindow *w) {
	WlEvent ev;
	memset(&ev, 0, sizeof(ev));
	ev.event_type = WL_EVENT_EXPOSE;
	ev.width = w->width;
	ev.height = w->height;
	send_event(w, &ev);
}

static uint32_t current_mods(WlWindow *w) {
	if (!w->xkb_state) return 0;
	uint32_t mods = 0;
	struct {
		xkb_mod_index_t index;
		uint32_t bit;
	} entries[] = {
		{w->shift_mod, MOD_SHIFT},
		{w->ctrl_mod, MOD_CTRL},
		{w->alt_mod, MOD_ALT},
		{w->super_mod, MOD_SUPER},
	};
	for (size_t i = 0; i < sizeof(entries) / sizeof(entries[0]); i++) {
		if (entries[i].index != XKB_MOD_INVALID &&
		    xkb_state_mod_index_is_active(w->xkb_state, entries[i].index,
		                                    XKB_STATE_MODS_EFFECTIVE) > 0) {
			mods |= entries[i].bit;
		}
	}
	return mods;
}

static int key_code(xkb_keysym_t sym) {
	switch (sym) {
	case XKB_KEY_Up: return 1;
	case XKB_KEY_Down: return 2;
	case XKB_KEY_Left: return 3;
	case XKB_KEY_Right: return 4;
	case XKB_KEY_Home: return 5;
	case XKB_KEY_End: return 6;
	case XKB_KEY_Page_Up: return 7;
	case XKB_KEY_Page_Down: return 8;
	case XKB_KEY_Insert: return 9;
	case XKB_KEY_Delete: return 10;
	case XKB_KEY_Return:
	case XKB_KEY_KP_Enter: return 11;
	case XKB_KEY_BackSpace: return 12;
	case XKB_KEY_Tab:
	case XKB_KEY_ISO_Left_Tab: return 13;
	case XKB_KEY_Escape: return 14;
	case XKB_KEY_F1: return 15;
	case XKB_KEY_F2: return 16;
	case XKB_KEY_F3: return 17;
	case XKB_KEY_F4: return 18;
	case XKB_KEY_F5: return 19;
	case XKB_KEY_F6: return 20;
	case XKB_KEY_F7: return 21;
	case XKB_KEY_F8: return 22;
	case XKB_KEY_F9: return 23;
	case XKB_KEY_F10: return 24;
	case XKB_KEY_F11: return 25;
	case XKB_KEY_F12: return 26;
	default: return 0;
	}
}

static void emit_key(WlWindow *w, uint32_t key, bool pressed) {
	WlEvent ev;
	memset(&ev, 0, sizeof(ev));
	ev.event_type = WL_EVENT_KEY;
	ev.pressed = pressed;
	ev.mods = current_mods(w);
	if (w->xkb_state && key <= UINT32_MAX - 8) {
		xkb_keycode_t code = (xkb_keycode_t)key + 8;
		xkb_keysym_t sym = xkb_state_key_get_one_sym(w->xkb_state, code);
		ev.key = key_code(sym);
		uint32_t r = xkb_state_key_get_utf32(w->xkb_state, code);
		if (r <= 0x10ffff && !(r >= 0xd800 && r <= 0xdfff)) ev.rune = r;
		int n = xkb_state_key_get_utf8(w->xkb_state, code, ev.text, sizeof(ev.text));
		if (n > 0 && n < (int)sizeof(ev.text)) {
			ev.text_len = n;
		} else {
			ev.text[0] = '\0';
		}
		/* Preserve the unmodified ASCII keysym for application shortcuts. */
		if ((ev.mods & MOD_CTRL) && sym >= 32 && sym <= 126) ev.rune = (uint32_t)sym;
	}
	send_event(w, &ev);
}

static int clamp_dimension(int value, int fallback) {
	if (value <= 0) return fallback;
	if (value > MAX_DIMENSION) return MAX_DIMENSION;
	return value;
}

static int scale_for_size(WlWindow *w, int scale) {
	int largest = w->logical_width > w->logical_height ? w->logical_width : w->logical_height;
	int maximum = largest > 0 ? MAX_DIMENSION / largest : 1;
	if (maximum < 1) maximum = 1;
	if (scale > maximum) scale = maximum;
	return scale;
}

static void update_physical_size(WlWindow *w, bool notify) {
	int old_width = w->width;
	int old_height = w->height;
	w->width = w->logical_width * w->scale;
	w->height = w->logical_height * w->scale;
	if (notify && w->configured && (old_width != w->width || old_height != w->height)) {
		send_resize(w);
	}
}

static void destroy_buffer(WlBuffer *b) {
	if (!b) return;
	if (b->buffer) wl_buffer_destroy(b->buffer);
	if (b->data) munmap(b->data, b->size);
	free(b);
}

static int create_shm_file(size_t size) {
	int fd = memfd_create("methotty-wayland", MFD_CLOEXEC);
	if (fd < 0) {
		static unsigned long counter;
		for (int attempt = 0; attempt < 16 && fd < 0; attempt++) {
			char name[96];
			unsigned long id = __sync_add_and_fetch(&counter, 1);
			snprintf(name, sizeof(name), "/methotty-wayland-%ld-%lu", (long)getpid(), id);
			fd = shm_open(name, O_RDWR | O_CREAT | O_EXCL | O_CLOEXEC, 0600);
			if (fd >= 0) shm_unlink(name);
		}
	}
	if (fd < 0) return -1;
	if (ftruncate(fd, (off_t)size) != 0) {
		close(fd);
		return -1;
	}
	return fd;
}

static void buffer_release(void *data, struct wl_buffer *buffer) {
	(void)buffer;
	WlBuffer *b = data;
	b->busy = false;
	if (b->window->waiting_for_buffer) {
		b->window->waiting_for_buffer = false;
		send_expose(b->window);
	}
}

static const struct wl_buffer_listener buffer_listener = {
	.release = buffer_release,
};

static WlBuffer *new_buffer(WlWindow *w, int width, int height) {
	if (width <= 0 || height <= 0 || width > MAX_DIMENSION || height > MAX_DIMENSION) return NULL;
	if ((size_t)width > SIZE_MAX / 4) return NULL;
	size_t stride = (size_t)width * 4;
	if ((size_t)height > SIZE_MAX / stride) return NULL;
	size_t size = stride * (size_t)height;
	if (size > MAX_BUFFER_BYTES || size > INT32_MAX) return NULL;
	WlBuffer *b = calloc(1, sizeof(*b));
	if (!b) return NULL;
	int fd = create_shm_file(size);
	if (fd < 0) {
		free(b);
		return NULL;
	}
	b->data = mmap(NULL, size, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
	if (b->data == MAP_FAILED) {
		close(fd);
		free(b);
		return NULL;
	}
	struct wl_shm_pool *pool = wl_shm_create_pool(w->shm, fd, (int32_t)size);
	if (!pool) {
		munmap(b->data, size);
		close(fd);
		free(b);
		return NULL;
	}
	b->buffer = wl_shm_pool_create_buffer(pool, 0, width, height, (int32_t)stride,
	                                      WL_SHM_FORMAT_ARGB8888);
	wl_shm_pool_destroy(pool);
	close(fd);
	if (!b->buffer) {
		munmap(b->data, size);
		free(b);
		return NULL;
	}
	b->window = w;
	b->size = size;
	b->width = width;
	b->height = height;
	b->stride = (int)stride;
	wl_buffer_add_listener(b->buffer, &buffer_listener, b);
	b->next = w->buffers;
	w->buffers = b;
	return b;
}

static void discard_stale_buffer(WlWindow *w) {
	WlBuffer *b = w->pending_buffer;
	if (b && (b->width != w->width || b->height != w->height || b->scale != w->scale)) {
		w->pending_buffer = NULL;
		w->have_damage = false;
	}
}

static WlBuffer *get_buffer(WlWindow *w) {
	discard_stale_buffer(w);
	WlBuffer **link = &w->buffers;
	int count = 0;
	while (*link) {
		WlBuffer *b = *link;
		count++;
		if (!b->busy && b != w->pending_buffer &&
		    (b->width != w->width || b->height != w->height)) {
			*link = b->next;
			destroy_buffer(b);
			count--;
			continue;
		}
		link = &b->next;
	}
	if (w->pending_buffer) return w->pending_buffer;
	for (WlBuffer *b = w->buffers; b; b = b->next) {
		if (!b->busy && b->width == w->width && b->height == w->height) return b;
	}
	if (count >= MAX_BUFFERS) {
		w->waiting_for_buffer = true;
		return NULL;
	}
	return new_buffer(w, w->width, w->height);
}

static void add_damage(WlWindow *w, int x, int y, int width, int height) {
	if (width <= 0 || height <= 0) return;
	if (!w->have_damage) {
		w->damage_x = x;
		w->damage_y = y;
		w->damage_w = width;
		w->damage_h = height;
		w->have_damage = true;
		return;
	}
	int64_t x1 = w->damage_x < x ? w->damage_x : x;
	int64_t y1 = w->damage_y < y ? w->damage_y : y;
	int64_t x2 = (int64_t)w->damage_x + w->damage_w > (int64_t)x + width ?
		(int64_t)w->damage_x + w->damage_w : (int64_t)x + width;
	int64_t y2 = (int64_t)w->damage_y + w->damage_h > (int64_t)y + height ?
		(int64_t)w->damage_y + w->damage_h : (int64_t)y + height;
	w->damage_x = (int)x1;
	w->damage_y = (int)y1;
	w->damage_w = (int)(x2 - x1);
	w->damage_h = (int)(y2 - y1);
}

static void frame_done(void *data, struct wl_callback *callback, uint32_t time);

static const struct wl_callback_listener frame_listener = {
	.done = frame_done,
};

static void damage_surface(WlWindow *w, int x, int y, int width, int height) {
	if (wl_surface_get_version(w->surface) >= 4) {
		wl_surface_damage_buffer(w->surface, x, y, width, height);
		return;
	}
	/* wl_surface.damage uses surface-local coordinates on compositor v1-v3. */
	int scale = w->scale > 0 ? w->scale : 1;
	int x2 = (int)(((int64_t)x + width + scale - 1) / scale);
	int y2 = (int)(((int64_t)y + height + scale - 1) / scale);
	wl_surface_damage(w->surface, x / scale, y / scale, x2 - x / scale, y2 - y / scale);
}

static void commit_pending(WlWindow *w) {
	// A configure can supersede a frame queued before the last frame callback.
	discard_stale_buffer(w);
	if (!w->configured || !w->pending_buffer || w->frame_pending) return;
	if (w->pending_buffer->busy) return;
	WlBuffer *b = w->pending_buffer;
	struct wl_callback *callback = wl_surface_frame(w->surface);
	if (callback) {
		if (wl_callback_add_listener(callback, &frame_listener, w) == 0) {
			w->frame_callback = callback;
			w->frame_pending = true;
		} else {
			wl_callback_destroy(callback);
		}
	}
	wl_surface_attach(w->surface, b->buffer, 0, 0);
	if (wl_surface_get_version(w->surface) >= 3) wl_surface_set_buffer_scale(w->surface, w->scale);
	if (w->have_damage) {
		damage_surface(w, w->damage_x, w->damage_y, w->damage_w, w->damage_h);
	} else {
		damage_surface(w, 0, 0, b->width, b->height);
	}
	wl_surface_commit(w->surface);
	// The event thread may already be waiting for input. Send the frame now;
	// a full socket is retried by the event loop.
	wl_display_flush(w->display);
	b->busy = true;
	w->pending_buffer = NULL;
	w->have_damage = false;
}

static void frame_done(void *data, struct wl_callback *callback, uint32_t time) {
	(void)time;
	WlWindow *w = data;
	if (w->frame_callback == callback) w->frame_callback = NULL;
	wl_callback_destroy(callback);
	w->frame_pending = false;
	commit_pending(w);
}

static void update_cursor(WlWindow *w) {
	if (!w->pointer_inside || !w->cursor_surface || !w->shm) return;
	if (!w->cursor_theme) {
		w->cursor_theme = wl_cursor_theme_load(NULL, 24 * w->scale, w->shm);
	}
	if (!w->cursor_theme) return;
	struct wl_cursor *cursor = wl_cursor_theme_get_cursor(w->cursor_theme, "left_ptr");
	if (!cursor || cursor->image_count == 0) return;
	struct wl_cursor_image *image = cursor->images[0];
	struct wl_buffer *buffer = wl_cursor_image_get_buffer(image);
	if (!buffer) return;
	wl_surface_attach(w->cursor_surface, buffer, 0, 0);
	if (wl_surface_get_version(w->cursor_surface) >= 3) {
		wl_surface_set_buffer_scale(w->cursor_surface, w->scale);
	}
	uint32_t scale = (uint32_t)w->scale;
	uint32_t damage_width = image->width / scale + (image->width % scale != 0);
	uint32_t damage_height = image->height / scale + (image->height % scale != 0);
	uint32_t hotspot_x = image->hotspot_x / scale + (image->hotspot_x % scale != 0);
	uint32_t hotspot_y = image->hotspot_y / scale + (image->hotspot_y % scale != 0);
	wl_surface_damage(w->cursor_surface, 0, 0, (int32_t)damage_width, (int32_t)damage_height);
	wl_surface_commit(w->cursor_surface);
	wl_pointer_set_cursor(w->pointer, w->pointer_serial, w->cursor_surface,
	                      (int32_t)hotspot_x, (int32_t)hotspot_y);
}

static void update_scale(WlWindow *w) {
	int scale = 1;
	for (WlOutput *o = w->outputs; o; o = o->next) {
		if (o->entered && o->scale > scale) scale = o->scale;
	}
	if (scale > MAX_SCALE) scale = MAX_SCALE;
	if (w->surface && wl_surface_get_version(w->surface) < 3) scale = 1;
	scale = scale_for_size(w, scale);
	if (scale == w->scale) return;
	w->scale = scale;
	if (w->surface) wl_surface_set_buffer_scale(w->surface, scale);
	if (w->cursor_theme) {
		wl_cursor_theme_destroy(w->cursor_theme);
		w->cursor_theme = NULL;
	}
	update_physical_size(w, true);
	update_cursor(w);
}

static void output_geometry(void *data, struct wl_output *output, int32_t x, int32_t y,
                            int32_t physical_width, int32_t physical_height, int32_t subpixel,
                            const char *make, const char *model, int32_t transform) {
	(void)data; (void)output; (void)x; (void)y; (void)physical_width;
	(void)physical_height; (void)subpixel; (void)make; (void)model; (void)transform;
}

static void output_mode(void *data, struct wl_output *output, uint32_t flags,
                        int32_t width, int32_t height, int32_t refresh) {
	(void)data; (void)output; (void)flags; (void)width; (void)height; (void)refresh;
}

static void output_done(void *data, struct wl_output *output) {
	(void)data; (void)output;
}

static void output_scale_fixed(void *data, struct wl_output *output, int32_t scale) {
	(void)output;
	WlOutput *o = data;
	o->scale = scale > 0 && scale <= MAX_SCALE ? scale : 1;
	if (o->entered) update_scale(o->window);
}

static const struct wl_output_listener output_listener = {
	.geometry = output_geometry,
	.mode = output_mode,
	.done = output_done,
	.scale = output_scale_fixed,
};

static void surface_enter(void *data, struct wl_surface *surface, struct wl_output *output) {
	(void)surface;
	WlWindow *w = data;
	for (WlOutput *o = w->outputs; o; o = o->next) {
		if (o->output == output) {
			o->entered = true;
			update_scale(w);
			return;
		}
	}
}

static void surface_leave(void *data, struct wl_surface *surface, struct wl_output *output) {
	(void)surface;
	WlWindow *w = data;
	for (WlOutput *o = w->outputs; o; o = o->next) {
		if (o->output == output) {
			o->entered = false;
			update_scale(w);
			return;
		}
	}
}

static const struct wl_surface_listener surface_listener = {
	.enter = surface_enter,
	.leave = surface_leave,
};

static void wm_ping(void *data, struct xdg_wm_base *base, uint32_t serial) {
	(void)data;
	xdg_wm_base_pong(base, serial);
}

static const struct xdg_wm_base_listener wm_listener = {
	.ping = wm_ping,
};

static void toplevel_configure(void *data, struct xdg_toplevel *toplevel,
                               int32_t width, int32_t height, struct wl_array *states) {
	(void)toplevel;
	WlWindow *w = data;
	w->maximized = false;
	uint32_t *state;
	wl_array_for_each(state, states) {
		if (*state == 1) w->maximized = true; /* xdg_toplevel.state.maximized */
	}
	if (width > 0) w->pending_logical_width = clamp_dimension(width, w->logical_width);
	if (height > 0) w->pending_logical_height = clamp_dimension(height, w->logical_height);
}

static void toplevel_close(void *data, struct xdg_toplevel *toplevel) {
	(void)toplevel;
	send_simple(data, WL_EVENT_CLOSE);
}

static const struct xdg_toplevel_listener toplevel_listener = {
	.configure = toplevel_configure,
	.close = toplevel_close,
};

static void xdg_configure(void *data, struct xdg_surface *surface, uint32_t serial) {
	WlWindow *w = data;
	xdg_surface_ack_configure(surface, serial);
	bool initial = !w->configured;
	w->logical_width = clamp_dimension(w->pending_logical_width, w->logical_width);
	w->logical_height = clamp_dimension(w->pending_logical_height, w->logical_height);
	w->configured = true;
	int constrained_scale = scale_for_size(w, w->scale);
	bool scale_changed = constrained_scale != w->scale;
	w->scale = constrained_scale;
	if (scale_changed && w->cursor_theme) {
		wl_cursor_theme_destroy(w->cursor_theme);
		w->cursor_theme = NULL;
	}
	update_physical_size(w, true);
	if (scale_changed) update_cursor(w);
	if (initial) send_expose(w);
	commit_pending(w);
}

static const struct xdg_surface_listener xdg_surface_listener = {
	.configure = xdg_configure,
};

static void pointer_enter(void *data, struct wl_pointer *pointer, uint32_t serial,
                          struct wl_surface *surface, wl_fixed_t x, wl_fixed_t y) {
	(void)pointer;
	WlWindow *w = data;
	if (surface != w->surface) return;
	w->serial = serial;
	w->pointer_serial = serial;
	publish_selections(w);
	w->pointer_inside = true;
	w->pointer_x = wl_fixed_to_double(x);
	w->pointer_y = wl_fixed_to_double(y);
	update_cursor(w);
}

static void pointer_leave(void *data, struct wl_pointer *pointer, uint32_t serial,
                          struct wl_surface *surface) {
	(void)pointer; (void)serial;
	WlWindow *w = data;
	if (surface == w->surface) w->pointer_inside = false;
}

static int pointer_coordinate(double logical, int scale) {
	double value = logical * scale;
	if (value <= 0) return 0;
	if (value >= INT_MAX) return INT_MAX;
	return (int)(value + 0.5);
}

static void send_mouse(WlWindow *w, int button, int action) {
	WlEvent ev;
	memset(&ev, 0, sizeof(ev));
	ev.event_type = WL_EVENT_MOUSE;
	ev.x = pointer_coordinate(w->pointer_x, w->scale);
	ev.y = pointer_coordinate(w->pointer_y, w->scale);
	ev.button = button;
	ev.action = action;
	ev.mods = current_mods(w);
	send_event(w, &ev);
}

static void pointer_motion(void *data, struct wl_pointer *pointer, uint32_t time,
                           wl_fixed_t x, wl_fixed_t y) {
	(void)pointer; (void)time;
	WlWindow *w = data;
	w->pointer_x = wl_fixed_to_double(x);
	w->pointer_y = wl_fixed_to_double(y);
	send_mouse(w, 0, MOUSE_MOTION);
}

static int map_button(uint32_t button) {
	switch (button) {
	case BTN_LEFT: return 1;
	case BTN_MIDDLE: return 2;
	case BTN_RIGHT: return 3;
	case BTN_SIDE: return 8;
	case BTN_EXTRA: return 9;
	default: return button <= UINT8_MAX ? (int)button : 0;
	}
}

static void pointer_button(void *data, struct wl_pointer *pointer, uint32_t serial,
                           uint32_t time, uint32_t button, uint32_t state) {
	(void)pointer; (void)time;
	WlWindow *w = data;
	w->serial = serial;
	w->pointer_serial = serial;
	publish_selections(w);
	send_mouse(w, map_button(button),
	           state == WL_POINTER_BUTTON_STATE_PRESSED ? MOUSE_PRESS : MOUSE_RELEASE);
}

static void pointer_axis(void *data, struct wl_pointer *pointer, uint32_t time,
                         uint32_t axis, wl_fixed_t value) {
	(void)pointer; (void)time;
	WlWindow *w = data;
	if (axis > WL_POINTER_AXIS_HORIZONTAL_SCROLL) return;
	w->axis_value[axis] += wl_fixed_to_double(value);
	w->axis_seen[axis] = true;
}

static void pointer_frame(void *data, struct wl_pointer *pointer) {
	(void)pointer;
	WlWindow *w = data;
	for (uint32_t axis = 0; axis < 2; axis++) {
		if (!w->axis_seen[axis]) continue;
		int discrete = w->axis_discrete[axis];
		double value = w->axis_value[axis];
		bool negative = discrete ? discrete < 0 : value < 0;
		int steps = discrete ? (discrete == INT_MIN ? MAX_WHEEL_STEPS : abs(discrete)) : (value != 0 ? 1 : 0);
		if (steps > MAX_WHEEL_STEPS) steps = MAX_WHEEL_STEPS;
		int button;
		if (axis == WL_POINTER_AXIS_VERTICAL_SCROLL) button = negative ? 4 : 5;
		else button = negative ? 6 : 7;
		for (int i = 0; i < steps; i++) {
			send_mouse(w, button, MOUSE_PRESS);
			send_mouse(w, button, MOUSE_RELEASE);
		}
		w->axis_seen[axis] = false;
		w->axis_value[axis] = 0;
		w->axis_discrete[axis] = 0;
	}
}

static void pointer_axis_source(void *data, struct wl_pointer *pointer, uint32_t source) {
	(void)data; (void)pointer; (void)source;
}

static void pointer_axis_stop(void *data, struct wl_pointer *pointer, uint32_t time, uint32_t axis) {
	(void)data; (void)pointer; (void)time; (void)axis;
}

static void pointer_axis_discrete(void *data, struct wl_pointer *pointer,
                                  uint32_t axis, int32_t discrete) {
	(void)pointer;
	WlWindow *w = data;
	if (axis <= WL_POINTER_AXIS_HORIZONTAL_SCROLL) {
		w->axis_discrete[axis] = discrete;
		w->axis_seen[axis] = true;
	}
}

static void pointer_axis_value120(void *data, struct wl_pointer *pointer,
                                  uint32_t axis, int32_t value120) {
	(void)data; (void)pointer; (void)axis; (void)value120;
}

static void pointer_axis_relative_direction(void *data, struct wl_pointer *pointer,
                                            uint32_t axis, uint32_t direction) {
	(void)data; (void)pointer; (void)axis; (void)direction;
}

static const struct wl_pointer_listener pointer_listener = {
	.enter = pointer_enter,
	.leave = pointer_leave,
	.motion = pointer_motion,
	.button = pointer_button,
	.axis = pointer_axis,
	.frame = pointer_frame,
	.axis_source = pointer_axis_source,
	.axis_stop = pointer_axis_stop,
	.axis_discrete = pointer_axis_discrete,
	.axis_value120 = pointer_axis_value120,
	.axis_relative_direction = pointer_axis_relative_direction,
};

static void keyboard_keymap(void *data, struct wl_keyboard *keyboard, uint32_t format,
                            int32_t fd, uint32_t size) {
	(void)keyboard;
	WlWindow *w = data;
	if (format != WL_KEYBOARD_KEYMAP_FORMAT_XKB_V1 || size == 0 || size > 16 * 1024 * 1024) {
		close(fd);
		return;
	}
	void *mapping = mmap(NULL, size, PROT_READ, MAP_PRIVATE, fd, 0);
	if (mapping == MAP_FAILED) {
		close(fd);
		return;
	}
	char *copy = malloc((size_t)size + 1);
	if (copy) {
		memcpy(copy, mapping, size);
		copy[size] = '\0';
		struct xkb_keymap *keymap = xkb_keymap_new_from_string(w->xkb_context, copy,
			XKB_KEYMAP_FORMAT_TEXT_V1, XKB_KEYMAP_COMPILE_NO_FLAGS);
		free(copy);
		if (keymap) {
			struct xkb_state *state = xkb_state_new(keymap);
			if (state) {
				if (w->xkb_state) xkb_state_unref(w->xkb_state);
				if (w->keymap) xkb_keymap_unref(w->keymap);
				w->keymap = keymap;
				w->xkb_state = state;
				w->shift_mod = xkb_keymap_mod_get_index(keymap, XKB_MOD_NAME_SHIFT);
				w->ctrl_mod = xkb_keymap_mod_get_index(keymap, XKB_MOD_NAME_CTRL);
				w->alt_mod = xkb_keymap_mod_get_index(keymap, XKB_MOD_NAME_ALT);
				w->super_mod = xkb_keymap_mod_get_index(keymap, XKB_MOD_NAME_LOGO);
			} else {
				xkb_keymap_unref(keymap);
			}
		}
	}
	munmap(mapping, size);
	close(fd);
}

static void keyboard_enter(void *data, struct wl_keyboard *keyboard, uint32_t serial,
                           struct wl_surface *surface, struct wl_array *keys) {
	(void)keyboard; (void)keys;
	WlWindow *w = data;
	if (surface != w->surface) return;
	w->serial = serial;
	publish_selections(w);
	w->repeat_active = false;
	WlEvent ev;
	memset(&ev, 0, sizeof(ev));
	ev.event_type = WL_EVENT_FOCUS;
	ev.focused = 1;
	send_event(w, &ev);
}

static void clear_offers(WlWindow *w, int kind, WlOffer *keep);

static void keyboard_leave(void *data, struct wl_keyboard *keyboard, uint32_t serial,
                           struct wl_surface *surface) {
	(void)keyboard; (void)serial;
	WlWindow *w = data;
	if (surface != w->surface) return;
	w->repeat_active = false;
	clear_offers(w, 0, NULL);
	clear_offers(w, 1, NULL);
	WlEvent ev;
	memset(&ev, 0, sizeof(ev));
	ev.event_type = WL_EVENT_FOCUS;
	ev.focused = 0;
	send_event(w, &ev);
}

static void keyboard_key(void *data, struct wl_keyboard *keyboard, uint32_t serial,
                         uint32_t time, uint32_t key, uint32_t state) {
	(void)keyboard; (void)time;
	WlWindow *w = data;
	w->serial = serial;
	publish_selections(w);
	bool pressed = state != WL_KEYBOARD_KEY_STATE_RELEASED;
	emit_key(w, key, pressed);
	if (!pressed || !w->keymap || key > UINT32_MAX - 8 ||
	    !xkb_keymap_key_repeats(w->keymap, (xkb_keycode_t)key + 8) || w->repeat_rate <= 0) {
		if (w->repeat_active && w->repeat_key == key) w->repeat_active = false;
		return;
	}
	w->repeat_active = true;
	w->repeat_key = key;
	w->repeat_next = monotonic_ms() + (w->repeat_delay > 0 ? w->repeat_delay : 0);
}

static void keyboard_modifiers(void *data, struct wl_keyboard *keyboard, uint32_t serial,
                               uint32_t depressed, uint32_t latched, uint32_t locked, uint32_t group) {
	(void)keyboard;
	WlWindow *w = data;
	w->serial = serial;
	publish_selections(w);
	if (w->xkb_state) xkb_state_update_mask(w->xkb_state, depressed, latched, locked, 0, 0, group);
}

static void keyboard_repeat_info(void *data, struct wl_keyboard *keyboard, int32_t rate, int32_t delay) {
	(void)keyboard;
	WlWindow *w = data;
	w->repeat_rate = rate;
	w->repeat_delay = delay;
	if (rate <= 0) w->repeat_active = false;
	else if (w->repeat_active) w->repeat_next = monotonic_ms() + (delay > 0 ? delay : 0);
}

static const struct wl_keyboard_listener keyboard_listener = {
	.keymap = keyboard_keymap,
	.enter = keyboard_enter,
	.leave = keyboard_leave,
	.key = keyboard_key,
	.modifiers = keyboard_modifiers,
	.repeat_info = keyboard_repeat_info,
};

static void release_keyboard(WlWindow *w) {
	if (!w->keyboard) return;
	if (wl_keyboard_get_version(w->keyboard) >= 3) wl_keyboard_release(w->keyboard);
	else wl_keyboard_destroy(w->keyboard);
	w->keyboard = NULL;
	w->repeat_active = false;
}

static void release_pointer(WlWindow *w) {
	if (!w->pointer) return;
	if (wl_pointer_get_version(w->pointer) >= 3) wl_pointer_release(w->pointer);
	else wl_pointer_destroy(w->pointer);
	w->pointer = NULL;
	w->pointer_inside = false;
}

static void release_data_device(WlWindow *w) {
	if (!w->data_device) return;
	if (wl_data_device_get_version(w->data_device) >= 2) wl_data_device_release(w->data_device);
	else wl_data_device_destroy(w->data_device);
	w->data_device = NULL;
}

static void release_seat(WlWindow *w) {
	if (!w->seat) return;
	if (wl_seat_get_version(w->seat) >= 5) wl_seat_release(w->seat);
	else wl_seat_destroy(w->seat);
	w->seat = NULL;
	w->seat_name = 0;
}

static void seat_capabilities(void *data, struct wl_seat *seat, uint32_t capabilities) {
	WlWindow *w = data;
	if ((capabilities & WL_SEAT_CAPABILITY_KEYBOARD) && !w->keyboard) {
		w->keyboard = wl_seat_get_keyboard(seat);
		if (w->keyboard) wl_keyboard_add_listener(w->keyboard, &keyboard_listener, w);
	} else if (!(capabilities & WL_SEAT_CAPABILITY_KEYBOARD) && w->keyboard) {
		release_keyboard(w);
	}
	if ((capabilities & WL_SEAT_CAPABILITY_POINTER) && !w->pointer) {
		w->pointer = wl_seat_get_pointer(seat);
		if (w->pointer) wl_pointer_add_listener(w->pointer, &pointer_listener, w);
	} else if (!(capabilities & WL_SEAT_CAPABILITY_POINTER) && w->pointer) {
		release_pointer(w);
	}
}

static void seat_name(void *data, struct wl_seat *seat, const char *name) {
	(void)data; (void)seat; (void)name;
}

static const struct wl_seat_listener seat_listener = {
	.capabilities = seat_capabilities,
	.name = seat_name,
};

static void setup_devices(WlWindow *w);

static void decoration_configure(void *data, struct zxdg_toplevel_decoration_v1 *decoration, uint32_t mode) {
	(void)decoration;
	WlWindow *w = data;
	w->server_side_decoration = mode == ZXDG_TOPLEVEL_DECORATION_V1_MODE_SERVER_SIDE;
}
static const struct zxdg_toplevel_decoration_v1_listener decoration_listener = { .configure = decoration_configure };

static void registry_global(void *data, struct wl_registry *registry, uint32_t name,
                            const char *interface, uint32_t version) {
	WlWindow *w = data;
	if (strcmp(interface, wl_compositor_interface.name) == 0) {
		w->compositor = wl_registry_bind(registry, name, &wl_compositor_interface, version < 4 ? version : 4);
	} else if (strcmp(interface, wl_shm_interface.name) == 0) {
		w->shm = wl_registry_bind(registry, name, &wl_shm_interface, 1);
	} else if (strcmp(interface, xdg_wm_base_interface.name) == 0) {
		w->wm_base = wl_registry_bind(registry, name, &xdg_wm_base_interface, 1);
		if (w->wm_base) xdg_wm_base_add_listener(w->wm_base, &wm_listener, w);
	} else if (strcmp(interface, wl_seat_interface.name) == 0 && !w->seat) {
		w->seat = wl_registry_bind(registry, name, &wl_seat_interface, version < 7 ? version : 7);
		if (w->seat) {
			w->seat_name = name;
			wl_seat_add_listener(w->seat, &seat_listener, w);
		}
	} else if (strcmp(interface, wl_data_device_manager_interface.name) == 0) {
		w->data_manager = wl_registry_bind(registry, name, &wl_data_device_manager_interface, 1);
	} else if (strcmp(interface, zwp_primary_selection_device_manager_v1_interface.name) == 0) {
		w->primary_manager = wl_registry_bind(registry, name,
			&zwp_primary_selection_device_manager_v1_interface, 1);
	} else if (strcmp(interface, zxdg_decoration_manager_v1_interface.name) == 0) {
		w->decoration_manager = wl_registry_bind(registry, name, &zxdg_decoration_manager_v1_interface, 1);
	} else if (strcmp(interface, wl_output_interface.name) == 0) {
		WlOutput *o = calloc(1, sizeof(*o));
		if (!o) return;
		o->output = wl_registry_bind(registry, name, &wl_output_interface, version < 2 ? version : 2);
		if (!o->output) {
			free(o);
			return;
		}
		o->name = name;
		o->window = w;
		o->scale = 1;
		wl_output_add_listener(o->output, &output_listener, o);
		o->next = w->outputs;
		w->outputs = o;
	}
	setup_devices(w);
}

static void registry_global_remove(void *data, struct wl_registry *registry, uint32_t name) {
	(void)registry;
	WlWindow *w = data;
	if (name == w->seat_name) {
		release_keyboard(w);
		release_pointer(w);
		release_data_device(w);
		if (w->primary_device) {
			zwp_primary_selection_device_v1_destroy(w->primary_device);
			w->primary_device = NULL;
		}
		clear_offers(w, 0, NULL);
		clear_offers(w, 1, NULL);
		release_seat(w);
		return;
	}
	WlOutput **link = &w->outputs;
	while (*link) {
		WlOutput *o = *link;
		if (o->name == name) {
			*link = o->next;
			wl_output_destroy(o->output);
			free(o);
			update_scale(w);
			return;
		}
		link = &o->next;
	}
}

static const struct wl_registry_listener registry_listener = {
	.global = registry_global,
	.global_remove = registry_global_remove,
};

static void offer_mime(WlOffer *offer, const char *mime) {
	if (!mime) return;
	if (strcmp(mime, "text/plain;charset=utf-8") == 0) {
		offer->mime |= 1;
	} else if (strcmp(mime, "UTF8_STRING") == 0) {
		offer->mime |= 2;
	} else if (strcmp(mime, "text/plain") == 0) {
		offer->mime |= 4;
	}
}

static void data_offer_offer(void *data, struct wl_data_offer *offer, const char *mime) {
	(void)offer;
	offer_mime(data, mime);
}

static void data_offer_source_actions(void *data, struct wl_data_offer *offer, uint32_t actions) {
	(void)data; (void)offer; (void)actions;
}

static void data_offer_action(void *data, struct wl_data_offer *offer, uint32_t action) {
	(void)data; (void)offer; (void)action;
}

static const struct wl_data_offer_listener data_offer_listener = {
	.offer = data_offer_offer,
	.source_actions = data_offer_source_actions,
	.action = data_offer_action,
};

static void primary_offer_offer(void *data, struct zwp_primary_selection_offer_v1 *offer,
                                const char *mime) {
	(void)offer;
	offer_mime(data, mime);
}

static const struct zwp_primary_selection_offer_v1_listener primary_offer_listener = {
	.offer = primary_offer_offer,
};

static WlOffer *new_offer(WlWindow *w, int kind, void *proxy) {
	WlOffer *offer = calloc(1, sizeof(*offer));
	if (!offer) {
		if (kind == 0) wl_data_offer_destroy(proxy);
		else zwp_primary_selection_offer_v1_destroy(proxy);
		return NULL;
	}
	offer->kind = kind;
	if (kind == 0) {
		offer->data_offer = proxy;
		wl_data_offer_add_listener(proxy, &data_offer_listener, offer);
	} else {
		offer->primary_offer = proxy;
		zwp_primary_selection_offer_v1_add_listener(proxy, &primary_offer_listener, offer);
	}
	offer->next = w->offers;
	w->offers = offer;
	return offer;
}

static void destroy_offer(WlOffer *offer) {
	if (offer->data_offer) wl_data_offer_destroy(offer->data_offer);
	if (offer->primary_offer) zwp_primary_selection_offer_v1_destroy(offer->primary_offer);
	free(offer);
}

static void remove_offer(WlWindow *w, WlOffer *target) {
	if (!target) return;
	WlOffer **link = &w->offers;
	while (*link) {
		if (*link == target) {
			*link = target->next;
			if (w->dnd_offer == target) w->dnd_offer = NULL;
			if (w->selection_offer[target->kind] == target) w->selection_offer[target->kind] = NULL;
			destroy_offer(target);
			return;
		}
		link = &(*link)->next;
	}
}

static void clear_offers(WlWindow *w, int kind, WlOffer *keep) {
	WlOffer **link = &w->offers;
	while (*link) {
		WlOffer *offer = *link;
		if (offer->kind == kind && offer != keep) {
			*link = offer->next;
			if (w->dnd_offer == offer) w->dnd_offer = NULL;
			destroy_offer(offer);
			continue;
		}
		link = &offer->next;
	}
	w->selection_offer[kind] = keep;
}

static WlOffer *find_offer(WlWindow *w, int kind, void *proxy) {
	if (!proxy) return NULL;
	for (WlOffer *offer = w->offers; offer; offer = offer->next) {
		if (offer->kind == kind &&
		    ((kind == 0 && offer->data_offer == proxy) ||
		     (kind == 1 && offer->primary_offer == proxy))) return offer;
	}
	return NULL;
}

static void data_device_data_offer(void *data, struct wl_data_device *device,
                                   struct wl_data_offer *id) {
	(void)device;
	new_offer(data, 0, id);
}

static void data_device_selection(void *data, struct wl_data_device *device,
                                  struct wl_data_offer *id) {
	(void)device;
	WlWindow *w = data;
	clear_offers(w, 0, find_offer(w, 0, id));
}

static void data_device_enter(void *data, struct wl_data_device *device, uint32_t serial,
                              struct wl_surface *surface, wl_fixed_t x, wl_fixed_t y,
                              struct wl_data_offer *id) {
	(void)device; (void)serial; (void)surface; (void)x; (void)y;
	WlWindow *w = data;
	WlOffer *offer = find_offer(w, 0, id);
	if (w->dnd_offer != offer) remove_offer(w, w->dnd_offer);
	w->dnd_offer = offer;
}

static void data_device_leave(void *data, struct wl_data_device *device) {
	(void)device;
	WlWindow *w = data;
	remove_offer(w, w->dnd_offer);
}

static void data_device_motion(void *data, struct wl_data_device *device, uint32_t time,
                               wl_fixed_t x, wl_fixed_t y) {
	(void)data; (void)device; (void)time; (void)x; (void)y;
}

static void data_device_drop(void *data, struct wl_data_device *device) {
	(void)device;
	WlWindow *w = data;
	remove_offer(w, w->dnd_offer);
}

static const struct wl_data_device_listener data_device_listener = {
	.data_offer = data_device_data_offer,
	.enter = data_device_enter,
	.leave = data_device_leave,
	.motion = data_device_motion,
	.drop = data_device_drop,
	.selection = data_device_selection,
};

static void primary_device_data_offer(void *data, struct zwp_primary_selection_device_v1 *device,
                                      struct zwp_primary_selection_offer_v1 *id) {
	(void)device;
	new_offer(data, 1, id);
}

static void primary_device_selection(void *data, struct zwp_primary_selection_device_v1 *device,
                                     struct zwp_primary_selection_offer_v1 *id) {
	(void)device;
	WlWindow *w = data;
	clear_offers(w, 1, find_offer(w, 1, id));
}

static const struct zwp_primary_selection_device_v1_listener primary_device_listener = {
	.data_offer = primary_device_data_offer,
	.selection = primary_device_selection,
};

static void setup_devices(WlWindow *w) {
	if (!w->seat) return;
	if (w->data_manager && !w->data_device) {
		w->data_device = wl_data_device_manager_get_data_device(w->data_manager, w->seat);
		if (w->data_device) wl_data_device_add_listener(w->data_device, &data_device_listener, w);
	}
	if (w->primary_manager && !w->primary_device) {
		w->primary_device = zwp_primary_selection_device_manager_v1_get_device(w->primary_manager, w->seat);
		if (w->primary_device) {
			zwp_primary_selection_device_v1_add_listener(w->primary_device, &primary_device_listener, w);
		}
	}
}

static void close_transfer(WlWindow *w, WlTransfer *target) {
	WlTransfer **link = &w->transfers;
	while (*link) {
		if (*link == target) {
			*link = target->next;
			close(target->fd);
			free(target->data);
			free(target);
			w->transfer_count--;
			return;
		}
		link = &(*link)->next;
	}
}

static void queue_transfer(WlWindow *w, int fd, const char *text, size_t len) {
	if (len == 0) {
		close(fd);
		return;
	}
	if (w->transfer_count >= MAX_TRANSFERS) {
		close(fd);
		return;
	}
	WlTransfer *transfer = calloc(1, sizeof(*transfer));
	if (!transfer) {
		close(fd);
		return;
	}
	transfer->data = malloc(len);
	if (!transfer->data) {
		free(transfer);
		close(fd);
		return;
	}
	memcpy(transfer->data, text, len);
	int flags = fcntl(fd, F_GETFL, 0);
	if (flags < 0 || fcntl(fd, F_SETFL, flags | O_NONBLOCK) < 0) {
		free(transfer->data);
		free(transfer);
		close(fd);
		return;
	}
	transfer->fd = fd;
	transfer->len = len;
	transfer->deadline = monotonic_ms() + TRANSFER_TIMEOUT_MS;
	transfer->next = w->transfers;
	w->transfers = transfer;
	w->transfer_count++;
}

static void process_transfer(WlWindow *w, WlTransfer *transfer, short revents) {
	bool failed = (revents & (POLLERR | POLLHUP | POLLNVAL)) != 0;
	if (!failed && (revents & POLLOUT)) {
		while (transfer->offset < transfer->len) {
			ssize_t n = write(transfer->fd, transfer->data + transfer->offset,
			                  transfer->len - transfer->offset);
			if (n > 0) {
				transfer->offset += (size_t)n;
				continue;
			}
			if (n < 0 && errno == EINTR) continue;
			if (n < 0 && (errno == EAGAIN || errno == EWOULDBLOCK)) break;
			failed = true;
			break;
		}
	}
	if (failed || transfer->offset == transfer->len || monotonic_ms() >= transfer->deadline) {
		close_transfer(w, transfer);
	}
}

static void data_source_target(void *data, struct wl_data_source *source, const char *mime) {
	(void)data; (void)source; (void)mime;
}

static void data_source_send(void *data, struct wl_data_source *source,
                             const char *mime, int32_t fd) {
	(void)source; (void)mime;
	WlSelection *selection = data;
	queue_transfer(selection->window, fd, selection->text, selection->len);
}

static void destroy_selection(WlSelection *selection) {
	if (!selection) return;
	if (selection->data_source) wl_data_source_destroy(selection->data_source);
	if (selection->primary_source) zwp_primary_selection_source_v1_destroy(selection->primary_source);
	free(selection->text);
	free(selection);
}

static void data_source_cancelled(void *data, struct wl_data_source *source) {
	(void)source;
	WlSelection *selection = data;
	WlWindow *w = selection->window;
	if (w->selection_source[0] == selection) w->selection_source[0] = NULL;
	w->selection_pending[0] = false;
	selection->data_source = NULL;
	wl_data_source_destroy(source);
	destroy_selection(selection);
}

static void data_source_dnd_drop(void *data, struct wl_data_source *source) {
	(void)data; (void)source;
}

static void data_source_dnd_finished(void *data, struct wl_data_source *source) {
	(void)data; (void)source;
}

static void data_source_action(void *data, struct wl_data_source *source, uint32_t action) {
	(void)data; (void)source; (void)action;
}

static const struct wl_data_source_listener data_source_listener = {
	.target = data_source_target,
	.send = data_source_send,
	.cancelled = data_source_cancelled,
	.dnd_drop_performed = data_source_dnd_drop,
	.dnd_finished = data_source_dnd_finished,
	.action = data_source_action,
};

static void primary_source_send(void *data, struct zwp_primary_selection_source_v1 *source,
                                const char *mime, int32_t fd) {
	(void)source; (void)mime;
	WlSelection *selection = data;
	queue_transfer(selection->window, fd, selection->text, selection->len);
}

static void primary_source_cancelled(void *data, struct zwp_primary_selection_source_v1 *source) {
	WlSelection *selection = data;
	WlWindow *w = selection->window;
	if (w->selection_source[1] == selection) w->selection_source[1] = NULL;
	w->selection_pending[1] = false;
	selection->primary_source = NULL;
	zwp_primary_selection_source_v1_destroy(source);
	destroy_selection(selection);
}

static const struct zwp_primary_selection_source_v1_listener primary_source_listener = {
	.send = primary_source_send,
	.cancelled = primary_source_cancelled,
};

static void finish_paste(WlWindow *w, int kind, bool success) {
	WlPaste *paste = &w->paste[kind];
	if (paste->fd < 0) return;
	close(paste->fd);
	WlEvent ev;
	memset(&ev, 0, sizeof(ev));
	ev.event_type = WL_EVENT_PASTE;
	if (success) {
		ev.data = paste->data;
		ev.data_len = (int)paste->len;
	}
	send_event(w, &ev);
	free(paste->data);
	memset(paste, 0, sizeof(*paste));
	paste->fd = -1;
}

static void start_paste(WlWindow *w, int kind) {
	if (w->paste[kind].fd >= 0) finish_paste(w, kind, false);
	WlOffer *offer = w->selection_offer[kind];
	if (!offer || !offer->mime) {
		send_simple(w, WL_EVENT_PASTE);
		return;
	}
	int fds[2];
	if (pipe2(fds, O_CLOEXEC) != 0) {
		send_simple(w, WL_EVENT_PASTE);
		return;
	}
	const char *mime = (offer->mime & 1) ? "text/plain;charset=utf-8" :
		((offer->mime & 2) ? "UTF8_STRING" : "text/plain");
	if (kind == 0) wl_data_offer_receive(offer->data_offer, mime, fds[1]);
	else zwp_primary_selection_offer_v1_receive(offer->primary_offer, mime, fds[1]);
	close(fds[1]);
	int flags = fcntl(fds[0], F_GETFL, 0);
	if (flags < 0 || fcntl(fds[0], F_SETFL, flags | O_NONBLOCK) < 0) {
		close(fds[0]);
		send_simple(w, WL_EVENT_PASTE);
		return;
	}
	WlPaste *paste = &w->paste[kind];
	paste->fd = fds[0];
	paste->deadline = monotonic_ms() + PASTE_TIMEOUT_MS;
	if (wl_display_flush(w->display) < 0 && errno != EAGAIN) finish_paste(w, kind, false);
}

static void process_paste(WlWindow *w, int kind, short revents) {
	WlPaste *paste = &w->paste[kind];
	if (paste->fd < 0) return;
	if (revents & (POLLIN | POLLHUP | POLLERR | POLLNVAL)) {
		for (;;) {
			unsigned char buffer[65536];
			ssize_t n = read(paste->fd, buffer, sizeof(buffer));
			if (n > 0) {
				if ((size_t)n > MAX_PASTE_BYTES - paste->len) {
					finish_paste(w, kind, false);
					return;
				}
				if (paste->len + (size_t)n > paste->cap) {
					size_t cap = paste->cap ? paste->cap : 4096;
					while (cap < paste->len + (size_t)n) cap *= 2;
					unsigned char *data = realloc(paste->data, cap);
					if (!data) {
						finish_paste(w, kind, false);
						return;
					}
					paste->data = data;
					paste->cap = cap;
				}
				memcpy(paste->data + paste->len, buffer, (size_t)n);
				paste->len += (size_t)n;
				continue;
			}
			if (n == 0) {
				finish_paste(w, kind, true);
				return;
			}
			if (errno == EINTR) continue;
			if (errno == EAGAIN || errno == EWOULDBLOCK) break;
			finish_paste(w, kind, false);
			return;
		}
	}
	if (monotonic_ms() >= paste->deadline) finish_paste(w, kind, false);
}

static int tick_timeout(WlWindow *w, int timeout_ms) {
	int64_t now = monotonic_ms();
	int64_t next = now + timeout_ms;
	if (w->repeat_active && w->repeat_next < next) next = w->repeat_next;
	for (int i = 0; i < 2; i++) {
		if (w->paste[i].fd >= 0 && w->paste[i].deadline < next) next = w->paste[i].deadline;
	}
	for (WlTransfer *transfer = w->transfers; transfer; transfer = transfer->next) {
		if (transfer->deadline < next) next = transfer->deadline;
	}
	if (next <= now) return 0;
	int64_t timeout = next - now;
	return timeout < timeout_ms ? (int)timeout : timeout_ms;
}

static void process_repeat(WlWindow *w) {
	if (!w->repeat_active || w->repeat_rate <= 0) return;
	int64_t now = monotonic_ms();
	if (now < w->repeat_next) return;
	emit_key(w, w->repeat_key, true);
	int interval = 1000 / w->repeat_rate;
	if (interval < 1) interval = 1;
	w->repeat_next = now + interval;
}

static void free_window(WlWindow *w) {
	while (w->transfers) close_transfer(w, w->transfers);
	for (int i = 0; i < 2; i++) {
		if (w->paste[i].fd >= 0) {
			close(w->paste[i].fd);
			free(w->paste[i].data);
		}
		destroy_selection(w->selection_source[i]);
	}
	clear_offers(w, 0, NULL);
	clear_offers(w, 1, NULL);
	while (w->buffers) {
		WlBuffer *next = w->buffers->next;
		destroy_buffer(w->buffers);
		w->buffers = next;
	}
	if (w->frame_callback) wl_callback_destroy(w->frame_callback);
	release_keyboard(w);
	release_pointer(w);
	release_data_device(w);
	if (w->primary_device) zwp_primary_selection_device_v1_destroy(w->primary_device);
	release_seat(w);
	while (w->outputs) {
		WlOutput *next = w->outputs->next;
		wl_output_destroy(w->outputs->output);
		free(w->outputs);
		w->outputs = next;
	}
	if (w->cursor_surface) wl_surface_destroy(w->cursor_surface);
	if (w->cursor_theme) wl_cursor_theme_destroy(w->cursor_theme);
	if (w->decoration) zxdg_toplevel_decoration_v1_destroy(w->decoration);
	if (w->decoration_manager) zxdg_decoration_manager_v1_destroy(w->decoration_manager);
	if (w->toplevel) xdg_toplevel_destroy(w->toplevel);
	if (w->xdg_surface) xdg_surface_destroy(w->xdg_surface);
	if (w->surface) wl_surface_destroy(w->surface);
	if (w->wm_base) xdg_wm_base_destroy(w->wm_base);
	if (w->data_manager) wl_data_device_manager_destroy(w->data_manager);
	if (w->primary_manager) zwp_primary_selection_device_manager_v1_destroy(w->primary_manager);
	if (w->compositor) wl_compositor_destroy(w->compositor);
	if (w->shm) wl_shm_destroy(w->shm);
	if (w->registry) wl_registry_destroy(w->registry);
	if (w->xkb_state) xkb_state_unref(w->xkb_state);
	if (w->keymap) xkb_keymap_unref(w->keymap);
	if (w->xkb_context) xkb_context_unref(w->xkb_context);
	if (w->display) wl_display_disconnect(w->display);
}

WlWindow *wl_window_open(uintptr_t handle, const char *title, int width, int height, char **err) {
	if (err) *err = NULL;
	WlWindow *w = calloc(1, sizeof(*w));
	if (!w) {
		set_error(err, "wayland: out of memory");
		return NULL;
	}
	w->handle = handle;
	w->scale = 1;
	w->logical_width = clamp_dimension(width, 800);
	w->logical_height = clamp_dimension(height, 500);
	w->pending_logical_width = w->logical_width;
	w->pending_logical_height = w->logical_height;
	w->width = w->logical_width;
	w->height = w->logical_height;
	w->paste[0].fd = -1;
	w->paste[1].fd = -1;
	if (pthread_mutex_init(&w->mu, NULL) != 0) {
		free(w);
		set_error(err, "wayland: cannot initialize mutex");
		return NULL;
	}
	w->display = wl_display_connect(NULL);
	if (!w->display) {
		set_error(err, "wayland: cannot connect to WAYLAND_DISPLAY");
		goto fail;
	}
	w->registry = wl_display_get_registry(w->display);
	if (!w->registry || wl_registry_add_listener(w->registry, &registry_listener, w) != 0 ||
	    wl_display_roundtrip(w->display) < 0) {
		set_error(err, "wayland: cannot enumerate compositor globals");
		goto fail;
	}
	if (!w->compositor || !w->shm || !w->wm_base) {
		set_error(err, "wayland: compositor lacks wl_compositor, wl_shm, or xdg_wm_base");
		goto fail;
	}
	w->xkb_context = xkb_context_new(XKB_CONTEXT_NO_FLAGS);
	if (!w->xkb_context) {
		set_error(err, "wayland: cannot create xkb context");
		goto fail;
	}
	w->surface = wl_compositor_create_surface(w->compositor);
	w->xdg_surface = w->surface ? xdg_wm_base_get_xdg_surface(w->wm_base, w->surface) : NULL;
	w->toplevel = w->xdg_surface ? xdg_surface_get_toplevel(w->xdg_surface) : NULL;
	if (!w->surface || !w->xdg_surface || !w->toplevel ||
	    wl_surface_add_listener(w->surface, &surface_listener, w) != 0 ||
	    xdg_surface_add_listener(w->xdg_surface, &xdg_surface_listener, w) != 0 ||
	    xdg_toplevel_add_listener(w->toplevel, &toplevel_listener, w) != 0) {
		set_error(err, "wayland: cannot create xdg toplevel");
		goto fail;
	}
	xdg_toplevel_set_title(w->toplevel, title ? title : "");
	xdg_toplevel_set_app_id(w->toplevel, "methotty");
	if (w->decoration_manager) {
		w->decoration = zxdg_decoration_manager_v1_get_toplevel_decoration(w->decoration_manager, w->toplevel);
		if (w->decoration) {
			zxdg_toplevel_decoration_v1_add_listener(w->decoration, &decoration_listener, w);
			zxdg_toplevel_decoration_v1_set_mode(w->decoration, ZXDG_TOPLEVEL_DECORATION_V1_MODE_SERVER_SIDE);
		}
	}
	setup_devices(w);
	w->cursor_surface = wl_compositor_create_surface(w->compositor);
	wl_surface_commit(w->surface);
	if (wl_display_roundtrip(w->display) < 0) {
		set_error(err, "wayland: initial xdg configure failed");
		goto fail;
	}
	return w;

fail:
	free_window(w);
	pthread_mutex_destroy(&w->mu);
	free(w);
	return NULL;
}

void wl_window_close(WlWindow *w) {
	if (!w) return;
	pthread_mutex_lock(&w->mu);
	if (!w->closed) {
		w->closed = true;
		free_window(w);
	}
	pthread_mutex_unlock(&w->mu);
	pthread_mutex_destroy(&w->mu);
	while (w->event_head) {
		WlQueuedEvent *q = w->event_head;
		w->event_head = q->next;
		free(q->ev.data);
		free(q);
	}
	free(w);
}

int wl_window_tick(WlWindow *w, int timeout_ms) {
	if (!w) return -1;
	if (timeout_ms < 0) timeout_ms = 0;
	pthread_mutex_lock(&w->mu);
	if (w->closed) {
		pthread_mutex_unlock(&w->mu);
		return -1;
	}
	int pending = wl_display_dispatch_pending(w->display);
	if (pending < 0) goto error;
	while (wl_display_prepare_read(w->display) != 0) {
		if (wl_display_dispatch_pending(w->display) < 0) goto error;
	}
	int flush_result = wl_display_flush(w->display);
	if (flush_result < 0 && errno != EAGAIN) {
		wl_display_cancel_read(w->display);
		goto error;
	}
	struct pollfd pfds[3 + MAX_TRANSFERS];
	uint64_t paste_generation[2];
	WlTransfer *transfer_fds[MAX_TRANSFERS];
	int transfer_poll_count = 0;
	pfds[0].fd = wl_display_get_fd(w->display);
	pfds[0].events = POLLIN | (flush_result < 0 ? POLLOUT : 0);
	pfds[0].revents = 0;
	for (int i = 0; i < 2; i++) {
		pfds[i + 1].fd = w->paste[i].fd;
		paste_generation[i] = w->paste_generation[i];
		pfds[i + 1].events = POLLIN;
		pfds[i + 1].revents = 0;
	}
	for (WlTransfer *transfer = w->transfers; transfer; transfer = transfer->next) {
		pfds[3 + transfer_poll_count].fd = transfer->fd;
		pfds[3 + transfer_poll_count].events = POLLOUT;
		pfds[3 + transfer_poll_count].revents = 0;
		transfer_fds[transfer_poll_count++] = transfer;
	}
	// The Go loop is the only reader and waits for this call before closing
	// the display. UI requests can present or send protocol requests while
	// we poll; they do not dispatch Wayland events or modify transfers.
	int wait_ms = tick_timeout(w, timeout_ms);
	pthread_mutex_unlock(&w->mu);
	int result;
	do {
		result = poll(pfds, (nfds_t)(3 + transfer_poll_count), wait_ms);
	} while (result < 0 && errno == EINTR);
	pthread_mutex_lock(&w->mu);
	if (result < 0) {
		wl_display_cancel_read(w->display);
		goto error;
	}
	if (pfds[0].revents & POLLIN) {
		if (wl_display_read_events(w->display) < 0) goto error;
	} else {
		wl_display_cancel_read(w->display);
	}
	if (pfds[0].revents & (POLLERR | POLLHUP | POLLNVAL)) goto error;
	if (wl_display_dispatch_pending(w->display) < 0) goto error;
	for (int i = 0; i < 2; i++) {
		// A new paste may have replaced (and reused the fd of) the old one.
		if (paste_generation[i] == w->paste_generation[i]) process_paste(w, i, pfds[i + 1].revents);
	}
	for (int i = 0; i < transfer_poll_count; i++) {
		process_transfer(w, transfer_fds[i], pfds[i + 3].revents);
	}
	process_repeat(w);
	pthread_mutex_unlock(&w->mu);
	return 0;

error:
	pthread_mutex_unlock(&w->mu);
	return -1;
}

void wl_window_size(WlWindow *w, int *width, int *height) {
	pthread_mutex_lock(&w->mu);
	*width = w->closed ? 0 : w->width;
	*height = w->closed ? 0 : w->height;
	pthread_mutex_unlock(&w->mu);
}

int wl_window_client_decorations(WlWindow *w) {
	if (!w) return 0;
	pthread_mutex_lock(&w->mu);
	int result = !w->server_side_decoration;
	pthread_mutex_unlock(&w->mu);
	return result;
}

int wl_window_scale(WlWindow *w) {
	if (!w) return 1;
	pthread_mutex_lock(&w->mu);
	int scale = w->closed ? 1 : w->scale;
	pthread_mutex_unlock(&w->mu);
	return scale;
}

void wl_window_start_move(WlWindow *w) {
	if (!w) return;
	pthread_mutex_lock(&w->mu);
	if (w->toplevel && w->seat && w->pointer_serial) xdg_toplevel_move(w->toplevel, w->seat, w->pointer_serial);
	pthread_mutex_unlock(&w->mu);
}

void wl_window_start_resize(WlWindow *w, int edge) {
	if (!w) return;
	pthread_mutex_lock(&w->mu);
	if (w->toplevel && w->seat && w->pointer_serial) xdg_toplevel_resize(w->toplevel, w->seat, w->pointer_serial, (uint32_t)edge);
	pthread_mutex_unlock(&w->mu);
}

void wl_window_toggle_maximize(WlWindow *w) {
	if (!w) return;
	pthread_mutex_lock(&w->mu);
	if (w->toplevel) {
		if (w->maximized) xdg_toplevel_unset_maximized(w->toplevel);
		else xdg_toplevel_set_maximized(w->toplevel);
	}
	pthread_mutex_unlock(&w->mu);
}

void wl_window_minimize(WlWindow *w) {
	if (!w) return;
	pthread_mutex_lock(&w->mu);
	if (w->toplevel) xdg_toplevel_set_minimized(w->toplevel);
	pthread_mutex_unlock(&w->mu);
}

void wl_window_set_title(WlWindow *w, const char *title) {
	if (!w) return;
	pthread_mutex_lock(&w->mu);
	if (!w->closed && w->toplevel) {
		xdg_toplevel_set_title(w->toplevel, title ? title : "");
		wl_display_flush(w->display);
	}
	pthread_mutex_unlock(&w->mu);
}

void wl_window_present(WlWindow *w, const unsigned char *pix, int stride,
                       int width, int height, const int *rects, int nrects,
                       unsigned char opacity, bool background_opacity) {
	if (!w || !pix || !rects || nrects <= 0 || stride <= 0) return;
	pthread_mutex_lock(&w->mu);
	// The compositor can resize again while the Go UI is rendering.
	if (w->closed || width != w->width || height != w->height) goto done;
	WlBuffer *buffer = get_buffer(w);
	if (!buffer) goto done;
	w->waiting_for_buffer = false;
	for (int i = 0; i < nrects; i++) {
		int64_t x = rects[i * 4];
		int64_t y = rects[i * 4 + 1];
		int64_t rw = rects[i * 4 + 2];
		int64_t rh = rects[i * 4 + 3];
		if (rw <= 0 || rh <= 0) continue;
		int64_t x2 = x + rw;
		int64_t y2 = y + rh;
		if (x < 0) x = 0;
		if (y < 0) y = 0;
		if (x2 > buffer->width) x2 = buffer->width;
		if (y2 > buffer->height) y2 = buffer->height;
		if (x >= x2 || y >= y2 || x >= buffer->width || y >= buffer->height) continue;
		add_damage(w, (int)x, (int)y, (int)(x2 - x), (int)(y2 - y));
	}
	if (w->have_damage) {
		// Damage is a compositor hint, not a guarantee that a reused buffer
		// contains the current pixels outside the damaged area.
		for (int row = 0; row < height; row++) {
			const unsigned char *restrict src = pix + (size_t)row * stride;
			unsigned char *restrict dst = buffer->data + (size_t)row * buffer->stride;
			// SHM requires premultiplied alpha. Keep the default opaque
			// conversion separate so the hot path avoids per-pixel scaling.
			if (!background_opacity && opacity != 255) {
				for (int col = 0; col < width; col++, src += 4, dst += 4) {
					dst[0] = (src[2] * opacity + 127) / 255;
					dst[1] = (src[1] * opacity + 127) / 255;
					dst[2] = (src[0] * opacity + 127) / 255;
					dst[3] = opacity;
				}
				continue;
			}
			for (int col = 0; col < width; col++, src += 4, dst += 4) {
				dst[0] = src[2];
				dst[1] = src[1];
				dst[2] = src[0];
				dst[3] = background_opacity ? src[3] : 255;
			}
		}
		buffer->scale = w->scale;
		w->pending_buffer = buffer;
		commit_pending(w);
	}

done:
	pthread_mutex_unlock(&w->mu);
}

void wl_window_set_clipboard(WlWindow *w, const char *text, int primary) {
	if (!w) return;
	int kind = primary ? 1 : 0;
	pthread_mutex_lock(&w->mu);
	if (w->closed || (kind == 0 && (!w->data_manager || !w->data_device)) ||
	    (kind == 1 && (!w->primary_manager || !w->primary_device))) goto done;
	if (!text) text = "";
	size_t text_len = strnlen(text, MAX_PASTE_BYTES + 1);
	if (text_len > MAX_PASTE_BYTES) goto done;
	WlSelection *selection = calloc(1, sizeof(*selection));
	if (!selection) goto done;
	selection->window = w;
	selection->kind = kind;
	selection->text = strdup(text);
	if (!selection->text) {
		free(selection);
		goto done;
	}
	selection->len = text_len;
	if (kind == 0) {
		selection->data_source = wl_data_device_manager_create_data_source(w->data_manager);
		if (!selection->data_source) {
			destroy_selection(selection);
			goto done;
		}
		wl_data_source_add_listener(selection->data_source, &data_source_listener, selection);
		wl_data_source_offer(selection->data_source, "text/plain;charset=utf-8");
		wl_data_source_offer(selection->data_source, "UTF8_STRING");
		wl_data_source_offer(selection->data_source, "text/plain");
	} else {
		selection->primary_source = zwp_primary_selection_device_manager_v1_create_source(w->primary_manager);
		if (!selection->primary_source) {
			destroy_selection(selection);
			goto done;
		}
		zwp_primary_selection_source_v1_add_listener(selection->primary_source, &primary_source_listener, selection);
		zwp_primary_selection_source_v1_offer(selection->primary_source, "text/plain;charset=utf-8");
		zwp_primary_selection_source_v1_offer(selection->primary_source, "UTF8_STRING");
		zwp_primary_selection_source_v1_offer(selection->primary_source, "text/plain");
	}
	WlSelection *old = w->selection_source[kind];
	w->selection_source[kind] = selection;
	w->selection_pending[kind] = true;
	publish_selections(w);
	destroy_selection(old);
	wl_display_flush(w->display);

done:
	pthread_mutex_unlock(&w->mu);
}

void wl_window_request_paste(WlWindow *w, int primary) {
	if (!w) return;
	pthread_mutex_lock(&w->mu);
	if (!w->closed) {
		int kind = primary ? 1 : 0;
		w->paste_generation[kind]++;
		start_paste(w, kind);
	}
	pthread_mutex_unlock(&w->mu);
}
