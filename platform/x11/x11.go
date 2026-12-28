// Package x11 implements platform.Window using Xlib.
package x11

/*
#cgo LDFLAGS: -lX11
#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <X11/Xatom.h>
#include <X11/keysym.h>
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

static void x11SetIdentity(Display *d, Window w, unsigned long *icon, int count) {
    XClassHint hint = {"methotty", "MethoTTY"};
    XSetClassHint(d, w, &hint);
    XChangeProperty(d, w, XInternAtom(d, "_NET_WM_ICON", False), XA_CARDINAL,
                    32, PropModeReplace, (unsigned char *)icon, count);
}

// The visual cannot change after window creation. Look for the standard
// ARGB8888 layout only when a compositing manager owns this screen.
static Window x11CreateWindow(Display *d, int width, int height, XVisualInfo *info) {
	int screen = DefaultScreen(d);
	Window root = RootWindow(d, screen);
	char name[64];
	snprintf(name, sizeof(name), "_NET_WM_CM_S%d", screen);
	Atom cm = XInternAtom(d, name, True);
	if (cm != None && XGetSelectionOwner(d, cm) != None) {
		XVisualInfo match = {.screen = screen, .depth = 32, .class = TrueColor,
			.red_mask = 0xff0000, .green_mask = 0xff00, .blue_mask = 0xff};
		int count;
		XVisualInfo *list = XGetVisualInfo(d, VisualScreenMask | VisualDepthMask |
			VisualClassMask | VisualRedMaskMask | VisualGreenMaskMask | VisualBlueMaskMask,
			&match, &count);
		if (list) {
			*info = list[0];
			XFree(list);
			XSetWindowAttributes attrs = {.background_pixel = 0xff000000, .border_pixel = 0,
				.colormap = XCreateColormap(d, root, info->visual, AllocNone)};
			// This window owns its display; XCloseDisplay releases the colormap.
			return XCreateWindow(d, root, 0, 0, width, height, 0, info->depth,
				InputOutput, info->visual, CWBackPixel | CWBorderPixel | CWColormap, &attrs);
		}
	}
	info->visual = DefaultVisual(d, screen);
	info->depth = DefaultDepth(d, screen);
	return XCreateSimpleWindow(d, root, 0, 0, width, height, 0,
		BlackPixel(d, screen), BlackPixel(d, screen));
}

static void x11SetOpacity(Display *display, Window window, unsigned long value) {
	Atom atom = XInternAtom(display, "_NET_WM_WINDOW_OPACITY", False);
	if (value == 0xffffffffUL) {
		XDeleteProperty(display, window, atom);
	} else {
		// Xlib expects a native long for each format-32 property item.
		XChangeProperty(display, window, atom, XA_CARDINAL, 32, PropModeReplace,
		                (unsigned char *)&value, 1);
	}
	XFlush(display);
}

static int x11EventType(XEvent *e) { return e->type; }
static unsigned int x11Keycode(XEvent *e) { return e->xkey.keycode; }
static unsigned int x11State(XEvent *e) { return e->xkey.state; }
static int x11X(XEvent *e) { return e->xbutton.x; }
static int x11Y(XEvent *e) { return e->xbutton.y; }
static unsigned int x11Button(XEvent *e) { return e->xbutton.button; }
static int x11MotionX(XEvent *e) { return e->xmotion.x; }
static int x11MotionY(XEvent *e) { return e->xmotion.y; }
static int x11Width(XEvent *e) { return e->xconfigure.width; }
static int x11Height(XEvent *e) { return e->xconfigure.height; }
static int x11ExposeX(XEvent *e) { return e->xexpose.x; }
static int x11ExposeY(XEvent *e) { return e->xexpose.y; }
static Atom x11MessageType(XEvent *e) { return e->xclient.message_type; }
static Atom x11MessageData(XEvent *e) { return e->xclient.data.l[0]; }
static Atom x11Selection(XEvent *e) { return e->xselection.selection; }
static Atom x11SelectionProperty(XEvent *e) { return e->xselection.property; }
static Atom x11SelectionTarget(XEvent *e) { return e->xselection.target; }
static Atom x11Requestor(XEvent *e) { return e->xselectionrequest.requestor; }
static Atom x11RequestSelection(XEvent *e) { return e->xselectionrequest.selection; }
static Atom x11RequestTarget(XEvent *e) { return e->xselectionrequest.target; }
static Atom x11RequestProperty(XEvent *e) { return e->xselectionrequest.property; }
static Time x11RequestTime(XEvent *e) { return e->xselectionrequest.time; }

static XIC x11CreateIC(XIM im, Window w) {
	return XCreateIC(im, "inputStyle", XIMPreeditNothing | XIMStatusNothing,
		"clientWindow", w, NULL);
}

static int x11Lookup(XIC ic, XEvent *e, char *buf, int n, KeySym *sym) {
	if (ic) return Xutf8LookupString(ic, &e->xkey, buf, n, sym, NULL);
	return XLookupString(&e->xkey, buf, n, sym, NULL);
}

// x11PutRGBA uploads the rw×rh sub-rectangle at (x, y) of an RGBA frame.
// The pixel buffer is handed to the XImage, so XDestroyImage releases it.
static void x11PutRGBA(Display *d, Window w, GC gc, XVisualInfo *info,
                       bool background_opacity, const unsigned char *src,
                       int stride, int x, int y, int rw, int rh) {
	if (rw <= 0 || rh <= 0) return;
	bool argb = info->depth == 32;
	char *data = malloc((size_t)rw * (size_t)rh * 4);
	if (!data) return;
	XImage *im = XCreateImage(d, info->visual, info->depth,
		ZPixmap, 0, data, rw, rh, 32, 0);
	if (!im) { free(data); return; }
	for (int yy = 0; yy < rh; yy++) {
		const unsigned char *s = src + (size_t)(y + yy) * stride + (size_t)x * 4;
		unsigned char *p = (unsigned char *)data + (size_t)yy * rw * 4;
		for (int xx = 0; xx < rw; xx++, s += 4, p += 4) {
			if (background_opacity && !argb && s[3] > 0 && s[3] < 255) {
				// Recover opaque RGB rather than displaying a darkened background.
				for (int i = 0; i < 3; i++) p[i] = (s[2-i] * 255 + s[3]/2) / s[3];
			} else {
				p[0] = s[2]; p[1] = s[1]; p[2] = s[0];
			}
			p[3] = background_opacity && argb ? s[3] : 255;
		}
	}
	XPutImage(d, w, gc, im, 0, 0, x, y, rw, rh);
	XDestroyImage(im);
}

static unsigned char *x11GetProperty(Display *d, Window w, Atom property,
                                     unsigned long *length) {
	Atom actual; int format; unsigned long n, after;
	unsigned char *data = NULL;
	if (XGetWindowProperty(d, w, property, 0, 1024*1024, True, AnyPropertyType,
		&actual, &format, &n, &after, &data) != Success) return NULL;
	*length = n;
	return data;
}

static void x11SelectionReply(Display *d, XEvent *request, Atom property,
                              Atom target, Atom utf8, Atom targets,
                              const char *text, int length) {
	XSelectionRequestEvent *req = &request->xselectionrequest;
	XEvent out;
	memset(&out, 0, sizeof(out));
	out.xselection.type = SelectionNotify;
	out.xselection.display = req->display;
	out.xselection.requestor = req->requestor;
	out.xselection.selection = req->selection;
	out.xselection.target = req->target;
	out.xselection.property = None;
	out.xselection.time = req->time;
	if (property != None) {
		if (req->target == targets) {
			Atom list[3] = { targets, utf8, XA_STRING };
			XChangeProperty(d, req->requestor, property, XA_ATOM, 32,
				PropModeReplace, (unsigned char *)list, 3);
			out.xselection.property = property;
		} else if (req->target == utf8 || req->target == XA_STRING) {
			XChangeProperty(d, req->requestor, property, req->target, 8,
				PropModeReplace, (const unsigned char *)text, length);
			out.xselection.property = property;
		}
	}
	XSendEvent(d, req->requestor, False, 0, &out);
}
*/
import "C"

