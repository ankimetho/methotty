package vt

import "slices"

// Line is one scrollback row. Cells is owned by the scrollback ring and
// reused when the line is overwritten.
type Line struct {
	Cells   []Cell
	Wrapped bool
}

// A scrollbackLine keeps its full width even when At exposes only a prefix.
// If that prefix splits a wide glyph, save just the lead cell rather than
// copying the entire row to blank its right edge.
type scrollbackLine struct {
	Line
	gap  bool // last column skipped to wrap a wide glyph
	cut  int  // width with a temporarily blanked lead, or zero
	lead Cell
}

// Scrollback is a bounded ring of terminal lines. Grow metadata on demand
// for large limits, then reuse rows when overwriting old lines.
type Scrollback struct {
	lines []scrollbackLine
	max   int
	cols  int
	head  int // index of oldest line
	count int
	// dropped counts lines removed from the front since creation. Combined
	// line indices shift down by one for every dropped line.
	dropped uint64
}

// NewScrollback creates a ring buffer holding up to max lines of cols cells.
// A max <= 0 disables scrollback.
func NewScrollback(max, cols int) *Scrollback {
	if max < 0 {
		max = 0
	}
	if cols < 1 {
		cols = 1
	}
	return &Scrollback{max: max, cols: cols, lines: make([]scrollbackLine, min(max, 10000))}
}

// Len returns the number of stored lines.
func (s *Scrollback) Len() int { return s.count }

// Max returns the configured capacity in lines.
func (s *Scrollback) Max() int { return s.max }

// Push appends a copy of cells. The oldest line is dropped when full.
func (s *Scrollback) Push(cells []Cell, wrapped bool) {
	s.push(cells, wrapped, false)
}

func (s *Scrollback) push(cells []Cell, wrapped, gap bool) {
	if s == nil || s.max == 0 {
		return
	}
	line := s.nextLine()
	if cap(line.Cells) < len(cells) {
		line.Cells = make([]Cell, len(cells))
	} else {
		line.Cells = line.Cells[:len(cells)]
	}
	copy(line.Cells, cells)
	sanitizeWideRow(line.Cells)
	line.cut = 0
	line.Wrapped, line.gap = wrapped, wrapped && gap
}

// nextLine reserves the next slot in a non-disabled ring.
func (s *Scrollback) nextLine() *scrollbackLine {
	var idx int
	if s.count == s.max {
		idx = s.head
		s.head = (s.head + 1) % s.max
		s.dropped++
	} else {
		idx = (s.head + s.count) % s.max
		s.count++
	}
	if idx == len(s.lines) {
		s.lines = append(s.lines, scrollbackLine{})
	}
	return &s.lines[idx]
}

// At returns the i-th oldest line (0 is oldest). The returned slice is owned
// by the scrollback and is only valid until the next Push/Resize/Clear.
func (s *Scrollback) At(i int) Line {
	if s == nil || i < 0 || i >= s.count {
		return Line{}
	}
	line := &s.lines[(s.head+i)%s.max]
	cols := s.cols
	if line.cut != 0 && line.cut != cols {
		line.Cells[line.cut-1] = line.lead
		line.cut = 0
	}
	if n := len(line.Cells); n < cols {
		line.Cells = slices.Grow(line.Cells, cols-n)[:cols]
		for j := n; j < cols; j++ {
			line.Cells[j] = BlankCell(ColorDefault)
		}
	}
	if line.Cells[cols-1].IsWide() {
		line.cut = cols
		line.lead = line.Cells[cols-1]
		line.Cells[cols-1] = BlankCell(ColorDefault)
	}
	return Line{Cells: line.Cells[:cols:cols], Wrapped: line.Wrapped}
}

// Dropped returns how many lines were removed from the front so far.
func (s *Scrollback) Dropped() uint64 {
	if s == nil {
		return 0
	}
	return s.dropped
}

// Clear removes all stored lines while keeping the ring allocation.
func (s *Scrollback) Clear() {
	if s == nil {
		return
	}
	s.dropped += uint64(s.count)
	s.head = 0
	s.count = 0
}

// SetScrollbackLimit retains the newest lines and their original widths.
// Transfer row ownership in chronological order, including temporarily hidden cells.
func (t *Terminal) SetScrollbackLimit(limit int) {
	s := t.scrollback
	limit = max(0, limit)
	if limit == s.max {
		return
	}
	keep := min(limit, s.count)
	drop := s.count - keep
	lines := make([]scrollbackLine, keep)
	for i := range lines {
		lines[i] = s.lines[(s.head+drop+i)%s.max]
	}
	s.lines, s.max, s.head, s.count = lines, limit, 0, keep
	t.reflowLines = nil
	s.dropped += uint64(drop)
	t.viewOffset = min(t.viewOffset, keep)
	t.pruneImages()
	t.FullRedraw()
}

