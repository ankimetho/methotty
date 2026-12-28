// Package shortcut defines MethoTTY's configurable keyboard shortcuts: the
// actions, their default bindings and the text form used in config.ini
// (for example "ctrl+shift+t", "f1" or "ctrl+alt+left").
package shortcut

import (
	"fmt"
	"strings"
	"unicode"

	"methotty/platform"
)

// Action identifies a command that can be bound to keys.
type Action int

const (
	Help Action = iota
	Settings
	Copy
	Paste
	NewTab
	ClosePane
	CloseTab
	NextTab
	PrevTab
	SplitVertical
	SplitHorizontal
	FocusPrev
	FocusNext
	FontLarger
	FontSmaller
	FontReset
	PageUp
	PageDown
	Search
	MaximizePane
	numActions
)

// Count is the number of actions.
const Count = int(numActions)

type info struct {
	name, label string
	defaults    string
}

var actions = [numActions]info{
	Help:            {"help", "Shortcut overview", "f1, ctrl+shift+h"},
	Settings:        {"settings", "Open settings", "ctrl+shift+s"},
	Copy:            {"copy", "Copy selection", "ctrl+shift+c"},
	Paste:           {"paste", "Paste clipboard", "ctrl+shift+v, shift+insert"},
	NewTab:          {"new-tab", "New tab", "ctrl+shift+t"},
	ClosePane:       {"close-pane", "Close pane", "ctrl+shift+w"},
	CloseTab:        {"close-tab", "Close tab", "ctrl+shift+q"},
	NextTab:         {"next-tab", "Next tab", "ctrl+tab"},
	PrevTab:         {"prev-tab", "Previous tab", "ctrl+shift+tab"},
	SplitVertical:   {"split-vertical", "Split side by side", "ctrl+shift+e"},
	SplitHorizontal: {"split-horizontal", "Split stacked", "ctrl+shift+o"},
	FocusPrev:       {"focus-prev", "Previous pane", "ctrl+alt+left, ctrl+alt+up"},
	FocusNext:       {"focus-next", "Next pane", "ctrl+alt+right, ctrl+alt+down"},
	FontLarger:      {"font-larger", "Larger font", "ctrl+plus, ctrl+equal"},
	FontSmaller:     {"font-smaller", "Smaller font", "ctrl+minus"},
	FontReset:       {"font-reset", "Reset font size", "ctrl+0"},
	PageUp:          {"page-up", "Scroll page up", "shift+pageup"},
	PageDown:        {"page-down", "Scroll page down", "shift+pagedown"},
	Search:          {"search", "Search history", "ctrl+shift+f"},
	MaximizePane:    {"maximize-pane", "Maximize / restore", "ctrl+shift+z"},
}

// Name is the action's config key, Label its menu text.
func (a Action) Name() string  { return actions[a].name }
func (a Action) Label() string { return actions[a].label }

// Lookup returns the action with the given config key.
func Lookup(name string) (Action, bool) {
	for i, info := range actions {
		if info.name == name {
			return Action(i), true
		}
	}
	return 0, false
}

// Binding is one key combination. Printable keys use Rune (lower case) and
// KeyNone; special keys use Key.
type Binding struct {
	Mods platform.Modifiers
	Key  platform.KeyCode
	Rune rune
}

var keyNames = map[string]platform.KeyCode{
	"up": platform.KeyUp, "down": platform.KeyDown, "left": platform.KeyLeft, "right": platform.KeyRight,
	"home": platform.KeyHome, "end": platform.KeyEnd, "pageup": platform.KeyPageUp, "pagedown": platform.KeyPageDown,
	"insert": platform.KeyInsert, "delete": platform.KeyDelete, "enter": platform.KeyEnter,
	"backspace": platform.KeyBackspace, "tab": platform.KeyTab, "escape": platform.KeyEscape,
	"f1": platform.KeyF1, "f2": platform.KeyF2, "f3": platform.KeyF3, "f4": platform.KeyF4,
	"f5": platform.KeyF5, "f6": platform.KeyF6, "f7": platform.KeyF7, "f8": platform.KeyF8,
	"f9": platform.KeyF9, "f10": platform.KeyF10, "f11": platform.KeyF11, "f12": platform.KeyF12,
}

// Names for characters that are awkward in a "+"-separated list.
var runeNames = map[string]rune{"plus": '+', "minus": '-', "equal": '=', "space": ' ', "comma": ','}

// Parse reads one binding such as "ctrl+shift+t".
func Parse(s string) (Binding, error) {
	var b Binding
	parts := strings.Split(strings.ToLower(strings.TrimSpace(s)), "+")
	for i, part := range parts {
		part = strings.TrimSpace(part)
		if i < len(parts)-1 {
			switch part {
			case "ctrl", "control":
				b.Mods |= platform.ModCtrl
			case "shift":
				b.Mods |= platform.ModShift
			case "alt":
				b.Mods |= platform.ModAlt
			case "super":
				b.Mods |= platform.ModSuper
			default:
				return Binding{}, fmt.Errorf("unknown modifier %q in %q", part, s)
			}
			continue
		}
		if k, ok := keyNames[part]; ok {
			b.Key = k
		} else if r, ok := runeNames[part]; ok {
			b.Rune = r
		} else if runes := []rune(part); len(runes) == 1 && unicode.IsPrint(runes[0]) {
			b.Rune = runes[0]
		} else {
			return Binding{}, fmt.Errorf("unknown key %q in %q", part, s)
		}
	}
	return b, nil
}