import (
	"bytes"
	_ "embed"
	"errors"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"sync"
	"time"
	"unicode/utf8"
	"unsafe"

	"methotty/platform"
)

// Window is an X11 window. All Xlib calls made by the event loop are
// serialized by XInitThreads; clipboard and title calls may come from the app.
type Window struct {
	display   *C.Display
	window    C.Window
	visual    C.XVisualInfo
	gc        C.GC
	ic        C.XIC
	im        C.XIM
	wmDelete  C.Atom
	clipboard C.Atom
	primary   C.Atom
	utf8Atom  C.Atom
	targets   C.Atom
	property  C.Atom

	events            chan platform.Event
	stop              chan struct{}
	done              chan struct{}
	closeOnce         sync.Once
	mu                sync.Mutex
	clipboardText     string
	primaryText       string
	width, height     int
	opacity           float64
	backgroundOpacity bool
}

func init() { C.XInitThreads() }

//go:generate convert -background none -density 384 ../../packaging/methotty.svg -resize 128x128 -strip PNG32:methotty.png
//go:embed methotty.png
var iconPNG []byte

// EWMH uses straight ARGB pixels; Xlib expects a native long per 32-bit item.
func windowIcon() []C.ulong {
	img, err := png.Decode(bytes.NewReader(iconPNG))
	if err != nil {
		return nil
	}
	b := img.Bounds()
	data := make([]C.ulong, 2, 2+b.Dx()*b.Dy())
	data[0], data[1] = C.ulong(b.Dx()), C.ulong(b.Dy())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			p := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			data = append(data, C.ulong(p.A)<<24|C.ulong(p.R)<<16|C.ulong(p.G)<<8|C.ulong(p.B))
		}
	}
	return data
}

