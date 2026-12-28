package vt

import "testing"

func TestPreparePasteModeTransitions(t *testing.T) {
	term := NewTerminal(8, 2, 0)
	// An embedded end marker must not terminate a bracketed paste early.
	input := []byte("a\r\nb\rc\nd\t界\x00\x07\x7f\u009b\x1b[201~\xff")
	const clean = "a\rb\rc\rd\t界[201~\ufffd"
	for _, step := range []struct {
		sequence string
		enabled  bool
		want     string
	}{
		{"", false, clean},
		{"\x1b[?2004h", true, "\x1b[200~" + clean + "\x1b[201~"},
		{"\x1b[?2004l", false, clean},
	} {
		term.Write([]byte(step.sequence))
		if got := term.BracketedPaste(); got != step.enabled {
			t.Fatalf("after %q: BracketedPaste() = %t, want %t", step.sequence, got, step.enabled)
		}
		if got := string(term.PreparePaste(input)); got != step.want {
			t.Fatalf("after %q: PreparePaste() = %q, want %q", step.sequence, got, step.want)
		}
	}
}
