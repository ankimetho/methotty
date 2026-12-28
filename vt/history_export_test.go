package vt

import (
	"strings"
	"testing"
)

func TestHistoryPlainText(t *testing.T) {
	term := NewTerminal(8, 1, 10)
	term.Write([]byte("\x1b[31m\x1b]8;;https://example.org\aone\x1b]8;;\a\x1b[0m\r\n\x1b[8msecret\x1b[0m!\r\nscreen"))
	term.ScrollLines(1)
	const want = "one\n      !\n"
	if got := term.ExportHistory(1024); got != want {
		t.Fatalf("history = %q", got)
	}
	term.Write([]byte("\x1b[?1049halt\r\nother"))
	if got := term.ExportHistory(1024); got != want {
		t.Fatalf("alternate screen leaked: %q", got)
	}
	fresh := NewTerminal(8, 1, 10)
	fresh.RestoreHistory(want)
	cells, _ := fresh.LineAt(0)
	if cells[0] != (Cell{Rune: 'o'}) || fresh.VisibleLine(0)[0].Rune != ' ' || fresh.ViewOffset() != 0 {
		t.Fatal("restored styling or touched the live screen")
	}
}

func TestHistoryWraps(t *testing.T) {
	term := NewTerminal(4, 1, 10)
	term.Write([]byte("abc界\u0301de\r\n12345"))
	const want = "abc界\u0301de\n1234\n"
	if got := term.ExportHistory(100); got != want {
		t.Fatalf("export = %q", got)
	}
	for _, cols := range []int{1, 4, 5, 10} {
		fresh := NewTerminal(cols, 1, 20)
		fresh.RestoreHistory(want)
		if got := fresh.ExportHistory(100); got != want {
			t.Errorf("width %d: %q", cols, got)
		}
		if cols == 4 {
			_, wrapped := fresh.LineAt(0)
			row, hard := fresh.LineAt(1)
			if !wrapped || hard || !row[0].IsWide() || !row[1].IsWideCont() || row[0].Comb[0] != '\u0301' {
				t.Fatal("lost wrap, wide pair or combining mark")
			}
		}
	}
}

func TestHistoryLimits(t *testing.T) {
	term := NewTerminal(4, 1, 2000)
	term.Write([]byte("old\r\n" + strings.Repeat("ab\r\n", 999) + "界\r\n"))
	if got := term.ExportHistory(10000); strings.Count(got, "\n") != 1000 || strings.Contains(got, "old") {
		t.Fatal("did not retain the newest 1000 rows")
	}
	if term.ExportHistory(3) != "" || term.ExportHistory(6) != "界\n" || term.ExportHistory(7) != "ab\n界\n" {
		t.Fatal("byte limit split a physical row")
	}
	for _, limit := range []int{0, 3, 2000} {
		fresh := NewTerminal(2, 1, limit)
		fresh.RestoreHistory(strings.Repeat("a", 4000) + "z\n")
		if fresh.ScrollbackLen() != min(1000, limit) || limit > 0 && fresh.ExportHistory(2) != "z\n" {
			t.Fatalf("bad restored tail for limit %d", limit)
		}
	}
}

func TestHistoryRejectsControls(t *testing.T) {
	term := NewTerminal(10, 2, 10)
	term.OnReply = func([]byte) { t.Fatal("sent reply") }
	term.OnClipboard = func(string, bool) { t.Fatal("set clipboard") }
	for _, bad := range []string{"\x1b[6n", "\x1b]52;c;YQ==\a", "\u009b6n", "\r", "\x00", "\xff"} {
		term.RestoreHistory("good\n" + bad + "\n")
		if term.ScrollbackLen() != 0 {
			t.Fatalf("accepted %q", bad)
		}
	}
}
