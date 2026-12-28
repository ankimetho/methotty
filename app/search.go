package app

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"methotty/platform"
	"methotty/vt"
)

// Half-open cell offsets in the combined scrollback and screen grid.
type searchMatch struct{ start, end int }

type searchState struct {
	open, regex bool
	query       string
	pattern     *regexp.Regexp
	err         error
	matches     []searchMatch
	current     int // -1 when there are no matches

	pane       *pane
	cols, rows int
	history    int
	dropped    uint64
}

func (a *App) openSearch() {
	if a.active() == nil || a.search.open {
		return
	}
	a.helpOpen, a.settings.open, a.dragSplit = false, false, nil
	a.setPreview("")
	a.search = searchState{open: true, current: -1}
	a.redraw()
}

func (a *App) closeSearch() {
	if a.search.open {
		a.search = searchState{}
		a.redraw()
	}
}

func (a *App) handleSearchKey(ev platform.Event) {
	s := &a.search
	if !s.open || a.active() == nil {
		return
	}
	ctrl := ev.Mods&platform.ModCtrl != 0
	r := unicode.ToLower(keyRune(ev))
	switch {
	case ev.Key == platform.KeyEscape:
		a.closeSearch()
	case ev.Key == platform.KeyEnter || ev.Key == platform.KeyF3:
		n := len(s.matches)
		if n == 0 {
			return
		}
		step := 1
		if ev.Mods&platform.ModShift != 0 {
			step = -1
		}
		s.current = (s.current + step + n) % n
		s.reveal()
		a.redraw()
	case ev.Key == platform.KeyBackspace:
		_, size := utf8.DecodeLastRuneInString(s.query)
		a.setSearchQuery(s.query[:len(s.query)-size])
	case ctrl && r == 'r':
		s.regex = !s.regex
		a.setSearchQuery(s.query)
	case ctrl && r == 'u':
		a.setSearchQuery("")
	case ctrl && r == 'v', ev.Key == platform.KeyInsert && ev.Mods == platform.ModShift:
		a.requestPaste(false)
	case ev.Key == platform.KeyNone && ev.Mods&(platform.ModCtrl|platform.ModSuper) == 0:
		text := ev.Text
		if text == "" && ev.Rune != 0 {
			text = string(ev.Rune)
		}
		a.searchPaste(text)
	}
}

func (a *App) searchPaste(text string) {
	if !a.search.open || a.active() == nil {
		return
	}
	// A search pattern applies to one logical line, not across hard breaks.
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		text = text[:i]
	}
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
	if text != "" {
		a.setSearchQuery(a.search.query + text)
	}
}

func (a *App) setSearchQuery(query string) {
	s := &a.search
	s.query, s.pattern, s.err = query, nil, nil
	if s.regex && s.query != "" {
		s.pattern, s.err = regexp.Compile(s.query)
	}
	s.refresh(a.active(), false)
	s.reveal()
	a.redraw()
}

// Called after Terminal.Write, before composing the panes: Write resets the
// viewport, so even an unchanged match may need scrolling back into view.
func (a *App) searchOutput(p *pane) {
	if a.search.open && a.search.query != "" && a.search.err == nil && p != nil && p == a.active() {
		a.search.refresh(p, true)
		a.search.reveal()
	}
}

func (s *searchState) refresh(p *pane, output bool) {
	t := p.term
	from, anchor := 0, -1
	if output && s.pane == p && s.cols == t.Cols() && s.rows == t.Rows() {
		dropped := int(t.DroppedLines() - s.dropped)
		if s.current >= 0 {
			anchor = max(0, s.matches[s.current].start-dropped*s.cols)
		}
		// Completed history lines are immutable until the ring rolls over.
		// A logical line crossing onto the mutable screen must be rescanned.
		if dropped == 0 {
			from = s.history
			for from > 0 {
				if _, wrapped := t.LineAt(from - 1); !wrapped {
					break
				}
				from--
			}
		}
	}
	s.pane, s.cols, s.rows = p, t.Cols(), t.Rows()
	s.history, s.dropped = t.ScrollbackLen(), t.DroppedLines()
	keep := sort.Search(len(s.matches), func(i int) bool { return s.matches[i].start >= from*s.cols })
	s.matches = s.matches[:keep]
	if s.query != "" && s.err == nil {
		s.scan(t, from)
	}
	s.current = len(s.matches) - 1 // start at the newest result
	if anchor >= 0 && s.current >= 0 {
		i := sort.Search(len(s.matches), func(i int) bool { return s.matches[i].start >= anchor })
		s.current = min(i, s.current)
	}
}

