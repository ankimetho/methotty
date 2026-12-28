package app

import (
	"image"
	"testing"

	"methotty/platform"
)

func TestKeyRuneRecoversCtrlLetter(t *testing.T) {
	ev := platform.Event{Rune: 4, Text: "\x04", Mods: platform.ModCtrl}
	if got := keyRune(ev); got != 'd' {
		t.Fatalf("keyRune() = %q, want d", got)
	}
}

func TestRemoveLeafCollapsesSplit(t *testing.T) {
	left, right := &pane{id: 1}, &pane{id: 2}
	root := &node{vertical: true, first: &node{pane: left}, second: &node{pane: right}}
	root = removeLeaf(root, right)
	if root == nil || root.pane != left {
		t.Fatal("removing one split child did not collapse to its sibling")
	}
}

func TestDividerAt(t *testing.T) {
	left, right := &pane{id: 1}, &pane{id: 2}
	root := &node{vertical: true, ratio: 0.5, first: &node{pane: left, rect: image.Rect(0, 0, 200, 100)}, second: &node{pane: right, rect: image.Rect(200, 0, 400, 100)}, rect: image.Rect(0, 0, 400, 100)}
	if got := dividerAt(root, root.rect, 200, 50); got != root {
		t.Fatal("divider was not hit at its center")
	}
	if got := dividerAt(root, root.rect, 100, 50); got != nil {
		t.Fatal("ordinary pane content was detected as divider")
	}
}

type resizeTestWindow struct {
	platform.Window
	width, height int
}

func (w *resizeTestWindow) Size() (int, int) { return w.width, w.height }

func TestWindowResizeBatch(t *testing.T) {
	a := &App{window: &resizeTestWindow{}}
	events := make(chan platform.Event, 5)
	resize := func(w, h int) platform.Event {
		return platform.Event{Type: platform.EventResize, Width: w, Height: h}
	}
	events <- platform.Event{Type: platform.EventExpose}
	events <- resize(800, 600)
	events <- platform.Event{Type: platform.EventExpose}
	events <- platform.Event{Type: platform.EventFocus, Focused: true}
	events <- resize(1000, 700)

	if a.handleWindowEvent(resize(640, 480), events) {
		t.Fatal("resize batch unexpectedly closed the app")
	}
	if got := a.frame.Bounds().Size(); got != image.Pt(800, 600) || !a.focused || len(events) != 1 {
		t.Fatalf("batch crossed input boundary: size=%v focused=%v queued=%d", got, a.focused, len(events))
	}
	a.handleWindowEvent(<-events, events)
	if got := a.frame.Bounds().Size(); got != image.Pt(1000, 700) {
		t.Fatalf("final resize = %v, want 1000x700", got)
	}
}

func TestWindowResizeBatchIsBounded(t *testing.T) {
	a := &App{window: &resizeTestWindow{}}
	events := make(chan platform.Event, 100)
	for i := range cap(events) {
		events <- platform.Event{Type: platform.EventResize, Width: 100 + i, Height: 20}
	}
	a.handleWindowEvent(platform.Event{Type: platform.EventExpose}, events)
	if len(events) == 0 {
		t.Fatal("continuous resize notifications monopolized the event loop")
	}
	if got := a.frame.Bounds().Dx(); got != 100+cap(events)-len(events)-1 {
		t.Fatalf("did not apply newest resize in the batch: width=%d queued=%d", got, len(events))
	}
}

func TestQueuedResizeDoesNotRevertLiveGeometry(t *testing.T) {
	w := &resizeTestWindow{width: 1000, height: 700}
	a := &App{window: w, frame: image.NewRGBA(image.Rect(0, 0, w.width, w.height))}
	a.handleWindowEvent(platform.Event{Type: platform.EventResize, Width: 400, Height: 300}, nil)
	if got := a.frame.Bounds().Size(); got != image.Pt(1000, 700) {
		t.Fatalf("stale resize reverted live geometry to %v", got)
	}
}

func TestMouseAfterLastTabClosed(t *testing.T) {
	a := &App{}
	a.handleMouse(platform.Event{Type: platform.EventMouse, Action: platform.MousePress, X: 250, Y: 168, Button: 1})
}

func TestWindowResizeEdges(t *testing.T) {
	a := &App{frame: image.NewRGBA(image.Rect(0, 0, 800, 600))}
	cases := []struct{ x, y, edge int }{{0, 300, 4}, {799, 300, 8}, {300, 0, 1}, {300, 599, 2}, {799, 599, 10}, {300, 300, 0}}
	for _, tc := range cases {
		if got := a.windowResizeEdge(tc.x, tc.y); got != tc.edge {
			t.Fatalf("(%d,%d): got %d, want %d", tc.x, tc.y, got, tc.edge)
		}
	}
}

func TestModifiedKey(t *testing.T) {
	if got := modifiedKey('A', 0, true); got != "\x1bOA" {
		t.Fatalf("application up = %q", got)
	}
	if got := modifiedKey('A', platform.ModCtrl, false); got != "\x1b[1;5A" {
		t.Fatalf("ctrl up = %q", got)
	}
}