// Open creates and maps an X11 window.
func Open(title string, width, height int) (*Window, error) {
	if width < 1 {
		width = 800
	}
	if height < 1 {
		height = 500
	}
	d := C.XOpenDisplay(nil)
	if d == nil {
		return nil, errors.New("x11: cannot open DISPLAY")
	}
	var visual C.XVisualInfo
	w := C.x11CreateWindow(d, C.int(width), C.int(height), &visual)
	if w == 0 {
		C.XCloseDisplay(d)
		return nil, errors.New("x11: cannot create window")
	}
	win := &Window{
		display: d, window: w, visual: visual, width: width, height: height, opacity: 1,
		events: make(chan platform.Event, 128), stop: make(chan struct{}), done: make(chan struct{}),
	}
	win.wmDelete = C.XInternAtom(d, C.CString("WM_DELETE_WINDOW"), C.False)
	win.clipboard = C.XInternAtom(d, C.CString("CLIPBOARD"), C.False)
	win.primary = C.XInternAtom(d, C.CString("PRIMARY"), C.False)
	win.utf8Atom = C.XInternAtom(d, C.CString("UTF8_STRING"), C.False)
	win.targets = C.XInternAtom(d, C.CString("TARGETS"), C.False)
	win.property = C.XInternAtom(d, C.CString("METHOTTY_SELECTION"), C.False)
	C.XSetWMProtocols(d, w, &win.wmDelete, 1)
	C.XSelectInput(d, w, C.KeyPressMask|C.KeyReleaseMask|C.ButtonPressMask|C.ButtonReleaseMask|
		C.PointerMotionMask|C.ExposureMask|C.StructureNotifyMask|C.FocusChangeMask)
	win.gc = C.XCreateGC(d, w, 0, nil)
	win.im = C.XOpenIM(d, nil, nil, nil)
	if win.im != nil {
		win.ic = C.x11CreateIC(win.im, w)
	}
	icon := windowIcon()
	C.x11SetIdentity(d, w, unsafe.SliceData(icon), C.int(len(icon)))
	win.SetTitle(title)
	C.XMapWindow(d, w)
	C.XFlush(d)
	go win.loop()
	return win, nil
}

func (w *Window) Size() (int, int)              { w.mu.Lock(); defer w.mu.Unlock(); return w.width, w.height }
func (w *Window) Events() <-chan platform.Event { return w.events }

