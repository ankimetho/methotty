package app

import (
	"methotty/platform"
	"methotty/render"
	"methotty/shortcut"
	"methotty/vt"
	"testing"
)

func TestRenameAndReorder(t *testing.T) {
	a, _ := drawingApp(t)
	first := a.tabs[0]
	p := &pane{renderer: render.New(a.fonts), term: vt.NewTerminal(80, 24, 10)}
	second := &tab{active: p, root: &node{pane: p}}
	a.tabs = append(a.tabs, second)
	mouse := func(x int, act platform.MouseAction) {
		a.handleMouse(platform.Event{X: x, Y: 12, Button: 1, Action: act})
	}
	click := func() { mouse(38, platform.MousePress); mouse(38, platform.MouseRelease) }
	click()
	click()
	if a.tabInput.edit != first {
		t.Fatal("double click did not start rename")
	}
	a.handleKey(platform.Event{Text: "Büro日"})
	a.handleKey(platform.Event{Key: platform.KeyBackspace})
	a.handleKey(platform.Event{Key: platform.KeyEnter})
	first.active.term.Write([]byte("\x1b]2;auto\a"))
	if a.currentTitle() != "Büro" {
		t.Fatalf("title %q", a.currentTitle())
	}
	click()
	click()
	a.handleKey(platform.Event{Text: "cancel"})
	a.handleKey(platform.Event{Key: platform.KeyEscape})
	if first.name != "Büro" {
		t.Fatal("cancel committed title")
	}
	mouse(38, platform.MousePress)
	mouse(200, platform.MouseMotion)
	mouse(200, platform.MouseRelease)
	if a.tabs[0] != second || a.tabs[1] != first || a.activeTab != 1 || a.tabInput.drag != nil {
		t.Fatal("unexpected order or focus after drag")
	}
	for range 2 {
		mouse(200, platform.MousePress)
		mouse(200, platform.MouseRelease)
	}
	a.handleKey(platform.Event{Key: platform.KeyBackspace})
	a.handleKey(platform.Event{Key: platform.KeyEnter})
	if a.currentTitle() != "auto" {
		t.Fatal("clearing title did not restore OSC title")
	}
}

func TestMaximizeRestoreAndClose(t *testing.T) {
	a, _ := drawingApp(t)
	tb := a.tabs[0]
	first := a.active()
	full := first.rect
	other := &pane{renderer: render.New(a.fonts), term: vt.NewTerminal(80, 24, 10)}
	root := &node{vertical: true, ratio: .35, first: tb.root, second: &node{pane: other}}
	tb.root = root
	a.layout()
	left, right := first.rect, other.rect
	a.config.Shortcuts = shortcut.Defaults()
	key := platform.Event{Rune: 'z', Mods: platform.ModCtrl | platform.ModShift}
	a.handleKey(key)
	if !tb.maximized || first.rect != full || a.containsPane(other) || a.paneAt(850, 100) != first {
		t.Fatal("hidden pane still visible")
	}
	a.focusPane(1)
	if other.rect != full || a.paneAt(10, 100) != other {
		t.Fatal("maximized focus did not follow active pane")
	}
	a.handleKey(key)
	if tb.root != root || tb.maximized || first.rect != left || other.rect != right {
		t.Fatal("split geometry lost")
	}
	a.toggleMaximized()
	a.closePane(other)
	if tb.maximized || a.active() != first || first.rect != full {
		t.Fatal("closing maximized pane did not restore sibling")
	}
}
