package app

import (
	"bytes"
	"regexp"
	"slices"
	"testing"

	"methotty/platform"
	"methotty/vt"
)

type pasteWindow struct{ *recordingWindow }

func (w pasteWindow) RequestPaste(bool) {}

func TestSearchConsumesClicksAndLatePaste(t *testing.T) {
	a, w := drawingApp(t)
	a.window = pasteWindow{w}
	a.openSearch()
	paste := platform.Event{Type: platform.EventPaste, Data: []byte("example\nignored")}
	a.handleKey(platform.Event{Mods: platform.ModCtrl, Rune: 'v'})
	a.handleEvent(paste)
	if a.search.query != "example" {
		t.Fatal("paste did not reach search")
	}
	a.handleKey(platform.Event{Mods: platform.ModCtrl, Rune: 'v'})
	a.handleMouse(platform.Event{Action: platform.MousePress, Button: 1, X: 150, Y: 12})
	if len(a.tabs) != 1 || a.search.open {
		t.Fatal("click reached hidden close button")
	}
	// The test pane has no PTY: delivering this as shell input would panic.
	a.handleEvent(paste)
	if a.pendingPaste != nil {
		t.Fatal("late reply not discarded")
	}
}

func TestSearchLogicalLines(t *testing.T) {
	p := &pane{term: vt.NewTerminal(5, 2, 10)}
	// The first logical line straddles scrollback and the screen. The wide
	// glyph fills cells 1-2; the combining accent shares cell 4 with e.
	p.term.Write([]byte("α界xe\u0301山z\r\nend"))
	if p.term.ScrollbackLen() != 1 {
		t.Fatal("expected one row in history")
	}
	for _, tc := range []struct {
		query string
		regex bool
		want  []searchMatch
	}{
		{"界", false, []searchMatch{{1, 3}}},
		{"\u0301", false, []searchMatch{{4, 5}}},
		{"xe\u0301山", false, []searchMatch{{3, 7}}},
		{"^α界xe\u0301山z$", true, []searchMatch{{0, 8}}},
		{"[山界]", true, []searchMatch{{1, 3}, {5, 7}}},
		{"^end$", true, []searchMatch{{10, 13}}},
		{"zend", false, nil},
		{"z.*end", true, nil},
		{"^|$", true, nil},
	} {
		s := searchState{query: tc.query, regex: tc.regex}
		if tc.regex {
			s.pattern = regexp.MustCompile(tc.query)
		}
		s.refresh(p, false)
		if !slices.Equal(s.matches, tc.want) {
			t.Errorf("%q: got %v, want %v", tc.query, s.matches, tc.want)
		}
	}
}

func TestSearchLiveInput(t *testing.T) {
	a, _ := drawingApp(t)
	p := a.active()
	p.term = vt.NewTerminal(16, 2, 10)
	p.term.Write([]byte("[猫] 猫 x"))
	a.openSearch()
	s := &a.search
	a.handleSearchKey(platform.Event{Text: "["})
	if s.regex || len(s.matches) != 1 {
		t.Fatal("expected a live literal match")
	}
	a.handleSearchKey(platform.Event{Mods: platform.ModCtrl, Rune: 18}) // Ctrl+R
	if !s.regex || s.err == nil || len(s.matches) != 0 || s.current != -1 {
		t.Fatal("invalid regex retained results or did not report an error")
	}
	a.handleSearchKey(platform.Event{Key: platform.KeyEnter})
	a.searchPaste("猫]\r\nignored")
	if s.err != nil || s.query != "[猫]" || len(s.matches) != 2 {
		t.Fatalf("corrected regex: query=%q matches=%v err=%v", s.query, s.matches, s.err)
	}
	a.handleSearchKey(platform.Event{Mods: platform.ModCtrl, Rune: 'r'})
	if s.regex || len(s.matches) != 1 {
		t.Fatal("did not switch back to literal search")
	}
	for range 2 {
		a.handleSearchKey(platform.Event{Key: platform.KeyBackspace})
	}
	if s.query != "[" {
		t.Fatalf("backspace split a UTF-8 rune: %q", s.query)
	}
	a.handleSearchKey(platform.Event{Mods: platform.ModCtrl, Rune: 'u'})
	if s.query != "" || len(s.matches) != 0 || s.current != -1 {
		t.Fatal("Ctrl+U did not clear search")
	}
	a.handleSearchKey(platform.Event{Key: platform.KeyEscape})
	if s.open {
		t.Fatal("Escape did not close search")
	}
}

