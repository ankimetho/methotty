package render

import (
	"image"
	"testing"

	"methotty/platform/fonts"
	"methotty/vt"
)

func TestSelectionContainsAcrossLines(t *testing.T) {
	s := Selection{Start: Position{Line: 4, Col: 8}, End: Position{Line: 2, Col: 3}, Valid: true}
	for _, tc := range []struct {
		p    Position
		want bool
	}{{Position{2, 2}, false}, {Position{2, 3}, true}, {Position{3, 0}, true}, {Position{4, 8}, false}} {
		if got := s.contains(tc.p.Line, tc.p.Col); got != tc.want {
			t.Errorf("contains(%v) = %v, want %v", tc.p, got, tc.want)
		}
	}
}

func TestResizeFrameReusesStorage(t *testing.T) {
	f := ResizeFrame(nil, 400, 200)
	pixels := &f.Pix[0]
	f = ResizeFrame(f, 396, 200)
	if f.Bounds() != image.Rect(0, 0, 396, 200) || f.Stride != 396*4 || len(f.Pix) != 396*200*4 {
		t.Fatalf("incorrect frame after resize: bounds=%v stride=%d len=%d", f.Bounds(), f.Stride, len(f.Pix))
	}
	f = ResizeFrame(f, 400, 200)
	if &f.Pix[0] != pixels {
		t.Fatal("small shrink and regrowth replaced the pixel storage")
	}
	f = ResizeFrame(f, 40, 20)
	if &f.Pix[0] == pixels || cap(f.Pix) >= 400*200*4 {
		t.Fatal("substantial shrink kept the oversized allocation")
	}
}

func TestRendererDrawsTerminal(t *testing.T) {
	fs, err := fonts.Load(fonts.Config{Size: 14})
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	r := New(fs)
	cols, rows := r.Resize(320, 200)
	term := vt.NewTerminal(cols, rows, 10)
	term.Write([]byte("hello \x1b[31mworld\x1b[0m"))
	dirty := r.Draw(term, Selection{}, true, true)
	if len(dirty) == 0 {
		t.Fatal("Draw returned no dirty rectangles")
	}
	if r.Frame() == nil {
		t.Fatal("Resize did not allocate a frame")
	}
}
