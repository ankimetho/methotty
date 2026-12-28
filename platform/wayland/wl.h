#ifndef METHOTTY_WL_H
#define METHOTTY_WL_H

#include <stdbool.h>
#include <stdint.h>

typedef struct WlWindow WlWindow;

typedef struct {
	int event_type; /* platform.EventType: 0 key, 1 mouse, 2 resize, 3 expose, 4 close, 5 focus, 6 paste */
	int key;
	uint32_t rune;
	char text[64];
	int text_len;
	uint32_t mods;
	int pressed;
	int x, y;
	int button;
	int action;
	int width, height;
	int expose_x, expose_y;
	int focused;
	unsigned char *data;
	int data_len;
} WlEvent;

extern void goWlEvent(uintptr_t handle, WlEvent *ev);

WlWindow *wl_window_open(uintptr_t handle, const char *title, int width, int height, char **err);
void wl_window_close(WlWindow *w);
int wl_window_tick(WlWindow *w, int timeout_ms);
void wl_window_dispatch_events(WlWindow *w);
void wl_window_size(WlWindow *w, int *width, int *height);
int wl_window_scale(WlWindow *w);
int wl_window_client_decorations(WlWindow *w);
void wl_window_set_title(WlWindow *w, const char *title);
void wl_window_present(WlWindow *w, const unsigned char *pix, int stride,
                       int width, int height, const int *rects, int nrects,
                       unsigned char opacity, bool background_opacity);
void wl_window_set_clipboard(WlWindow *w, const char *text, int primary);
void wl_window_request_paste(WlWindow *w, int primary);
void wl_window_start_move(WlWindow *w);
void wl_window_start_resize(WlWindow *w, int edge);
void wl_window_toggle_maximize(WlWindow *w);
void wl_window_minimize(WlWindow *w);

#endif