func (s *searchState) scan(t *vt.Terminal, from int) {
	// Both bytes.Index and regexp return byte offsets. Map each UTF-8 byte
	// back to its leading cell, including marks attached to the same cell.
	var text []byte
	var cells []int
	add := func(lo, hi int) {
		if lo == hi {
			return // zero-width regex matches have no cells to highlight
		}
		last := cells[hi-1]
		row, _ := t.LineAt(last / s.cols)
		end := last + 1
		if row[last%s.cols].IsWide() {
			end++
		}
		s.matches = append(s.matches, searchMatch{cells[lo], end})
	}
	for line := from; line < t.LineCount(); line++ {
		row, wrapped := t.LineAt(line)
		for col, c := range row {
			if c.IsWideCont() {
				continue
			}
			r := c.Rune
			if r == 0 {
				r = ' '
			}
			text = utf8.AppendRune(text, r)
			for _, mark := range c.Comb {
				if mark != 0 {
					text = utf8.AppendRune(text, mark)
				}
			}
			for len(cells) < len(text) {
				cells = append(cells, line*s.cols+col)
			}
		}
		if wrapped && line+1 < t.LineCount() {
			continue
		}
		text = bytes.TrimRight(text, " ")
		if s.pattern != nil {
			for _, pair := range s.pattern.FindAllIndex(text, -1) {
				add(pair[0], pair[1])
			}
		} else {
			for offset := 0; ; {
				i := bytes.Index(text[offset:], []byte(s.query))
				if i < 0 {
					break
				}
				offset += i + len(s.query)
				add(offset-len(s.query), offset)
			}
		}
		text, cells = text[:0], cells[:0]
	}
}

func (s *searchState) reveal() {
	if s.current < 0 {
		return
	}
	t := s.pane.term
	m := s.matches[s.current]
	first, last := m.start/s.cols, (m.end-1)/s.cols
	top := t.VisibleLineIndex(0)
	if first < top || last >= top+s.rows {
		t.ScrollLines(top - first + max(0, s.rows-(last-first+1))/2)
	}
}

func (a *App) drawSearch() {
	s, p := &a.search, a.active()
	if !s.open || p == nil {
		return
	}
	t := p.term
	if s.pane != p || s.cols != t.Cols() || s.rows != t.Rows() {
		s.refresh(p, false)
	}
	m := a.fonts.Metrics()
	top := t.VisibleLineIndex(0)
	other := image.NewUniform(color.NRGBA{255, 209, 92, 86})
	current := image.NewUniform(color.NRGBA{255, 137, 48, 158})
	i := sort.Search(len(s.matches), func(i int) bool { return s.matches[i].end > top*s.cols })
	for ; i < len(s.matches); i++ {
		hit := s.matches[i]
		if hit.start >= (top+s.rows)*s.cols {
			break
		}
		brush := other
		if i == s.current {
			brush = current
		}
		for line := max(top, hit.start/s.cols); line <= min(top+s.rows-1, (hit.end-1)/s.cols); line++ {
			left, right := max(0, hit.start-line*s.cols), min(s.cols, hit.end-line*s.cols)
			y := p.rect.Min.Y + 4 + (line-top)*m.CellH
			x := p.rect.Min.X + 4
			rect := image.Rect(x+left*m.CellW, y, x+right*m.CellW, y+m.CellH)
			draw.Draw(a.frame, rect.Intersect(p.rect), brush, image.Point{}, draw.Over)
		}
	}
	a.drawSearchBar()
}

func (a *App) drawSearchBar() {
	s := &a.search
	top, width := a.decorationHeight(), a.frame.Bounds().Dx()
	bar := image.Rect(0, top, width, top+tabBarHeight)
	bg := color.RGBA{35, 41, 51, 255}
	label := "Find:"
	if s.regex {
		label = "Regex:"
	}
	status := fmt.Sprintf("%d/%d", s.current+1, len(s.matches))
	if s.err != nil {
		bg = color.RGBA{103, 44, 48, 255}
		status = s.err.Error()
	} else {
		for _, hint := range []string{"Ctrl+R regex", "Enter/F3 next", "Shift prev", "Esc close"} {
			if uiTextWidth(status+"   "+hint) > width/2 {
				break
			}
			status += "   " + hint
		}
	}
	draw.Draw(a.frame, bar, image.NewUniform(bg), image.Point{}, draw.Src)
	drawUIText(a.frame, label, 8, top+18, width-16)
	right := width - 8 - min(width/2, uiTextWidth(status))
	drawUIText(a.frame, status, right, top+18, width-8-right)
	x := 16 + uiTextWidth(label)
	// Keep the insertion point visible and use the terminal font for Unicode.
	cellW := a.fonts.Metrics().CellW
	start := len(s.query)
	for space := right - x - 8 - cellW; start > 0; {
		r, size := utf8.DecodeLastRuneInString(s.query[:start])
		space -= vt.RuneWidth(r) * cellW
		if space < 0 {
			break
		}
		start -= size
	}
	previous := x
	for _, r := range s.query[start:] {
		if w := vt.RuneWidth(r); w > 0 {
			previous, x = x, x+w*cellW
		}
		a.drawBarText(string(r), previous, top+20, cellW)
	}
	a.drawBarText("|", x, top+20, right-x-8)
}
