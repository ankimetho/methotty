package render

import (
	"image/color"
	"testing"

	"methotty/config"
	"methotty/vt"
)

func TestDimDoesNotOverflow(t *testing.T) {
	if got := dim(color.RGBA{255, 192, 128, 255}); got != (color.RGBA{170, 128, 85, 255}) {
		t.Fatalf("dim = %v", got)
	}
}

func TestThemeTextContrast(t *testing.T) {
	r := New(nil)
	term := vt.NewTerminal(10, 1, 0)
	for _, name := range config.ThemeNames() {
		r.SetTheme(config.Theme{Name: name})
		for i := 0; i < 16; i++ {
			cell := vt.Cell{Rune: 'A', Fg: vt.PaletteColor(i)}
			for _, selected := range []bool{false, true} {
				fg, bg := r.colors(term, cell, selected)
				a, b := luminance(fg)+0.05, luminance(bg)+0.05
				if max(a, b)/min(a, b) < 4.5 {
					t.Errorf("%s ANSI %d selected=%v: insufficient contrast %v on %v", name, i, selected, fg, bg)
				}
			}
		}
	}
}

func TestContrastPreservesCellStyles(t *testing.T) {
	r := New(nil)
	term := vt.NewTerminal(10, 1, 0)
	cell := vt.Cell{Rune: 'A', Fg: vt.RGBColor(255, 255, 255)}
	if fg, _ := r.colors(term, cell, false); fg != (color.RGBA{255, 255, 255, 255}) {
		t.Errorf("changed readable color: %v", fg)
	}
	cell.Bg = cell.Fg
	if fg, bg := r.colors(term, cell, false); fg != bg {
		t.Error("changed explicit color pair")
	}
	cell.Attr = vt.AttrHidden
	if fg, bg := r.colors(term, cell, true); fg != bg {
		t.Error("revealed hidden text in selection")
	}
}
