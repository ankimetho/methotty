package app

import (
	"image"
	"strings"
	"time"

	"methotty/config"
	"methotty/platform"
	"methotty/render"
	"methotty/vt"
)

// Mouse handling follows PuTTY. The button layout is configurable:
//
//   - Left drag selects text. Double-click selects words, triple-click whole
//     lines; dragging after a multi-click extends in that unit.
//   - Alt+left drag selects a rectangular block.
//   - "compromise" (PuTTY's default): middle extends, right pastes the
//     clipboard. "xterm": right extends, middle pastes PRIMARY.
//   - Releasing the button copies the selection to CLIPBOARD and PRIMARY.
//   - Ctrl+click (or a plain click, if configured) opens the link under
//     the pointer (see links.go).
//   - With shift override, Shift bypasses an application's mouse reporting,
//     so text can still be selected and pasted in vim, htop or tmux.

type selectUnit uint8

const (
	unitChar selectUnit = iota
	unitWord
	unitLine
)

const multiClickTime = 450 * time.Millisecond

func (a *App) handleTerminalMouse(p *pane, ev platform.Event) {
	override := a.config.Mouse.ShiftOverride && ev.Mods&platform.ModShift != 0
	reporting := p.term.MouseMode() != 0 && !p.selecting && (!override || p.mouseButton != 0)
	if reporting {
		a.reportMouse(p, ev)
		return
	}
	if ev.Action == platform.MouseMotion && p.selecting {
		// Dragging past the pane edge scrolls, so selections can span more
		// than one screen.
		if ev.Y < 0 {
			p.term.ScrollLines(1)
		} else if ev.Y >= p.rect.Dy() {
			p.term.ScrollLines(-1)
		}
	}
	pos := a.mousePosition(p, ev.X, ev.Y)
	extend, paste, pastePrimary := uint8(2), uint8(3), false
	if a.config.Mouse.Buttons == config.MouseXterm {
		extend, paste, pastePrimary = 3, 2, true
	}
	if ev.Action == platform.MouseMotion && !p.selecting {
		inside := ev.X >= 0 && ev.Y >= 0 && ev.X < p.rect.Dx() && ev.Y < p.rect.Dy()
		if a.updateHover(p, pos, ev.Mods, inside) {
			a.redraw()
		}
		return
	}
	switch ev.Action {
	case platform.MousePress:
		if a.setPreview("") {
			a.redraw()
		}
		if ev.Button == 1 && ev.Mods&platform.ModCtrl != 0 && a.config.Links.Open != config.LinkOpenOff && a.openLinkAt(p, pos) {
			return
		}
		if ev.Button == 1 && ev.Mods&platform.ModCtrl != 0 && ev.Mods&platform.ModShift != 0 {
			if _, ok := p.linkAt(pos, a.config.Links); ok {
				a.openURLMenu(p, pos, image.Pt(ev.X, ev.Y))
				return
			}
		}
		switch ev.Button {
		case 1:
			a.startSelection(p, pos, ev.Mods&platform.ModAlt != 0)
		case extend:
			a.extendSelection(p, pos)
		case paste:
			a.requestPaste(pastePrimary)
		case 4:
			p.term.ScrollLines(3)
			a.draw()
		case 5:
			p.term.ScrollLines(-3)
			a.draw()
		}
	case platform.MouseMotion:
		if p.selecting {
			p.selCursor = pos
			p.updateSelection()
			a.redraw()
		}
	case platform.MouseRelease:
		if p.selecting && (ev.Button == 1 || ev.Button == extend) {
			p.selecting = false
			a.copySelection(p)
			// In "click" mode a plain click without dragging opens a link;
			// dragging still selects.
			plainClick := ev.Button == 1 && p.clicks == 1 && !p.selRect && !p.selection.Valid
			if plainClick && a.config.Links.Open == config.LinkOpenClick {
				a.openLinkAt(p, pos)
			}
		}
	}
}

func (a *App) reportMouse(p *pane, ev platform.Event) {
	pos := a.mousePosition(p, ev.X, ev.Y)
	button := ev.Button
	motion := ev.Action == platform.MouseMotion
	if motion {
		button = p.mouseButton
	}
	press := ev.Action != platform.MouseRelease
	row := pos.Line - p.term.ScrollbackLen() + p.term.ViewOffset() + 1
	if data := p.term.EncodeMouse(pos.Col+1, row, button, press, motion, mouseMods(ev.Mods)); len(data) != 0 {
		p.send(data)
	}
	switch {
	case ev.Action == platform.MousePress && button >= 1 && button <= 3:
		p.mouseButton = button
	case ev.Action == platform.MouseRelease:
		p.mouseButton = 0
	}
}

func (a *App) startSelection(p *pane, pos render.Position, rect bool) {
	now := time.Now()
	if now.Sub(p.lastClick) < multiClickTime && pos == p.lastClickPos {
		p.clicks = p.clicks%3 + 1
	} else {
		p.clicks = 1
	}
	p.lastClick, p.lastClickPos = now, pos
	p.selUnit = selectUnit(p.clicks - 1)
	p.selRect = rect && p.clicks == 1
	p.selAnchor, p.selCursor = pos, pos
	p.selecting = true
	p.updateSelection()
	a.redraw()
}

