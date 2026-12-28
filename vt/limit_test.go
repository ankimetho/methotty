package vt

import "testing"

func TestLiveScrollbackLimit(t *testing.T) {
	term := NewTerminal(4, 2, 3)
	s := term.scrollback
	push := func(r rune) { s.Push([]Cell{{Rune: r}, {Rune: 'b'}, {Rune: 'c'}, {Rune: 'd'}}, false) }
	for _, r := range "12345" {
		push(r)
	}
	term.ScrollLines(3)
	s.Resize(2)
	term.SetScrollbackLimit(2)
	s.Resize(4)
	if s.Dropped() != 3 || term.ViewOffset() != 2 || s.At(0).Cells[0].Rune != '4' || s.At(0).Cells[3].Rune != 'd' {
		t.Fatal("history, width or offset lost on shrink")
	}
	term.SetScrollbackLimit(4)
	for _, r := range "678" {
		push(r)
	}
	if s.Len() != 4 || s.At(0).Cells[0].Rune != '5' || s.At(3).Cells[0].Rune != '8' {
		t.Fatal("bad ordering after growth")
	}
	term.SetScrollbackLimit(0)
	push('9')
	if s.Len() != 0 || term.ViewOffset() != 0 || s.Dropped() != 8 {
		t.Fatal("history not disabled")
	}
	term.SetScrollbackLimit(1)
	push('a')
	if s.At(0).Cells[0].Rune != 'a' {
		t.Fatal("history not restored")
	}
}
