package shortcut

import (
	"slices"
	"testing"

	"methotty/platform"
)

func TestDefaultBindingsRoundTrip(t *testing.T) {
	m := Defaults()
	for action, list := range m {
		a := Action(action)
		if got, ok := Lookup(a.Name()); !ok || got != a || a.Label() == "" {
			t.Fatalf("invalid action metadata: %d", a)
		}
		got, err := ParseList(FormatList(list))
		if err != nil || !slices.Equal(got, list) {
			t.Fatalf("%s: round trip = %v, %v", a.Name(), got, err)
		}
		for _, b := range list {
			if owner, ok := m.Find(b); !ok || owner != a {
				t.Errorf("%s: %s triggers %d", a.Name(), b.Label(), owner)
			}
		}
	}
}

func TestBindingReassignment(t *testing.T) {
	m := Defaults()
	key, ok := FromEvent(platform.Event{Mods: platform.ModCtrl | platform.ModShift, Rune: 20})
	if !ok || key.String() != "ctrl+shift+t" || !key.Usable() {
		t.Fatalf("unexpected shortcut %v", key)
	}
	if owner, ok := m.Owner(key); !ok || owner != NewTab {
		t.Fatal("wrong initial owner")
	}
	m.Remove(key)
	m[Copy] = append(m[Copy], key)
	if owner, ok := m.Find(key); !ok || owner != Copy || m.IsDefault(NewTab) {
		t.Fatal("reassignment failed")
	}
	if (Binding{Mods: platform.ModShift, Rune: 't'}).Usable() {
		t.Fatal("would swallow ordinary typing")
	}
}

func TestParseList(t *testing.T) {
	var m Map
	if !m.IsZero() {
		t.Fatal("uninitialized map is not zero")
	}
	m[NewTab], _ = ParseList("none")
	if m.IsZero() || FormatList(m[NewTab]) != "none" {
		t.Fatal("explicitly unbound shortcut lost")
	}
	for _, s := range []string{"ctrl+", "cmd+x", "ctrl+unknown", "ctrl+a,"} {
		if _, err := ParseList(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	plus, err := Parse("Control + Plus")
	if err != nil || !plus.Matches(Binding{Mods: platform.ModCtrl | platform.ModShift, Rune: '+'}) {
		t.Fatal("Shift required to type + should not prevent match")
	}
}