// extendSelection moves the end of the selection nearer to pos, as PuTTY's
// middle button does. Without a selection it does nothing.
func (a *App) extendSelection(p *pane, pos render.Position) {
	if !p.selection.Valid {
		return
	}
	cols := p.term.Cols()
	linear := func(q render.Position) int { return q.Line*cols + q.Col }
	if abs(linear(pos)-linear(p.selAnchor)) < abs(linear(pos)-linear(p.selCursor)) {
		p.selAnchor = p.selCursor
	}
	p.selCursor = pos
	p.selecting = true
	p.updateSelection()
	a.redraw()
}

func (a *App) copySelection(p *pane) {
	text, ok := a.selectionText(p)
	if !ok || text == "" {
		return
	}
	a.window.SetClipboard(text, true)
	a.window.SetClipboard(text, false)
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func before(x, y render.Position) bool {
	return x.Line < y.Line || x.Line == y.Line && x.Col < y.Col
}

// updateSelection derives the visible selection from anchor, cursor, unit
// and shape.
func (p *pane) updateSelection() {
	from, to := p.selAnchor, p.selCursor
	if p.selRect {
		p.selection = render.Selection{
			Start: render.Position{Line: min(from.Line, to.Line), Col: min(from.Col, to.Col)},
			End:   render.Position{Line: max(from.Line, to.Line), Col: max(from.Col, to.Col) + 1},
			Valid: from != to,
			Rect:  true,
		}
		return
	}
	if before(to, from) {
		from, to = to, from
	}
	switch p.selUnit {
	case unitWord:
		start, _ := p.wordBounds(from)
		_, end := p.wordBounds(to)
		p.selection = render.Selection{Start: render.Position{Line: from.Line, Col: start}, End: render.Position{Line: to.Line, Col: end}, Valid: true}
	case unitLine:
		first, last := from.Line, to.Line
		for first > 0 {
			if _, wrapped := p.term.LineAt(first - 1); !wrapped {
				break
			}
			first--
		}
		for last+1 < p.term.LineCount() {
			if _, wrapped := p.term.LineAt(last); !wrapped {
				break
			}
			last++
		}
		p.selection = render.Selection{Start: render.Position{Line: first}, End: render.Position{Line: last, Col: p.term.Cols()}, Valid: true}
	default:
		// A click without dragging selects nothing and leaves the clipboard
		// untouched.
		p.selection = render.Selection{Start: from, End: render.Position{Line: to.Line, Col: to.Col + 1}, Valid: from != to}
	}
}

// wordBounds returns the half-open column range of the word at pos. Outside
// a word it covers just the cell at pos.
func (p *pane) wordBounds(pos render.Position) (int, int) {
	cells, _ := p.term.LineAt(pos.Line)
	if pos.Col >= len(cells) || !vt.IsWordRune(cells[pos.Col].Rune) {
		return pos.Col, pos.Col + 1
	}
	start, end := pos.Col, pos.Col+1
	for start > 0 && vt.IsWordRune(cells[start-1].Rune) {
		start--
	}
	for end < len(cells) && vt.IsWordRune(cells[end].Rune) {
		end++
	}
	return start, end
}

// shiftSelection keeps the selection on the same text after n lines left the
// front of the scrollback.
func (p *pane) shiftSelection(n int) {
	if n <= 0 {
		return
	}
	for _, q := range []*render.Position{&p.selection.Start, &p.selection.End, &p.selAnchor, &p.selCursor, &p.lastClickPos} {
		q.Line -= n
	}
	if p.selection.Start.Line < 0 || p.selection.End.Line < 0 || p.selAnchor.Line < 0 || p.selCursor.Line < 0 {
		p.selection.Valid = false
		p.selecting = false
	}
}

func (a *App) selectionText(p *pane) (string, bool) {
	s := p.selection
	if !s.Valid {
		return "", false
	}
	var b strings.Builder
	if s.Rect {
		top, bottom := min(s.Start.Line, s.End.Line), max(s.Start.Line, s.End.Line)
		left, right := min(s.Start.Col, s.End.Col), max(s.Start.Col, s.End.Col)
		for line := top; line <= bottom && line < p.term.LineCount(); line++ {
			cells, _ := p.term.LineAt(line)
			writeCells(&b, cells, left, right, true)
			if line != bottom {
				b.WriteByte('\n')
			}
		}
		return b.String(), true
	}
	start, end := s.Start, s.End
	if before(end, start) {
		start, end = end, start
	}
	if start == end {
		return "", false
	}
	for line := start.Line; line <= end.Line && line < p.term.LineCount(); line++ {
		cells, wrapped := p.term.LineAt(line)
		from, to := 0, len(cells)
		if line == start.Line {
			from = start.Col
		}
		if line == end.Line {
			to = end.Col
		}
		// Blanks at a soft wrap belong to the text; only trim real line ends.
		writeCells(&b, cells, from, to, line == end.Line || !wrapped)
		if line != end.Line && !wrapped {
			b.WriteByte('\n')
		}
	}
	return b.String(), true
}

// writeCells appends the text of cells[from:to], optionally without
// trailing blanks.
func writeCells(b *strings.Builder, cells []vt.Cell, from, to int, trim bool) {
	from = max(0, min(from, len(cells)))
	to = max(from, min(to, len(cells)))
	for trim && to > from && (cells[to-1].Rune == ' ' || cells[to-1].Rune == 0 || cells[to-1].IsWideCont()) {
		to--
	}
	for i := from; i < to; i++ {
		c := cells[i]
		if c.IsWideCont() {
			continue
		}
		if c.Rune != 0 {
			b.WriteRune(c.Rune)
		}
		for _, mark := range c.Comb {
			if mark != 0 {
				b.WriteRune(mark)
			}
		}
	}
}
