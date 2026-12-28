package app

import (
	"bytes"
	"image"
	"testing"

	"methotty/platform"
	"methotty/platform/fonts"
	"methotty/render"
	"methotty/vt"
)

type recordingWindow struct {
	platform.Window
	damage image.Rectangle
}

func (w *recordingWindow) Present(_ *image.RGBA, dirty []image.Rectangle) error {
	w.damage = image.Rectangle{}
	for _, rect := range dirty {
		w.damage = w.damage.Union(rect)
	}
	return nil
}

func (w *recordingWindow) SetTitle(string) {}

func drawingApp(t testing.TB) (*App, *recordingWindow) {
	t.Helper()
	fs, err := fonts.Load(fonts.Config{Size: 15})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fs.Close() })
	w := &recordingWindow{}
	frame := image.NewRGBA(image.Rect(0, 0, 960, 540))
	r := render.New(fs)
	box := image.Rect(0, tabBarHeight, frame.Rect.Dx(), frame.Rect.Dy())
	cols, rows := r.Resize(box.Dx(), box.Dy())
	p := &pane{renderer: r, rect: box, term: vt.NewTerminal(cols, rows, 100)}
	tb := &tab{active: p, root: &node{pane: p, rect: box}}
	a := &App{window: w, fonts: fs, frame: frame, tabs: []*tab{tb}, focused: true, cursorOn: true}
	p.term.Write(bytes.Repeat([]byte("some text on this line\r\n"), rows/2))
	a.draw()
	return a, w
}

func TestIncrementalDrawMatchesFullFrame(t *testing.T) {
	a, w := drawingApp(t)
	p := a.active()
	for _, data := range []string{"", "hello", "\r\nxyz", "\x1b[1;1Habc", "\x1b[2K", "\x1b[?25l", "\x1b[?25h", "\x1b[2J"} {
		p.term.Write([]byte(data))
		a.cursorOn = !a.cursorOn
		a.drawChanges()
		if data == "" && w.damage.Dy() != a.fonts.Metrics().CellH {
			t.Fatalf("blink damage = %v, want one row", w.damage)
		}
		partial := bytes.Clone(a.frame.Pix)
		a.draw()
		if !bytes.Equal(partial, a.frame.Pix) {
			t.Fatalf("incremental frame differs after %q", data)
		}
	}
	a.helpOpen = true
	a.draw()
	a.helpOpen = false
	a.drawChanges()
	if w.damage != a.frame.Bounds() {
		t.Fatal("did not clear old help overlay")
	}
}

func TestCloseBackgroundTabKeepsActivePane(t *testing.T) {
	for _, exit := range []bool{false, true} {
		a, _ := drawingApp(t)
		active := a.active()
		for range 2 {
			p := &pane{term: vt.NewTerminal(10, 2, 0)}
			a.tabs = append([]*tab{{active: p, root: &node{pane: p}}}, a.tabs...)
		}
		a.activeTab = 2
		if exit {
			a.closePane(a.tabs[0].active)
		} else {
			a.handleMouse(platform.Event{Type: platform.EventMouse, Action: platform.MousePress, Button: 1, X: 150, Y: 10})
		}
		if len(a.tabs) != 2 || a.activeTab != 1 || a.active() != active {
			t.Fatalf("exit=%t: unexpected focus after close: index=%d", exit, a.activeTab)
		}
	}
}

func BenchmarkFrame(b *testing.B) {
	for _, name := range []string{"Full", "Blink"} {
		b.Run(name, func(b *testing.B) {
			a, _ := drawingApp(b)
			b.ReportAllocs()
			for b.Loop() {
				a.cursorOn = !a.cursorOn
				a.drawFrame(name == "Blink")
			}
		})
	}
}
