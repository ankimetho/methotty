package render

import (
	"bytes"
	"image"
	"image/draw"
	"testing"

	"methotty/platform/fonts"
	"methotty/vt"
)

func textRenderer(t *testing.T) (*Renderer, *vt.Terminal) {
	t.Helper()
	fs, err := fonts.Load(fonts.Config{Family: "JetBrains Mono", Size: 18, Dirs: []string{t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fs.Close)
	r := New(fs)
	cols, rows := r.Resize(360, 80)
	return r, vt.NewTerminal(cols, rows, 0)
}

func TestLigatureToggle(t *testing.T) {
	r, term := textRenderer(t)
	term.Write([]byte("-> != == =>\x1b[41m X"))
	r.Draw(term, Selection{}, false, false)
	plain := bytes.Clone(r.frame.Pix)
	metrics := r.Metrics()
	r.SetLigatures(true)
	if dirty := r.Draw(term, Selection{}, false, false); len(dirty) != 1 || dirty[0] != r.frame.Bounds() {
		t.Fatalf("toggle dirty = %v", dirty)
	}
	if bytes.Equal(plain, r.frame.Pix) || r.Metrics() != metrics {
		t.Fatal("expected different glyphs on the same grid")
	}
	if len(r.shapes) == 0 {
		t.Fatal("no cached runs")
	}
	for i := 3; i < len(r.frame.Pix); i += 4 {
		if r.frame.Pix[i] != 255 {
			t.Fatalf("nonopaque pixel %d", i/4)
		}
	}
	r.SetLigatures(true)
	if len(r.Draw(term, Selection{}, false, false)) != 0 {
		t.Fatal("redundant toggle dirtied frame")
	}
	r.SetLigatures(false)
	r.Draw(term, Selection{}, false, false)
	if !bytes.Equal(plain, r.frame.Pix) {
		t.Fatal("toggle did not restore original pixels")
	}
}

func TestRunBoundaries(t *testing.T) {
	r, term := textRenderer(t)
	term.Write([]byte("-\x1b[31m>\x1b[0m -> ->"))
	sel := Selection{Valid: true, Start: Position{Col: 3}, End: Position{Col: 4}}
	r.Draw(term, sel, false, false)
	plain := bytes.Clone(r.frame.Pix)
	r.SetLigatures(true)
	r.Draw(term, sel, false, false)
	for y := 0; y < r.height; y++ {
		i := y * r.frame.Stride
		j := i + 4*(r.pad+6*r.Metrics().CellW)
		if !bytes.Equal(plain[i:j], r.frame.Pix[i:j]) {
			t.Fatalf("shape crossed a color or selection boundary at y=%d", y)
		}
	}
}

func TestTileMatchesMask(t *testing.T) {
	r, term := textRenderer(t)
	m := r.Metrics()
	rect := image.Rect(r.pad, r.pad, r.pad+m.CellW, r.pad+m.CellH)
	for _, attr := range []vt.Attr{0, vt.AttrBold, vt.AttrReverse, vt.AttrItalic} {
		cell := vt.Cell{Rune: 'A', Attr: attr, Fg: vt.RGBColor(90, 120, 245), Bg: vt.PaletteColor(1)}
		fg, bg := r.colors(term, cell, false)
		draw.Draw(r.frame, rect, r.brush(bg), image.Point{}, draw.Src)
		r.drawRune(cell.Rune, attr, 0, 0, fg)
		want := bytes.Clone(r.frame.Pix)
		for range 2 {
			r.drawCell(term, 0, 0, 0, cell, false)
			if !bytes.Equal(want, r.frame.Pix) {
				t.Fatalf("different composite for attr %d", attr)
			}
		}
	}
	if len(r.tiles) == 0 {
		t.Fatal("no tiles cached")
	}
}
