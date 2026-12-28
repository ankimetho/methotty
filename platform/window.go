package platform

import "image"

// Window is the decoupled rendering/input backend. The X11 implementation is
// in platform/x11; a Wayland backend can implement the same contract without
// touching app, layout, render or vt.
type Window interface {
	// Size returns the current window dimensions in pixels.
	Size() (width, height int)

	// Events delivers input and window notifications. The channel is closed
	// when the backend shuts down.
	Events() <-chan Event

	// Present copies dirty regions of an RGBA frame (origin top-left) to the
	// window. Dirty rectangles are in frame pixels and must be clipped by the
	// backend. The frame remains owned by the caller.
	Present(frame *image.RGBA, dirty []image.Rectangle) error

	// SetTitle updates the window title (UTF-8).
	SetTitle(title string)

	// SetClipboard stores text in CLIPBOARD (primary == false) or PRIMARY
	// (primary == true).
	SetClipboard(text string, primary bool)

	// RequestPaste asks the backend for the current CLIPBOARD/PRIMARY
	// contents. The result arrives asynchronously as EventPaste.
	RequestPaste(primary bool)

	// Close tears down the native window and releases backend resources.
	Close()
}