// Resize changes the visible width without reflowing or discarding history.
// At adjusts only rows that are read, so resizing is independent of ring size.
// Terminal.Resize instead reflows history and the main grid together.
func (s *Scrollback) Resize(cols int) {
	if s == nil {
		return
	}
	if cols < 1 {
		cols = 1
	}
	s.cols = cols
}

// reflowBuffer keeps the last screenful of output in a sliding window.
// Earlier rows spill into a bounded ring, even for a single enormous soft
// line. Store only used cells; At pads history lazily when it is displayed.
type reflowBuffer struct {
	history      Scrollback
	input        *Scrollback
	read, reused int
	window       []Line
	row          []Cell
	y            int // output row before history eviction
	live, saved  savedCursor
	autoWrap     bool
}

// Stop when another row would push the live cursor into scrollback.
func (b *reflowBuffer) finish(wrapped bool) bool {
	full := b.live.y >= 0 && b.y-b.live.y+1 == len(b.window)
	slot := &b.window[b.y%len(b.window)]
	if b.y >= len(b.window) && b.history.max > 0 {
		line := b.history.nextLine()
		// Narrowing may finish several rows while pack is still reading one
		// input row. Only take buffers from fully consumed history rows.
		if line.Cells == nil && b.reused < b.read {
			old := &b.input.lines[(b.input.head+b.reused)%b.input.max]
			line.Cells, old.Cells = old.Cells, nil
			b.reused++
		}
		// pack already keeps wide pairs intact.
		line.Cells = append(line.Cells[:0], slot.Cells...)
		line.Wrapped, line.gap = slot.Wrapped, slot.Wrapped && len(slot.Cells) < b.history.cols
	}
	b.row, slot.Cells = slot.Cells[:0], b.row
	slot.Wrapped = wrapped && !full
	b.y++
	return full
}

// cursor maps the next insertion point. At an exact right edge it belongs
// to the previous row until another printable character actually wraps.
func (b *reflowBuffer) cursor(c *savedCursor) {
	c.x, c.y = len(b.row), b.y
	c.wrapNext = c.x == b.history.cols && b.autoWrap
	c.x = min(c.x, b.history.cols-1)
}

// reflowLine reads the main screen even while a full-screen application is
// using the alternate screen. Only a soft break consumes the whole row.
func (t *Terminal) reflowLine(i int) ([]Cell, bool) {
	s := t.scrollback
	var cells []Cell
	var wrapped, gap bool
	if i < s.count {
		line := &s.lines[(s.head+i)%s.max]
		cells, wrapped, gap = line.Cells, line.Wrapped, line.gap
	} else {
		y := i - s.count
		cells = t.main.cells[y*t.cols : (y+1)*t.cols]
		wrapped, gap = t.main.wrapped[y], t.mainGaps[y]
	}
	if wrapped {
		if gap && len(cells) == t.cols {
			cells = cells[:len(cells)-1]
		}
	} else {
		for len(cells) > 0 && cells[len(cells)-1] == BlankCell(ColorDefault) {
			cells = cells[:len(cells)-1]
		}
	}
	return cells, wrapped
}

// insertionColumn returns -1 when the cursor belongs to another row.
func insertionColumn(row, y, x int, pending bool) int {
	if row != y {
		return -1
	}
	if pending {
		return x + 1
	}
	return x
}

// pack appends one input row, returning its new starting row and whether
// the screen is full. Break before a wide pair, never between its halves.
func (b *reflowBuffer) pack(cells []Cell, oldCols, cx, sx int) (int, bool) {
	cols, start := b.history.cols, b.y
	// Retain blank columns up to either cursor on a trimmed screen row.
	cells = cells[:max(len(cells), cx, sx)]
	for x := 0; x < len(cells); {
		c := cells[x]
		width := 1
		if c.IsWide() {
			width = 2
		}
		// A single-column grid cannot hold a pair. Keep its rune and
		// attributes in one cell and reconstruct the pair on widening.
		wide := cols > 1 && (c.IsWide() || oldCols == 1 && IsWide(c.Rune))
		if len(b.row) == cols || wide && len(b.row) == cols-1 {
			full := b.finish(true)
			if x == 0 {
				start = b.y
			}
			if full {
				return start, true
			}
		}
		// Away from cursors and single-column conversions, copy whole
		// runs. Only a wide lead at the split needs to move back.
		if cx < 0 && sx < 0 && cols > 1 && oldCols > 1 {
			end := min(len(cells), x+cols-len(b.row))
			if end < len(cells) && cells[end-1].IsWide() {
				end--
			}
			b.row = append(b.row, cells[x:end]...)
			x = end
			continue
		}
		if cx >= x && cx < x+width {
			b.cursor(&b.live)
		}
		if sx >= x && sx < x+width {
			b.cursor(&b.saved)
		}
		switch {
		case wide && width == 2:
			b.row = append(b.row, cells[x:x+2]...)
		case wide:
			cont := Cell{Fg: c.Fg, Bg: c.Bg, Link: c.Link, Attr: c.Attr | AttrWideCont}
			c.Attr |= AttrWide
			b.row = append(b.row, c, cont)
		default:
			c.Attr &^= AttrWide
			b.row = append(b.row, c)
		}
		x += width
	}
	if cx == len(cells) {
		b.cursor(&b.live)
	}
	if sx == len(cells) {
		b.cursor(&b.saved)
	}
	return start, false
}

