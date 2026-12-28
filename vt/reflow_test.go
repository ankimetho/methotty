package vt

import (
	"slices"
	"strings"
	"testing"
)

func checkReflowRow(t *testing.T, term *Terminal, i int, want string, wrapped bool) {
	t.Helper()
	cells, wrap := term.LineAt(i)
	var text strings.Builder
	for x, c := range cells {
		if c.IsWide() && (x+1 == len(cells) || !cells[x+1].IsWideCont()) ||
			c.IsWideCont() && (x == 0 || !cells[x-1].IsWide()) {
			t.Fatalf("orphaned wide cell at (%d,%d): %+v", x, i, c)
		}
		if !c.IsWideCont() {
			text.WriteRune(c.Rune)
			for _, r := range c.Comb {
				if r != 0 {
					text.WriteRune(r)
				}
			}
		}
	}
	if len(cells) != term.Cols() || text.String() != want || wrap != wrapped {
		t.Fatalf("line %d: got %q wrapped=%t (%d cells), want %q wrapped=%t (%d cells)", i, text.String(), wrap, len(cells), want, wrapped, term.Cols())
	}
}

func TestReflowAcrossHistory(t *testing.T) {
	term := NewTerminal(4, 2, 10)
	term.Write([]byte("HEAD\r\nabcdefghij"))
	term.ScrollLines(1)
	term.Resize(3, 2)
	if term.ScrollbackLen() != 4 || term.ViewOffset() != 2 {
		t.Fatalf("history=%d offset=%d", term.ScrollbackLen(), term.ViewOffset())
	}
	for i, want := range []string{"HEA", "D  ", "abc", "def", "ghi", "j  "} {
		checkReflowRow(t, term, i, want, i != 1 && i != 5)
	}
	term.Resize(10, 2)
	if term.ScrollbackLen() != 0 || term.ViewOffset() != 0 || term.DroppedLines() != 0 {
		t.Fatal("merging soft lines should not count as eviction")
	}
	checkReflowRow(t, term, 0, "HEAD      ", false)
	checkReflowRow(t, term, 1, "abcdefghij", false)
	checkCursorPosition(t, term, 9, 1)
	term.Write([]byte("\u0301K"))
	checkReflowRow(t, term, 1, "abcdefghij\u0301", true)
	checkReflowRow(t, term, 2, "K         ", false)
}

func TestReflowHardBreaksAndCursor(t *testing.T) {
	term := NewTerminal(8, 6, 5)
	term.Write([]byte("abcd ef\r\n\r\nxy\x1b[1;5H"))
	term.Resize(4, 6)
	checkReflowRow(t, term, 0, "abcd", true)
	checkReflowRow(t, term, 1, " ef ", false)
	checkReflowRow(t, term, 2, "    ", false)
	checkReflowRow(t, term, 3, "xy  ", false)
	checkCursorPosition(t, term, 0, 1)
	term.Write([]byte("Z"))
	term.Resize(7, 6)
	checkReflowRow(t, term, 0, "abcdZef", false)
	checkCursorPosition(t, term, 5, 0)
	term.Resize(2, 2)
	checkCursorPosition(t, term, 1, 0)
	checkReflowRow(t, term, term.ScrollbackLen(), "Ze", true)
	checkReflowRow(t, term, term.ScrollbackLen()+1, "f ", false)
}

func TestReflowUnicodeRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		text string
		cols int
	}{{"abc界\u0301😀e\u0301!", 9}, {"abc 界\u0301😀e\u0301!", 10}} {
		term := NewTerminal(4, 2, 32)
		term.Write([]byte("\x1b]8;;https://example.org\x1b\\\x1b[1;31m" + tc.text))
		term.Resize(12, 2)
		checkCursorPosition(t, term, tc.cols, 0)
		checkReflowRow(t, term, 0, tc.text+strings.Repeat(" ", 12-tc.cols), false)
		want := slices.Clone(term.VisibleLine(0))
		for _, cols := range []int{3, 1, 2, 5, 12} {
			term.Resize(cols, 2)
			for i := 0; i < term.LineCount(); i++ {
				cells, _ := term.LineAt(i)
				for x, c := range cells {
					if c.IsWide() != (x+1 < len(cells) && cells[x+1].IsWideCont()) || c.IsWideCont() && x == 0 {
						t.Fatalf("invalid pair at width %d, row %d, col %d", cols, i, x)
					}
				}
			}
		}
		if !slices.Equal(term.VisibleLine(0), want) || term.LinkURL(want[0].Link) != "https://example.org" {
			t.Fatalf("lost Unicode, rendition or link: %+v", term.VisibleLine(0))
		}
	}
}

