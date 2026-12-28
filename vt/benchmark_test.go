package vt

import (
	"bytes"
	"testing"
)

func BenchmarkTerminalWrite(b *testing.B) {
	for _, tc := range []struct{ name, text string }{
		{"ASCII", "The quick brown fox jumps over the lazy dog.\r\n"},
		{"Unicode", "Grüße 世界 e\u0301 日本語\r\n"},
		{"ANSI", "\x1b[1;38;2;100;150;200mcolored\x1b[0m text\r\n"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			t := NewTerminal(120, 40, 1000)
			data := bytes.Repeat([]byte(tc.text), 64)
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				t.Write(data)
			}
		})
	}
}

// This exercises the real resize path, including rebuilding soft wraps. The
// history fits at both widths, so repeated cycles keep the workload constant.
func BenchmarkTerminalReflow(b *testing.B) {
	term := NewTerminal(120, 40, 10000)
	line := append(bytes.Repeat([]byte("abcdef "), 25), '\r', '\n')
	term.Write(bytes.Repeat(line, 5000))
	b.ReportAllocs()
	for b.Loop() {
		term.Resize(100, 40)
		term.Resize(120, 40)
	}
}

func BenchmarkScrollbackResize(b *testing.B) {
	for _, visible := range []int{0, 40} {
		name := "ResizeOnly"
		if visible != 0 {
			name = "WithViewport"
		}
		b.Run(name, func(b *testing.B) {
			s := NewScrollback(10000, 120)
			row := make([]Cell, 120)
			row[110].Rune = 'X'
			for range s.Max() {
				s.Push(row, false)
			}
			b.ReportAllocs()
			for b.Loop() {
				for _, cols := range [...]int{100, 120} {
					s.Resize(cols)
					for i := s.Len() - visible; i < s.Len(); i++ {
						if len(s.At(i).Cells) != cols {
							b.Fatal("incorrect viewport width")
						}
					}
				}
			}
		})
	}
}
