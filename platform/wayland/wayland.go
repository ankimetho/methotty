//go:build linux

// Package wayland implements the platform.Window interface with a native
// Wayland client (wl_shm + xdg-shell + xkbcommon + wl_data_device).
package wayland

/*
#cgo pkg-config: wayland-client wayland-cursor xkbcommon
#cgo LDFLAGS: -lm -lpthread
#include <stdlib.h>
#include "wl.h"
*/
import "C"

import (
	"errors"
	"image"
	"math"
	"sync"
	"sync/atomic"
	"unicode/utf8"
	"unsafe"

	"methotty/platform"
)

var (
	registryMu sync.RWMutex
	registry   = map[uintptr]*Window{}
	nextHandle atomic.Uint64
)

// Window is a native Wayland window implementing platform.Window.
type Window struct {
	handle uintptr
	cwin   *C.WlWindow
	events chan platform.Event
	stop   chan struct{}
	done   chan struct{}

	closeOnce         sync.Once
	mu                sync.Mutex
	opacity           uint8
	backgroundOpacity bool
}

var _ platform.Window = (*Window)(nil)

// Open creates a Wayland toplevel window. width and height are logical
// (surface-local) pixels; Size returns physical pixels (logical * scale).
func Open(title string, width, height int) (*Window, error) {
	handle := uintptr(nextHandle.Add(1))
	w := &Window{
		handle:  handle,
		opacity: 255,
		events:  make(chan platform.Event, 256),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
	}
	registryMu.Lock()
	registry[handle] = w
	registryMu.Unlock()

	ctitle := C.CString(title)
	defer C.free(unsafe.Pointer(ctitle))
	var cerr *C.char
	cw := C.wl_window_open(C.uintptr_t(handle), ctitle, C.int(width), C.int(height), &cerr)
	if cw == nil {
		msg := "failed to open Wayland window"
		if cerr != nil {
			msg = C.GoString(cerr)
			C.free(unsafe.Pointer(cerr))
		}
		registryMu.Lock()
		delete(registry, handle)
		registryMu.Unlock()
		return nil, errors.New(msg)
	}
	w.cwin = cw
	go w.loop()
	return w, nil
}

//export goWlEvent
func goWlEvent(handle C.uintptr_t, cev *C.WlEvent) {
	registryMu.RLock()
	w := registry[uintptr(handle)]
	registryMu.RUnlock()
	if w == nil {
		return
	}
	ev := platform.Event{
		Key:     platform.KeyCode(cev.key),
		Rune:    rune(cev.rune),
		Mods:    platform.Modifiers(cev.mods),
		Pressed: cev.pressed != 0,
		X:       int(cev.x),
		Y:       int(cev.y),
		Button:  uint8(cev.button),
		Action:  platform.MouseAction(cev.action),
		Width:   int(cev.width),
		Height:  int(cev.height),
		ExposeX: int(cev.expose_x),
		ExposeY: int(cev.expose_y),
		Focused: cev.focused != 0,
	}
	if cev.text_len > 0 {
		ev.Text = C.GoStringN(&cev.text[0], cev.text_len)
	}
	if ev.Rune == 0 && ev.Text != "" {
		r, _ := utf8.DecodeRuneInString(ev.Text)
		ev.Rune = r
	}
	switch int(cev.event_type) {
	case 0:
		ev.Type = platform.EventKey
	case 1:
		ev.Type = platform.EventMouse
	case 2:
		ev.Type = platform.EventResize
	case 3:
		ev.Type = platform.EventExpose
	case 4:
		ev.Type = platform.EventClose
	case 5:
		ev.Type = platform.EventFocus
	case 6:
		ev.Type = platform.EventPaste
		if cev.data_len > 0 && cev.data != nil {
			ev.Data = C.GoBytes(unsafe.Pointer(cev.data), cev.data_len)
		} else {
			ev.Data = []byte{}
		}
	}
	if ev.Type == platform.EventMouse && ev.Action == platform.MouseMotion || ev.Type == platform.EventResize {
		// Do not stall the Wayland event loop on disposable notifications.
		// The UI's size check also recovers a dropped resize.
		select {
		case w.events <- ev:
		default:
		}
		return
	}
	select {
	case w.events <- ev:
	case <-w.stop:
	}
}

func (w *Window) loop() {
	defer close(w.done)
	// Close waits for done before freeing cwin.
	cw := w.cwin
	for {
		select {
		case <-w.stop:
			return
		default:
		}
		result := C.wl_window_tick(cw, 10)
		C.wl_window_dispatch_events(cw)
		if result < 0 {
			select {
			case w.events <- platform.Event{Type: platform.EventClose}:
			case <-w.stop:
			}
			return
		}
	}
}