// ParseList reads a comma-separated list. "none" means no binding.
func ParseList(s string) ([]Binding, error) {
	if strings.TrimSpace(strings.ToLower(s)) == "none" {
		return []Binding{}, nil
	}
	var out []Binding
	for _, part := range strings.Split(s, ",") {
		b, err := Parse(part)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}

// String returns the config form, e.g. "ctrl+shift+t".
func (b Binding) String() string {
	var parts []string
	for _, m := range []struct {
		mod  platform.Modifiers
		name string
	}{{platform.ModCtrl, "ctrl"}, {platform.ModAlt, "alt"}, {platform.ModShift, "shift"}, {platform.ModSuper, "super"}} {
		if b.Mods&m.mod != 0 {
			parts = append(parts, m.name)
		}
	}
	key := ""
	for name, k := range keyNames {
		if b.Key != platform.KeyNone && k == b.Key {
			key = name
		}
	}
	if key == "" {
		key = string(b.Rune)
		for name, r := range runeNames {
			if r == b.Rune {
				key = name
			}
		}
	}
	return strings.Join(append(parts, key), "+")
}

// Label returns the menu form, e.g. "Ctrl+Shift+T".
func (b Binding) Label() string {
	parts := strings.Split(b.String(), "+")
	for i, p := range parts {
		if p == "" {
			continue
		}
		if p == "pageup" {
			p = "PgUp"
		} else if p == "pagedown" {
			p = "PgDn"
		}
		r := []rune(p)
		r[0] = unicode.ToUpper(r[0])
		parts[i] = string(r)
	}
	return strings.Join(parts, "+")
}

// FormatList is the inverse of ParseList.
func FormatList(list []Binding) string {
	if len(list) == 0 {
		return "none"
	}
	s := make([]string, len(list))
	for i, b := range list {
		s[i] = b.String()
	}
	return strings.Join(s, ", ")
}

// Usable reports whether b can be a shortcut without swallowing ordinary
// typing: printable keys need Ctrl, Alt or Super.
func (b Binding) Usable() bool {
	if b.Key == platform.KeyNone && b.Rune == 0 {
		return false
	}
	if b.Key == platform.KeyNone || b.Key == platform.KeyEnter || b.Key == platform.KeyBackspace ||
		b.Key == platform.KeyTab || b.Key == platform.KeyEscape {
		return b.Mods&(platform.ModCtrl|platform.ModAlt|platform.ModSuper) != 0
	}
	return true
}

// FromEvent converts a key press. Control codes are mapped back to letters
// and letters are lower-cased. ok is false for modifier-only presses.
func FromEvent(ev platform.Event) (Binding, bool) {
	b := Binding{Mods: ev.Mods, Key: ev.Key}
	if ev.Key == platform.KeyNone {
		r := ev.Rune
		if ev.Mods&platform.ModCtrl != 0 && r >= 1 && r <= 26 {
			r = 'a' + r - 1
		}
		b.Rune = unicode.ToLower(r)
	}
	return b, b.Key != platform.KeyNone || b.Rune > ' ' || b.Rune == ' ' && b.Mods != 0
}

// Matches reports whether a key press triggers b. For symbols such as "+"
// an extra Shift is ignored, because many layouts need Shift to type them.
func (b Binding) Matches(ev Binding) bool {
	if b.Key != ev.Key || b.Rune != ev.Rune {
		return false
	}
	if b.Mods == ev.Mods {
		return true
	}
	symbol := b.Key == platform.KeyNone && !unicode.IsLetter(b.Rune) && !unicode.IsDigit(b.Rune)
	return symbol && b.Mods|platform.ModShift == ev.Mods
}

// Map holds the bindings of every action.
type Map [numActions][]Binding

// Defaults returns the built-in bindings.
func Defaults() Map {
	var m Map
	for i, info := range actions {
		list, err := ParseList(info.defaults)
		if err != nil {
			panic(err)
		}
		m[i] = list
	}
	return m
}

// IsZero reports whether m was never initialized. An action explicitly set
// to "none" holds an empty, non-nil list.
func (m *Map) IsZero() bool {
	for _, list := range m {
		if list != nil {
			return false
		}
	}
	return true
}

// Default returns the built-in bindings of a.
func Default(a Action) []Binding { return Defaults()[a] }

// Find returns the action bound to a key press.
func (m *Map) Find(ev Binding) (Action, bool) {
	for i, list := range m {
		for _, b := range list {
			if b.Matches(ev) {
				return Action(i), true
			}
		}
	}
	return 0, false
}

// Owner returns the action that already uses b exactly, if any.
func (m *Map) Owner(b Binding) (Action, bool) {
	for i, list := range m {
		for _, existing := range list {
			if existing == b {
				return Action(i), true
			}
		}
	}
	return 0, false
}

// Remove deletes b from every action.
func (m *Map) Remove(b Binding) {
	for i, list := range m {
		out := list[:0:0]
		for _, existing := range list {
			if existing != b {
				out = append(out, existing)
			}
		}
		m[i] = out
	}
}

// IsDefault reports whether a still has its built-in bindings.
func (m *Map) IsDefault(a Action) bool {
	return FormatList(m[a]) == FormatList(Default(a))
}
