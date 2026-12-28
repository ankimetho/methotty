package vt

import (
	"bytes"
	"strings"
	"testing"
)

func TestReflowReusesHistory(t *testing.T) {
	term := NewTerminal(120, 4, 1024)
	line := append(bytes.Repeat([]byte("abcdef "), 25), '\r', '\n')
	term.Write(bytes.Repeat(line, 500))
	// Both widths need two rows per line. Once warm, allocation count
	// should reflect the small screens, not the thousand history rows.
	allocs := testing.AllocsPerRun(5, func() {
		term.Resize(100, 4)
		term.Resize(120, 4)
	})
	if allocs > 100 {
		t.Fatalf("%.0f allocations per reflow cycle", allocs)
	}
	if term.LineCount() != 1001 {
		t.Fatalf("got %d lines after reflow", term.LineCount())
	}
	for _, i := range []int{0, 500, 998} {
		checkReflowRow(t, term, i, string(line[:120]), true)
		checkReflowRow(t, term, i+1, string(line[120:175])+strings.Repeat(" ", 65), false)
	}
}

func TestReflowWrappedRingOwnership(t *testing.T) {
	term := NewTerminal(12, 1, 7)
	// Start with a nonzero ring head. Each input row then produces four
	// outputs, forcing eviction while the input is still being packed.
	term.Write(bytes.Repeat([]byte("0123456789ab\r\n"), 9))
	term.Write([]byte("abcdefghijkl\r\nmnopqrstuvwx"))
	term.Resize(3, 1)
	for i, want := range []string{"abc", "def", "ghi", "jkl", "mno", "pqr", "stu", "vwx"} {
		checkReflowRow(t, term, i, want, i%4 != 3)
	}
	term.Resize(12, 1)
	checkReflowRow(t, term, 0, "abcdefghijkl", false)
	checkReflowRow(t, term, 1, "mnopqrstuvwx", false)
}