func (w *Window) Size() (int, int) {
	if w == nil {
		return 0, 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cwin == nil {
		return 0, 0
	}
	var width, height C.int
	C.wl_window_size(w.cwin, &width, &height)
	return int(width), int(height)
}

// Scale returns the current integer output scale factor (>= 1).
func (w *Window) Scale() int {
	if w == nil {
		return 1
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cwin == nil {
		return 1
	}
	s := int(C.wl_window_scale(w.cwin))
	if s < 1 {
		s = 1
	}
	return s
}

// ClientDecorations tells the app to draw its own title bar.
func (w *Window) ClientDecorations() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cwin != nil && C.wl_window_client_decorations(w.cwin) != 0
}
func (w *Window) StartMove() {
	w.mu.Lock()
	defer w.mu.Unlock()
	C.wl_window_start_move(w.cwin)
}

func (w *Window) StartResize(edge int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	C.wl_window_start_resize(w.cwin, C.int(edge))
}

func (w *Window) ToggleMaximize() {
	w.mu.Lock()
	defer w.mu.Unlock()
	C.wl_window_toggle_maximize(w.cwin)
}

func (w *Window) Minimize() {
	w.mu.Lock()
	defer w.mu.Unlock()
	C.wl_window_minimize(w.cwin)
}

func (w *Window) Events() <-chan platform.Event { return w.events }

// SetOpacity takes effect on the next full repaint by the app.
func (w *Window) SetOpacity(opacity float64) {
	if !(opacity >= 0 && opacity <= 1) {
		opacity = 1
	}
	w.mu.Lock()
	w.opacity = uint8(math.Round(opacity * 255))
	w.mu.Unlock()
}

// SetBackgroundOpacity uses premultiplied frame alpha instead of whole-window
// opacity. The caller must repaint the full frame when switching modes.
func (w *Window) SetBackgroundOpacity(enabled bool) {
	w.mu.Lock()
	w.backgroundOpacity = enabled
	w.mu.Unlock()
}

func (w *Window) Present(frame *image.RGBA, dirty []image.Rectangle) error {
	if w == nil || frame == nil || len(dirty) == 0 || len(frame.Pix) == 0 {
		return nil
	}
	bounds := frame.Bounds()
	if bounds.Empty() || frame.Stride <= 0 || frame.Stride/bounds.Dx() < 4 ||
		bounds.Dx() > math.MaxInt32 || bounds.Dy() > math.MaxInt32 || frame.Stride > math.MaxInt32 {
		return errors.New("wayland: invalid RGBA frame")
	}
	rowBytes := bounds.Dx() * 4
	if len(frame.Pix) < rowBytes || bounds.Dy()-1 > (len(frame.Pix)-rowBytes)/frame.Stride {
		return errors.New("wayland: RGBA pixel buffer is too small")
	}
	rects := make([]C.int, 0, len(dirty)*4)
	for _, r := range dirty {
		r = r.Intersect(bounds).Sub(bounds.Min)
		if r.Empty() {
			continue
		}
		rects = append(rects, C.int(r.Min.X), C.int(r.Min.Y), C.int(r.Dx()), C.int(r.Dy()))
	}
	if len(rects) == 0 {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cwin == nil {
		return nil
	}
	C.wl_window_present(w.cwin,
		(*C.uchar)(unsafe.Pointer(&frame.Pix[0])),
		C.int(frame.Stride),
		C.int(bounds.Dx()), C.int(bounds.Dy()),
		&rects[0],
		C.int(len(rects)/4), C.uchar(w.opacity), C.bool(w.backgroundOpacity))
	return nil
}

func (w *Window) SetTitle(title string) {
	if w == nil {
		return
	}
	ct := C.CString(title)
	defer C.free(unsafe.Pointer(ct))
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cwin != nil {
		C.wl_window_set_title(w.cwin, ct)
	}
}

func (w *Window) SetClipboard(text string, primary bool) {
	if w == nil {
		return
	}
	ct := C.CString(text)
	defer C.free(unsafe.Pointer(ct))
	p := C.int(0)
	if primary {
		p = 1
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cwin != nil {
		C.wl_window_set_clipboard(w.cwin, ct, p)
	}
}

func (w *Window) RequestPaste(primary bool) {
	if w == nil {
		return
	}
	p := C.int(0)
	if primary {
		p = 1
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cwin != nil {
		C.wl_window_request_paste(w.cwin, p)
	}
}

func (w *Window) Close() {
	if w == nil {
		return
	}
	w.closeOnce.Do(func() {
		close(w.stop)
		<-w.done
		w.mu.Lock()
		if w.cwin != nil {
			C.wl_window_close(w.cwin)
			w.cwin = nil
		}
		w.mu.Unlock()
		registryMu.Lock()
		if _, ok := registry[w.handle]; ok {
			delete(registry, w.handle)
			close(w.events)
		}
		registryMu.Unlock()
	})
}
