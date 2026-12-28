package vt

import "testing"

func checkCursorPosition(t *testing.T, term *Terminal, wantX, wantY int) {
	t.Helper()
	x, y, _, _ := term.Cursor()
	if x != wantX || y != wantY {
		t.Fatalf("cursor = (%d,%d), want (%d,%d)", x, y, wantX, wantY)
	}
}

func checkRowPrefix(t *testing.T, term *Terminal, y int, want ...Cell) {
	t.Helper()
	row := term.VisibleLine(y)
	for x, cell := range want {
		if row[x] != cell {
			t.Fatalf("cell (%d,%d) = %+v, want %+v", x, y, row[x], cell)
		}
	}
}

func TestSGRColorsAndSelectiveReset(t *testing.T) {
	term := NewTerminal(10, 2, 0)
	term.Write([]byte("\x1b[1;31;104mA\x1b[38;5;255;48;2;12;34;56;4mB" +
		"\x1b[38:2::0:128:255;48:5:0;22mC\x1b[39mD\x1b[49mE\x1b[mF"))
	checkRowPrefix(t, term, 0,
		Cell{Rune: 'A', Fg: PaletteColor(1), Bg: PaletteColor(12), Attr: AttrBold},
		Cell{Rune: 'B', Fg: PaletteColor(255), Bg: RGBColor(12, 34, 56), Attr: AttrBold | AttrUnderline},
		Cell{Rune: 'C', Fg: RGBColor(0, 128, 255), Bg: PaletteColor(0), Attr: AttrUnderline},
		Cell{Rune: 'D', Bg: PaletteColor(0), Attr: AttrUnderline},
		Cell{Rune: 'E', Attr: AttrUnderline},
		Cell{Rune: 'F'},
	)
}

func TestCursorMovementAndReport(t *testing.T) {
	term := NewTerminal(8, 4, 0)
	var reply string
	term.OnReply = func(data []byte) { reply += string(data) }
	term.Write([]byte("\x1b[3;5H\x1b[A\x1b[2D\x1b[6n"))
	checkCursorPosition(t, term, 2, 1)
	if reply != "\x1b[2;3R" {
		t.Fatalf("cursor report = %q, want ESC[2;3R", reply)
	}
	term.Write([]byte("\x1b[99B\x1b[99C\x1b[?25l"))
	checkCursorPosition(t, term, 7, 3)
	if _, _, visible, _ := term.Cursor(); visible {
		t.Fatal("cursor still visible after DECTCEM reset")
	}
	term.Write([]byte("\x1b[99A\x1b[99D\x1b[?25h"))
	checkCursorPosition(t, term, 0, 0)
	if _, _, visible, _ := term.Cursor(); !visible {
		t.Fatal("cursor not visible after DECTCEM set")
	}
}

func TestStreamedUTF8AndEscapes(t *testing.T) {
	data := []byte("\x1b]2;café\x1b\\e\u0301\x1b[32m界😀\x1b[m!")
	for split := 0; split <= len(data); split++ {
		term := NewTerminal(8, 2, 0)
		term.Write(data[:split])
		term.Write(data[split:])
		t.Logf("split at byte %d", split)
		if got := term.Title(); got != "café" {
			t.Fatalf("title = %q, want café", got)
		}
		green := PaletteColor(2)
		cont := Cell{Fg: green, Attr: AttrWideCont}
		checkRowPrefix(t, term, 0,
			Cell{Rune: 'e', Comb: [2]rune{'\u0301'}},
			Cell{Rune: '界', Fg: green, Attr: AttrWide}, cont,
			Cell{Rune: '😀', Fg: green, Attr: AttrWide}, cont,
			Cell{Rune: '!'}, BlankCell(ColorDefault),
		)
		checkCursorPosition(t, term, 6, 0)
	}
}

func TestDeferredWrap(t *testing.T) {
	term := NewTerminal(3, 2, 0)
	term.Write([]byte("abc"))
	checkCursorPosition(t, term, 2, 0)
	if _, wrapped := term.LineAt(0); wrapped {
		t.Fatal("line marked wrapped before next printable character")
	}
	term.Write([]byte("\u0301"))
	checkCursorPosition(t, term, 2, 0)
	term.Write([]byte("d"))
	if _, wrapped := term.LineAt(0); !wrapped {
		t.Fatal("missing soft wrap after printing past right margin")
	}
	checkRowPrefix(t, term, 0, Cell{Rune: 'a'}, Cell{Rune: 'b'}, Cell{Rune: 'c', Comb: [2]rune{'\u0301'}})
	checkRowPrefix(t, term, 1, Cell{Rune: 'd'})
	checkCursorPosition(t, term, 1, 1)
}

func TestWrapCancelledOrDisabled(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"carriage return", "abc\rX", "Xbc"},
		{"cursor left", "abc\x1b[DX", "aXc"},
		{"autowrap off", "\x1b[?7labcdX", "abX"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			term := NewTerminal(3, 2, 0)
			term.Write([]byte(tc.input))
			row, wrapped := term.LineAt(0)
			got := string([]rune{row[0].Rune, row[1].Rune, row[2].Rune})
			if wrapped || got != tc.want {
				t.Fatalf("row = %q, wrapped = %t; want %q, unwrapped", got, wrapped, tc.want)
			}
			checkRowPrefix(t, term, 1, BlankCell(ColorDefault))
		})
	}
}

func TestAlternateScreenRestoresCursorAndPen(t *testing.T) {
	term := NewTerminal(6, 3, 0)
	term.Write([]byte("M\x1b[2;3H\x1b[31m\x1b[?1049h"))
	checkCursorPosition(t, term, 0, 0)
	checkRowPrefix(t, term, 0, BlankCell(ColorDefault))
	term.Write([]byte("\x1b[34mA"))
	checkRowPrefix(t, term, 0, Cell{Rune: 'A', Fg: PaletteColor(4)})
	term.Write([]byte("\x1b[?1049l"))
	checkCursorPosition(t, term, 2, 1)
	checkRowPrefix(t, term, 0, Cell{Rune: 'M'})
	term.Write([]byte("B"))
	checkRowPrefix(t, term, 1, BlankCell(0), BlankCell(0), Cell{Rune: 'B', Fg: PaletteColor(1)})
	term.Write([]byte("\x1b[?1049h"))
	checkRowPrefix(t, term, 0, BlankCell(ColorDefault))
	checkCursorPosition(t, term, 0, 0)
}
