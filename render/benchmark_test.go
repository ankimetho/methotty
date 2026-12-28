package render

import (
	"testing"

	"methotty/platform/fonts"
	"methotty/vt"
)

func BenchmarkDrawText(b *testing.B)   { benchmarkDrawText(b, false) }
func BenchmarkDrawShaped(b *testing.B) { benchmarkDrawText(b, true) }

func benchmarkDrawText(b *testing.B, shaped bool) {
	fs, err := fonts.Load(fonts.Config{Family: "JetBrains Mono", Size: 15, Dirs: []string{b.TempDir()}})
	if err != nil {
		b.Fatal(err)
	}
	defer fs.Close()
	r := New(fs)
	r.SetLigatures(shaped)
	m := r.Metrics()
	cols, rows := r.Resize(80*m.CellW+8, 24*m.CellH+8)
	term := vt.NewTerminal(cols, rows, 0)
	for i := 0; i < rows; i++ {
		if i > 0 {
			term.Write([]byte("\r\n"))
		}
		term.Write([]byte("if a != b && b >= c { return \x1b[32mvalue\x1b[0m } // 0123456789 -> hello, world!"))
	}
	r.Draw(term, Selection{}, false, false)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		term.FullRedraw()
		r.Draw(term, Selection{}, false, false)
	}
}
