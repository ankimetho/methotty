// Package platform defines the window, input, clipboard and font contracts
// used by the terminal application. Backends live in subpackages.
package platform

// Modifiers is a bit mask of keyboard modifiers.
type Modifiers uint8

const (
	ModShift Modifiers = 1 << iota
	ModCtrl
	ModAlt
	ModSuper
)

// KeyCode identifies non-character keys. Printable keys use KeyNone and are
// carried in Event.Rune / Event.Text.
type KeyCode uint8

const (
	KeyNone KeyCode = iota
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyInsert
	KeyDelete
	KeyEnter
	KeyBackspace
	KeyTab
	KeyEscape
	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
)

// EventType discriminates Event payloads.
type EventType uint8

const (
	EventKey EventType = iota
	EventMouse
	EventResize
	EventExpose
	EventClose
	EventFocus
	EventPaste
)

// MouseAction describes what happened to a mouse button or the pointer.
type MouseAction uint8

const (
	MousePress MouseAction = iota
	MouseRelease
	MouseMotion
)

// Event is the backend-neutral input/output notification. Unused fields are
// zero. Paste events own Data until the next event; consumers copy it if
// they need to retain it.
type Event struct {
	Type EventType

	// Key events.
	Key     KeyCode
	Rune    rune
	Text    string
	Mods    Modifiers
	Pressed bool

	// Mouse events. X and Y are window-relative pixels.
	X, Y   int
	Button uint8
	Action MouseAction

	// Resize / expose events.
	Width, Height int
	ExposeX       int
	ExposeY       int

	// Focus events.
	Focused bool

	// Paste events: text read from CLIPBOARD or PRIMARY. Empty Data is a
	// valid result (empty clipboard or no selection owner).
	Data []byte
}