func (t *Terminal) reflowMain(cols, rows int) {
	s, h := t.main, t.scrollback
	b := reflowBuffer{
		history:  Scrollback{max: h.max, cols: cols, dropped: h.dropped, lines: slices.Grow(t.reflowLines[:0], h.count)},
		input:    h,
		window:   make([]Line, rows),
		live:     savedCursor{y: -1},
		saved:    s.saved,
		autoWrap: t.autoWrap,
	}
	// The window and the in-progress row rotate through fixed-size slots.
	// Cap each slice at its boundary so appends cannot touch another row.
	buf := make([]Cell, (rows+1)*cols)
	b.row = buf[:0:cols]
	for i := range b.window {
		buf = buf[cols:]
		b.window[i].Cells = buf[:0:cols]
	}
	b.saved.y = -1
	// Ignore unused grid rows below the cursor, not empty lines between
	// paragraphs. This lets wrapped output use spare space before scrolling.
	last := h.count + s.rows - 1
	// A blank cell can still anchor an image below the cursor (Kitty C=1).
	keep := h.count + max(s.cy, s.saved.y)
	for _, p := range t.images {
		if !p.alt {
			keep = max(keep, int(p.abs-int64(h.dropped)))
		}
	}
	for last > keep {
		if cells, wrapped := t.reflowLine(last); len(cells) != 0 || wrapped {
			break
		}
		last--
	}
	var starts []int
	if t.viewOffset > 0 || len(t.dirMarks) > 0 || len(t.images) > 0 {
		starts = make([]int, 0, last+1)
	}
	for i := 0; i <= last; i++ {
		cells, wrapped := t.reflowLine(i)
		cx := insertionColumn(i-h.count, s.cy, s.cx, s.wrapNext)
		sx := insertionColumn(i-h.count, s.saved.y, s.saved.x, s.saved.wrapNext)
		start, full := b.pack(cells, s.cols, cx, sx)
		b.read = min(i+1, h.count)
		if full && start == b.y {
			break // the entire input row was clipped
		}
		if starts != nil {
			starts = append(starts, start)
		}
		if !full && (!wrapped || i == last) {
			full = b.finish(false)
		}
		if full {
			break
		}
	}

	top := max(0, b.y-rows)
	next := newScreen(cols, rows)
	t.mainGaps = make([]bool, rows)
	for y := top; y < b.y; y++ {
		line := b.window[y%rows]
		copy(next.cells[(y-top)*cols:], line.Cells)
		next.wrapped[y-top] = line.Wrapped
		t.mainGaps[y-top] = line.Wrapped && len(line.Cells) < cols
	}
	next.cx, next.cy, next.wrapNext = b.live.x, b.live.y-top, b.live.wrapNext
	next.saved = b.saved
	if b.saved.y < 0 {
		// The saved position was in the clipped tail.
		next.saved.x, next.saved.y = min(b.saved.x, cols-1), rows-1
		next.saved.wrapNext = false
	} else {
		next.saved.y = max(0, b.saved.y-top)
	}
	if t.viewOffset > 0 {
		t.viewOffset = max(0, min(b.history.count, top-starts[h.count-t.viewOffset]))
	}
	for i, mark := range t.dirMarks {
		if mark.line < h.dropped {
			continue
		}
		index := mark.line - h.dropped
		if index >= uint64(len(starts)) {
			t.dirMarks = t.dirMarks[:i]
			break
		}
		newIndex := starts[index] - top + b.history.count
		t.dirMarks[i].line = b.history.dropped + uint64(max(0, newIndex))
	}
	// Placements use absolute rows, not text offsets. Keep the column and
	// anchor to the start of the same input row, just like directory marks.
	t.removeImages(func(p *placement) bool {
		if p.alt {
			return false
		}
		index := int(p.abs - int64(h.dropped))
		if index >= len(starts) {
			return true
		}
		if index >= 0 {
			index = starts[index]
		}
		p.abs = int64(b.history.dropped) + int64(index-top+b.history.count)
		return p.abs+int64(p.Rows) <= int64(b.history.dropped)
	})
	clear(h.lines)
	t.reflowLines = h.lines[:0]
	*s, *h = *next, b.history
}
