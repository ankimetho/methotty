package render

import (
	"image/color"
	"testing"

	"methotty/config"
	"methotty/platform/fonts"
	"methotty/vt"
)

func TestDefaultThemeMatchesOriginalColors(t *testing.T) {
	r := New(nil)
	if r.fg != (color.RGBA{216, 222, 233, 255}) || r.bg != (color.RGBA{24, 28, 36, 255}) || r.selectBG != (color.RGBA{68, 85, 110, 255}) {
		t.Fatalf("default fg=%v bg=%v selection=%v", r.fg, r.bg, r.selectBG)
	}
	want := [16]color.RGBA{
		{40, 44, 52, 255}, {205, 85, 85, 255}, {105, 190, 120, 255}, {220, 180, 90, 255},
		{90, 140, 220, 255}, {180, 120, 200, 255}, {80, 190, 200, 255}, {210, 214, 220, 255},
		{100, 108, 120, 255}, {235, 110, 110, 255}, {130, 215, 140, 255}, {240, 205, 110, 255},
		{115, 165, 240, 255}, {205, 145, 225, 255}, {100, 215, 225, 255}, {245, 245, 245, 255},
	}
	if got := [16]color.RGBA(r.palette[:16]); got != want || config.Defaults().Theme.Palette() != want {
		t.Fatalf("default ANSI palette = %v", got)
	}
}

func TestSetThemeRepaintsCleanFrame(t *testing.T) {
	fs, err := fonts.Load(fonts.Config{Size: 14})
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	r := New(fs)
	cols, rows := r.Resize(320, 200)
	term := vt.NewTerminal(cols, rows, 0)
	term.Write([]byte("\x1b[41m \x1b[107m \x1b[48;5;21m \x1b[48;5;232m \x1b[48;2;1;2;3m \x1b[0m "))
	sel := Selection{Start: Position{Col: 5}, End: Position{Col: 6}, Valid: true}
	r.Draw(term, sel, true, true)
	theme := config.Theme{Name: "dracula"}
	r.SetTheme(theme)
	dirty := r.Draw(term, sel, true, true)
	if len(dirty) != 1 || dirty[0] != r.Frame().Bounds() || r.Frame().RGBAAt(0, 0) != theme.Background() {
		t.Fatalf("did not repaint the whole frame including padding: %v", dirty)
	}
	for col, want := range []color.RGBA{
		theme.Palette()[1], theme.Palette()[15], {0, 0, 255, 255}, {8, 8, 8, 255}, {1, 2, 3, 255},
		theme.Selection(), theme.Foreground(), theme.Background(),
	} {
		if got := r.Frame().RGBAAt(r.pad+col*r.Metrics().CellW, r.pad); got != want {
			t.Errorf("col %d = %v, want %v", col, got, want)
		}
	}
	if dirty := r.Draw(term, sel, true, true); len(dirty) != 0 {
		t.Fatalf("unchanged frame still dirty: %v", dirty)
	}
}