// SetOpacity asks the X11 compositor to blend the entire window.
func (w *Window) SetOpacity(opacity float64) {
	if !(opacity >= 0 && opacity <= 1) {
		opacity = 1
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.opacity = opacity
	if !w.backgroundOpacity {
		C.x11SetOpacity(w.display, w.window, C.ulong(opacity*0xffffffff+0.5))
	}
}

// SetBackgroundOpacity uses premultiplied frame alpha instead of whole-window
// opacity. Repaint the full frame after switching modes. Without a compositor
// and ARGB visual at Open, the background stays opaque (zero alpha becomes black).
func (w *Window) SetBackgroundOpacity(enabled bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.backgroundOpacity = enabled
	opacity := w.opacity
	if enabled {
		opacity = 1
	}
	C.x11SetOpacity(w.display, w.window, C.ulong(opacity*0xffffffff+0.5))
}

func (w *Window) SetTitle(title string) {
	cs := C.CString(title)
	defer C.free(unsafe.Pointer(cs))
	C.XStoreName(w.display, w.window, cs)
	C.XSetIconName(w.display, w.window, cs)
	C.XFlush(w.display)
}

func (w *Window) SetClipboard(text string, primary bool) {
	w.mu.Lock()
	if primary {
		w.primaryText = text
	} else {
		w.clipboardText = text
	}
	w.mu.Unlock()
	selection := w.clipboard
	if primary {
		selection = w.primary
	}
	C.XSetSelectionOwner(w.display, selection, w.window, C.CurrentTime)
	C.XFlush(w.display)
}

func (w *Window) RequestPaste(primary bool) {
	selection := w.clipboard
	if primary {
		selection = w.primary
	}
	if C.XGetSelectionOwner(w.display, selection) == 0 {
		w.send(platform.Event{Type: platform.EventPaste})
		return
	}
	C.XConvertSelection(w.display, selection, w.utf8Atom, w.property, w.window, C.CurrentTime)
	C.XFlush(w.display)
}

func (w *Window) Present(frame *image.RGBA, dirty []image.Rectangle) error {
	if frame == nil {
		return nil
	}
	b := frame.Bounds()
	var bounds image.Rectangle
	for _, rect := range dirty {
		rect = rect.Intersect(b)
		if rect.Empty() {
			continue
		}
		if bounds.Empty() {
			bounds = rect
		} else {
			bounds = bounds.Union(rect)
		}
	}
	if !bounds.Empty() {
		bounds = bounds.Sub(b.Min)
		w.mu.Lock()
		backgroundOpacity := w.backgroundOpacity
		w.mu.Unlock()
		C.x11PutRGBA(w.display, w.window, w.gc, &w.visual, C.bool(backgroundOpacity),
			(*C.uchar)(unsafe.Pointer(&frame.Pix[0])),
			C.int(frame.Stride), C.int(bounds.Min.X), C.int(bounds.Min.Y),
			C.int(bounds.Dx()), C.int(bounds.Dy()))
	}
	C.XFlush(w.display)
	return nil
}

func (w *Window) send(e platform.Event) {
	select {
	case w.events <- e:
	case <-w.stop:
	}
}

func mods(state C.uint) platform.Modifiers {
	var m platform.Modifiers
	if state&C.ShiftMask != 0 {
		m |= platform.ModShift
	}
	if state&C.ControlMask != 0 {
		m |= platform.ModCtrl
	}
	if state&C.Mod1Mask != 0 {
		m |= platform.ModAlt
	}
	if state&C.Mod4Mask != 0 {
		m |= platform.ModSuper
	}
	return m
}

func keyCode(sym C.KeySym) platform.KeyCode {
	switch sym {
	case C.XK_Up:
		return platform.KeyUp
	case C.XK_Down:
		return platform.KeyDown
	case C.XK_Left:
		return platform.KeyLeft
	case C.XK_Right:
		return platform.KeyRight
	case C.XK_Home:
		return platform.KeyHome
	case C.XK_End:
		return platform.KeyEnd
	case C.XK_Page_Up:
		return platform.KeyPageUp
	case C.XK_Page_Down:
		return platform.KeyPageDown
	case C.XK_Insert:
		return platform.KeyInsert
	case C.XK_Delete:
		return platform.KeyDelete
	case C.XK_Return, C.XK_KP_Enter:
		return platform.KeyEnter
	case C.XK_BackSpace:
		return platform.KeyBackspace
	case C.XK_Tab, C.XK_ISO_Left_Tab:
		return platform.KeyTab
	case C.XK_Escape:
		return platform.KeyEscape
	case C.XK_F1:
		return platform.KeyF1
	case C.XK_F2:
		return platform.KeyF2
	case C.XK_F3:
		return platform.KeyF3
	case C.XK_F4:
		return platform.KeyF4
	case C.XK_F5:
		return platform.KeyF5
	case C.XK_F6:
		return platform.KeyF6
	case C.XK_F7:
		return platform.KeyF7
	case C.XK_F8:
		return platform.KeyF8
	case C.XK_F9:
		return platform.KeyF9
	case C.XK_F10:
		return platform.KeyF10
	case C.XK_F11:
		return platform.KeyF11
	case C.XK_F12:
		return platform.KeyF12
	}
	return platform.KeyNone
}

func (w *Window) loop() {
	defer close(w.done)
	defer close(w.events)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for {
		select {
		case <-w.stop:
			return
		default:
		}
		for C.XPending(w.display) > 0 {
			var ev C.XEvent
			C.XNextEvent(w.display, &ev)
			w.handle(&ev)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (w *Window) handle(ev *C.XEvent) {
	switch C.x11EventType(ev) {
	case C.KeyPress, C.KeyRelease:
		var sym C.KeySym
		buf := make([]byte, 128)
		n := C.x11Lookup(w.ic, ev, (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf)), &sym)
		e := platform.Event{Type: platform.EventKey, Key: keyCode(sym), Mods: mods(C.x11State(ev)), Pressed: C.x11EventType(ev) == C.KeyPress}
		if n > 0 {
			e.Text = string(buf[:n])
			e.Rune, _ = utf8.DecodeRune(buf[:n])
		}
		// Control combinations such as Ctrl+'+' often have no text result.
		// Keep the unmodified ASCII keysym available for application shortcuts.
		if sym >= 32 && sym <= 126 && (n == 0 || C.x11State(ev)&C.ControlMask != 0) {
			e.Rune = rune(sym)
		}
		w.send(e)
	case C.ButtonPress, C.ButtonRelease:
		w.send(platform.Event{Type: platform.EventMouse, X: int(C.x11X(ev)), Y: int(C.x11Y(ev)),
			Button: uint8(C.x11Button(ev)), Mods: mods(C.x11State(ev)), Action: map[bool]platform.MouseAction{true: platform.MousePress, false: platform.MouseRelease}[C.x11EventType(ev) == C.ButtonPress]})
	case C.MotionNotify:
		w.send(platform.Event{Type: platform.EventMouse, X: int(C.x11MotionX(ev)), Y: int(C.x11MotionY(ev)), Mods: mods(C.x11State(ev)), Action: platform.MouseMotion})
	case C.ConfigureNotify:
		width, height := int(C.x11Width(ev)), int(C.x11Height(ev))
		w.mu.Lock()
		changed := width != w.width || height != w.height
		w.width, w.height = width, height
		w.mu.Unlock()
		if changed {
			w.send(platform.Event{Type: platform.EventResize, Width: width, Height: height})
		}
	case C.Expose:
		w.send(platform.Event{Type: platform.EventExpose, ExposeX: int(C.x11ExposeX(ev)), ExposeY: int(C.x11ExposeY(ev))})
	case C.FocusIn, C.FocusOut:
		focused := C.x11EventType(ev) == C.FocusIn
		if focused && w.ic != nil {
			C.XSetICFocus(w.ic)
		} else if w.ic != nil {
			C.XUnsetICFocus(w.ic)
		}
		w.send(platform.Event{Type: platform.EventFocus, Focused: focused})
	case C.ClientMessage:
		if C.x11MessageData(ev) == C.Atom(w.wmDelete) {
			w.send(platform.Event{Type: platform.EventClose})
		}
	case C.SelectionClear:
		// Losing ownership needs no action; the next SetClipboard claims it again.
	case C.SelectionRequest:
		selection := C.x11RequestSelection(ev)
		w.mu.Lock()
		text := w.clipboardText
		if selection == w.primary {
			text = w.primaryText
		}
		w.mu.Unlock()
		property := C.x11RequestProperty(ev)
		if property == 0 {
			property = C.x11RequestTarget(ev)
		}
		cs := C.CString(text)
		C.x11SelectionReply(w.display, ev, property, C.x11RequestTarget(ev), w.utf8Atom, w.targets, cs, C.int(len(text)))
		C.free(unsafe.Pointer(cs))
		C.XFlush(w.display)
	case C.SelectionNotify:
		if C.x11SelectionProperty(ev) == 0 {
			w.send(platform.Event{Type: platform.EventPaste})
			return
		}
		var n C.ulong
		data := C.x11GetProperty(w.display, w.window, C.x11SelectionProperty(ev), &n)
		if data != nil {
			payload := C.GoBytes(unsafe.Pointer(data), C.int(n))
			C.XFree(unsafe.Pointer(data))
			w.send(platform.Event{Type: platform.EventPaste, Data: payload})
		} else {
			w.send(platform.Event{Type: platform.EventPaste})
		}
	}
}

func (w *Window) Close() {
	w.closeOnce.Do(func() {
		close(w.stop)
		<-w.done
		if w.ic != nil {
			C.XDestroyIC(w.ic)
		}
		if w.im != nil {
			C.XCloseIM(w.im)
		}
		C.XFreeGC(w.display, w.gc)
		C.XDestroyWindow(w.display, w.window)
		C.XCloseDisplay(w.display)
	})
}