func TestSearchNavigationAndOutput(t *testing.T) {
	a, _ := drawingApp(t)
	p := a.active()
	p.term = vt.NewTerminal(6, 2, 4)
	p.term.Write([]byte("hit0\r\n1\r\nhit2\r\n3\r\nhit4"))
	a.openSearch()
	a.searchPaste("hit")
	check := func(want, count, line int) {
		t.Helper()
		s := &a.search
		if s.current != want || len(s.matches) != count || s.matches[want].start != line*6 {
			t.Fatalf("current=%d matches=%v, want %d of %d at line %d", s.current, s.matches, want, count, line)
		}
		if top := p.term.VisibleLineIndex(0); line < top || line >= top+p.term.Rows() {
			t.Fatalf("line %d not visible at top %d", line, top)
		}
	}
	check(2, 3, 4)
	a.handleSearchKey(platform.Event{Key: platform.KeyEnter})
	check(0, 3, 0)
	a.handleSearchKey(platform.Event{Key: platform.KeyF3, Mods: platform.ModShift})
	check(2, 3, 4)
	a.handleSearchKey(platform.Event{Key: platform.KeyEnter, Mods: platform.ModShift})
	check(1, 3, 2)
	a.searchOutput(&pane{term: vt.NewTerminal(6, 2, 0)})
	check(1, 3, 2)
	p.term.Write([]byte("\r\nhit5"))
	a.searchOutput(p)
	check(1, 4, 2)
	p.term.Write([]byte("\r\n6")) // ring drops hit0; hit2 stays selected
	a.searchOutput(p)
	check(0, 3, 1)
	a.handleSearchKey(platform.Event{Key: platform.KeyF3})
	check(1, 3, 3)
}

func TestSearchOutputRechecksWrappedHistory(t *testing.T) {
	p := &pane{term: vt.NewTerminal(4, 2, 10)}
	p.term.Write([]byte("abcdxyz\r\n"))
	s := searchState{query: "dxy"}
	s.refresh(p, false)
	if !slices.Equal(s.matches, []searchMatch{{3, 6}}) {
		t.Fatalf("initial matches = %v", s.matches)
	}
	p.term.Write([]byte("\x1b[1;1H!"))
	s.refresh(p, true)
	if len(s.matches) != 0 {
		t.Fatalf("stale cross-boundary match: %v", s.matches)
	}
}

func TestSearchOverlayOnlyTouchesComposedFrame(t *testing.T) {
	a, _ := drawingApp(t)
	p := a.active()
	p.term = vt.NewTerminal(5, 3, 10)
	p.term.Write([]byte("abc界x\r\n界x"))
	a.draw()
	base := bytes.Clone(a.frame.Pix)
	panePixels := bytes.Clone(p.renderer.Frame().Pix)
	a.search = searchState{open: true, query: "界x"}
	a.drawSearch()
	m := a.fonts.Metrics()
	pixel := func(col, row int) int {
		return a.frame.PixOffset(p.rect.Min.X+4+col*m.CellW, p.rect.Min.Y+4+row*m.CellH)
	}
	for row, mask := range []string{"...##", "#....", "###.."} {
		for col, ch := range mask {
			i := pixel(col, row)
			if changed := !bytes.Equal(base[i:i+4], a.frame.Pix[i:i+4]); changed != (ch == '#') {
				t.Fatalf("cell %d,%d changed=%t", col, row, changed)
			}
		}
	}
	i, j := pixel(3, 0), pixel(0, 2)
	if bytes.Equal(a.frame.Pix[i:i+4], a.frame.Pix[j:j+4]) {
		t.Fatal("current match is indistinguishable from other matches")
	}
	if !bytes.Equal(panePixels, p.renderer.Frame().Pix) || p.selection.Valid {
		t.Fatal("overlay changed pane pixels or selection")
	}
	a.closeSearch()
	if !bytes.Equal(base, a.frame.Pix) {
		t.Fatal("closing search left stale pixels")
	}
}
