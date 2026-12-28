package vt

import (
	"slices"
	"testing"
)

func checkScrollbackLine(t *testing.T, got Line, wrapped bool, want ...Cell) {
	t.Helper()
	if got.Wrapped != wrapped || !slices.Equal(got.Cells, want) {
		t.Fatalf("got %+v, want cells %+v, wrapped %t", got, want, wrapped)
	}
}

func TestScrollbackResize(t *testing.T) {
	s := NewScrollback(3, 4)
	a, b, c := Cell{Rune: 'a'}, Cell{Rune: 'b'}, Cell{Rune: 'c'}
	d := Cell{Rune: 'd', Fg: PaletteColor(3), Bg: PaletteColor(2), Attr: AttrBold, Link: 4, Comb: [2]rune{'\u0301'}}
	blank := BlankCell(ColorDefault)
	row := []Cell{a, b, c, d}
	s.Push(row, true)
	row[3] = blank

	s.Resize(2)
	checkScrollbackLine(t, s.At(0), true, a, b)
	s.Push([]Cell{c, d}, false)
	s.Resize(6)
	first := s.At(0)
	checkScrollbackLine(t, s.At(1), false, c, d, blank, blank, blank, blank)
	checkScrollbackLine(t, first, true, a, b, c, d, blank, blank)
	s.Resize(0)
	checkScrollbackLine(t, s.At(0), true, a)
	s.Resize(4)
	checkScrollbackLine(t, s.At(0), true, a, b, c, d)
	checkScrollbackLine(t, s.At(1), false, c, d, blank, blank)
	if s.Len() != 2 || s.Dropped() != 0 {
		t.Fatalf("resize changed history: len=%d dropped=%d", s.Len(), s.Dropped())
	}
}

func TestScrollbackWideCuts(t *testing.T) {
	s := NewScrollback(2, 4)
	lead := Cell{Rune: '界', Attr: AttrWide | AttrBold, Link: 7}
	cont := Cell{Attr: AttrWideCont | AttrBold, Link: 7}
	blank := BlankCell(ColorDefault)
	s.Push([]Cell{lead, cont, lead, cont}, true)
	s.Resize(3)
	checkScrollbackLine(t, s.At(0), true, lead, cont, blank)
	s.Resize(1)
	checkScrollbackLine(t, s.At(0), true, blank)
	s.Resize(2)
	checkScrollbackLine(t, s.At(0), true, lead, cont)
	s.Resize(5)
	checkScrollbackLine(t, s.At(0), true, lead, cont, lead, cont, blank)

	// An incomplete input pair must not survive padding as a stray half.
	s.Push([]Cell{cont, lead}, false)
	checkScrollbackLine(t, s.At(1), false, blank, blank, blank, blank, blank)
}

func TestScrollbackResizeSlotReuse(t *testing.T) {
	s := NewScrollback(2, 4)
	a, b := Cell{Rune: 'a'}, Cell{Rune: 'b'}
	blank := BlankCell(ColorDefault)
	row := []Cell{a, {Rune: '界', Attr: AttrWide}, {Attr: AttrWideCont}, b}
	s.Push(row, true)
	s.Push(row, true)
	s.Resize(2)
	checkScrollbackLine(t, s.At(0), true, a, blank)
	s.Push([]Cell{b, a}, false)
	s.Resize(4)
	checkScrollbackLine(t, s.At(0), true, row...)
	checkScrollbackLine(t, s.At(1), false, b, a, blank, blank)
	if s.Len() != 2 || s.Dropped() != 1 {
		t.Fatalf("overwrite: len=%d dropped=%d", s.Len(), s.Dropped())
	}

	s.Resize(2)
	checkScrollbackLine(t, s.At(0), true, a, blank)
	s.Clear()
	if s.Len() != 0 || s.Dropped() != 3 || s.At(0).Cells != nil {
		t.Fatalf("clear: len=%d dropped=%d", s.Len(), s.Dropped())
	}
	s.Push(nil, false)
	s.Push([]Cell{b}, false)
	s.Resize(4)
	checkScrollbackLine(t, s.At(0), false, blank, blank, blank, blank)
	checkScrollbackLine(t, s.At(1), false, b, blank, blank, blank)
}

func TestScrollbackResizeAllocations(t *testing.T) {
	s := NewScrollback(1024, 80)
	row := make([]Cell, 80)
	for range s.Max() {
		s.Push(row, false)
	}
	if allocs := testing.AllocsPerRun(10, func() {
		s.Resize(40)
		s.Resize(120)
	}); allocs != 0 {
		t.Fatalf("resize allocated %v times per cycle", allocs)
	}
	// The first read may grow the row; subsequent reads reuse that storage.
	s.At(0)
	if allocs := testing.AllocsPerRun(10, func() { s.At(0) }); allocs != 0 {
		t.Fatalf("repeated access allocated %v times per read", allocs)
	}
}

func TestTerminalScrollbackResize(t *testing.T) {
	term := NewTerminal(4, 2, 2)
	term.Write([]byte("abcdX"))
	// Reflow splits the wrapped row into two history rows (ab, cd).
	term.Resize(2, 1)
	cells, wrapped := term.LineAt(0)
	if term.ScrollbackLen() != 2 || !wrapped || len(cells) != 2 || cells[1].Rune != 'b' {
		t.Fatalf("narrow history: len=%d wrapped=%t cells=%+v", term.ScrollbackLen(), wrapped, cells)
	}
	term.Resize(5, 1)
	term.ScrollLines(1)
	cells = term.VisibleLine(0)
	if term.ScrollbackLen() != 0 || len(cells) != 5 || cells[2].Rune != 'c' || cells[3].Rune != 'd' || cells[4].Rune != 'X' {
		t.Fatalf("widened viewport: %+v", cells)
	}
}