func TestReflowWrapGapVsSpace(t *testing.T) {
	for _, tc := range []struct{ text, want string }{{"abc界d", "abc界d "}, {"abc 界d", "abc 界d"}} {
		term := NewTerminal(4, 2, 10)
		term.Write([]byte(tc.text + "\r\nX"))
		term.Resize(7, 2)
		checkReflowRow(t, term, 0, tc.want, false)
		checkReflowRow(t, term, 1, "X      ", false)
	}
}

func TestReflowSavedCursorAndBlankColumns(t *testing.T) {
	term := NewTerminal(8, 4, 4)
	term.Write([]byte("ab\x1b[7G\x1b7\r\nnext"))
	term.Resize(3, 4)
	checkCursorPosition(t, term, 1, 3)
	term.Write([]byte("\x1b8X"))
	checkReflowRow(t, term, 0, "ab ", true)
	checkReflowRow(t, term, 1, "   ", true)
	checkReflowRow(t, term, 2, "Xex", true)
	checkCursorPosition(t, term, 1, 2)
}

func TestReflowSimultaneousWidthHeight(t *testing.T) {
	term := NewTerminal(4, 2, 2)
	term.Write([]byte("abcdX"))
	term.Resize(2, 1)
	checkReflowRow(t, term, 0, "ab", true)
	checkReflowRow(t, term, 1, "cd", true)
	checkReflowRow(t, term, 2, "X ", false)
	term.Resize(5, 1)
	checkReflowRow(t, term, 0, "abcdX", false)
	term.Resize(5, 2)
	term.Write([]byte("Y"))
	checkReflowRow(t, term, 0, "abcdX", true)
	checkReflowRow(t, term, 1, "Y    ", false)
}

func TestReflowHistoryLimitAndOneRow(t *testing.T) {
	for _, limit := range []int{0, 2} {
		term := NewTerminal(8, 1, limit)
		term.Write([]byte("abcdefgh"))
		term.Resize(2, 1)
		if term.ScrollbackLen() != limit || limit > 0 && term.DroppedLines() != 1 {
			t.Fatalf("limit %d: len=%d dropped=%d", limit, term.ScrollbackLen(), term.DroppedLines())
		}
		checkReflowRow(t, term, limit, "gh", false)
		term.Write([]byte("i"))
		checkReflowRow(t, term, limit, "i ", false)
		if limit > 0 {
			checkReflowRow(t, term, 0, "ef", true)
			checkReflowRow(t, term, 1, "gh", true)
			term.Resize(6, 1)
			checkReflowRow(t, term, 0, "efghi ", false)
			if term.DroppedLines() != 2 {
				t.Fatal("eviction count changed on widening")
			}
		}
	}
}

func TestReflowWhileAlternateActive(t *testing.T) {
	term := NewTerminal(6, 2, 8)
	term.Write([]byte("abcdefghijkl\x1b[?1049hAB界Z\r\nalt"))
	term.Resize(3, 2)
	if term.ScrollbackLen() != 2 {
		t.Fatalf("history=%d", term.ScrollbackLen())
	}
	checkReflowRow(t, term, 2, "AB ", false)
	checkReflowRow(t, term, 3, "alt", false)
	term.Resize(8, 2)
	term.Write([]byte("\x1b[?1049lM"))
	checkReflowRow(t, term, 0, "abcdefgh", true)
	checkReflowRow(t, term, 1, "ijklM   ", false)
	checkCursorPosition(t, term, 5, 1)
}

func TestReflowDirectoryMarks(t *testing.T) {
	term := NewTerminal(6, 2, 3)
	term.Write([]byte("\x1b]7;file:///a\aabcdef\r\n\x1b]7;file:///b\aghijkl"))
	term.Resize(2, 2)
	for i, want := range []string{"/a", "/a", "/b", "/b", "/b"} {
		if _, dir, ok := term.DirAt(i); !ok || dir != want {
			t.Fatalf("line %d: got %q want %q", i, dir, want)
		}
	}
}
