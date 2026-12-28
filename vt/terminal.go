package vt

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Terminal is the terminal state machine: it owns the main and alternate
// screens, scrollback, parser, modes and callbacks.
type Terminal struct {
	main, alt   *Screen
	active      *Screen
	scrollback  *Scrollback
	reflowLines []scrollbackLine // spare ring metadata, never retains cell storage
	mainGaps    []bool           // last column skipped before a wide glyph, not a typed space

	cols, rows int
	pen        Cell
	lastRune   rune
	parser     *Parser

	title string

	// OSC 8 hyperlinks. Cells store an index into links; index 0 is unused
	// so that a zero Cell has no link.
	links     []string
	linkIndex map[string]uint16
	link      uint16 // link of newly written cells

	// Working directories reported with OSC 7, in line order. Each mark
	// applies from its line until the next mark.
	dirMarks []dirMark

	// Inline images (see image.go).
	images       []*placement
	imageBytes   int
	nextImageID  uint64
	cellW, cellH int
	kitty        kittyState
	imageQueue   imageQueue
	// OnImageReady opts into async decoding. From the worker, wake the
	// owner to call ApplyPendingImages; do not access Terminal here.
	OnImageReady func()

	// Callbacks. They may be nil.
	OnBell      func()
	OnReply     func([]byte)
	OnTitle     func(string)
	OnClipboard func(text string, primary bool)

	// Modes.
	autoWrap       bool
	originMode     bool
	insertMode     bool
	newlineMode    bool
	cursorKeysApp  bool
	keypadApp      bool
	reverseVideo   bool
	cursorVisible  bool
	bracketedPaste bool
	focusReporting bool
	mouseMode      int // 0, 1000, 1002, 1003
	mouseSGR       bool
	cursorStyle    int // 0 block, 1 underline, 2 bar
	cursorBlink    bool

	tabStops []bool

	dirtyRows  []bool
	dirtyAll   bool
	viewOffset int
}

// NewTerminal creates a terminal with a main screen, an alternate screen and
// a fixed-size scrollback ring.
func NewTerminal(cols, rows, scrollbackLines int) *Terminal {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	t := &Terminal{
		main:          newScreen(cols, rows),
		alt:           newScreen(cols, rows),
		scrollback:    NewScrollback(scrollbackLines, cols),
		mainGaps:      make([]bool, rows),
		cols:          cols,
		rows:          rows,
		autoWrap:      true,
		cursorVisible: true,
		pen:           Cell{Fg: ColorDefault, Bg: ColorDefault},
		dirtyRows:     make([]bool, rows),
		dirtyAll:      true,
		title:         "MethoTTY",
	}
	t.active = t.main
	t.tabStops = make([]bool, cols)
	for i := range t.tabStops {
		if i%8 == 0 {
			t.tabStops[i] = true
		}
	}
	t.parser = NewParser(t)
	return t
}

// Cols and Rows return the current grid dimensions.
func (t *Terminal) Cols() int { return t.cols }
func (t *Terminal) Rows() int { return t.rows }

// Write feeds bytes from the PTY into the parser.
func (t *Terminal) Write(data []byte) {
	if t.viewOffset != 0 {
		t.viewOffset = 0
		t.markAllDirty()
	}
	t.writeInput(data)
}

// Title returns the last title set with OSC 0/2.
func (t *Terminal) Title() string { return t.title }

// Cursor returns the cursor position, whether it is visible, and its style
// (0 block, 1 underline, 2 bar). The cursor is hidden while the view is
// scrolled into scrollback.
func (t *Terminal) Cursor() (x, y int, visible bool, style int) {
	if t.viewOffset != 0 {
		return t.active.cx, t.active.cy, false, t.cursorStyle
	}
	return t.active.cx, t.active.cy, t.cursorVisible, t.cursorStyle
}

// CursorBlink reports the requested cursor blink mode.
func (t *Terminal) CursorBlink() bool { return t.cursorBlink }

// BracketedPaste reports whether mode 2004 is enabled.
func (t *Terminal) BracketedPaste() bool { return t.bracketedPaste }

// FocusReporting reports whether mode 1004 is enabled.
func (t *Terminal) FocusReporting() bool { return t.focusReporting }

// MouseMode returns the active mouse reporting mode (0, 1000, 1002 or 1003).
func (t *Terminal) MouseMode() int { return t.mouseMode }

// MouseSGR reports whether SGR mouse encoding (1006) is enabled.
func (t *Terminal) MouseSGR() bool { return t.mouseSGR }

// CursorKeysApp reports DECCKM (application cursor keys).
func (t *Terminal) CursorKeysApp() bool { return t.cursorKeysApp }

// ReverseVideo reports DECSCNM.
func (t *Terminal) ReverseVideo() bool { return t.reverseVideo }

// ViewOffset returns how many lines the view is scrolled up.
func (t *Terminal) ViewOffset() int { return t.viewOffset }

// ScrollLines scrolls the viewport by delta lines (positive = older lines).
func (t *Terminal) ScrollLines(delta int) {
	t.viewOffset += delta
	if t.viewOffset < 0 {
		t.viewOffset = 0
	}
	if t.viewOffset > t.scrollback.Len() {
		t.viewOffset = t.scrollback.Len()
	}
	t.markAllDirty()
}

// ScrollbackLen returns the number of lines in scrollback.
func (t *Terminal) ScrollbackLen() int { return t.scrollback.Len() }

// DroppedLines returns how many scrollback lines were discarded so far.
// Between width changes, combined indices shift down by the increase.
// Reflow changes physical line boundaries, invalidating old indices.
func (t *Terminal) DroppedLines() uint64 { return t.scrollback.Dropped() }

// LineCount returns scrollback lines plus active screen rows.
func (t *Terminal) LineCount() int { return t.scrollback.Len() + t.rows }

// LineAt returns the cells and wrapped flag for a combined line index
// (0 is the oldest scrollback line, followed by the active screen rows).
func (t *Terminal) LineAt(line int) ([]Cell, bool) {
	if line < 0 {
		return nil, false
	}
	if line < t.scrollback.Len() {
		l := t.scrollback.At(line)
		return l.Cells, l.Wrapped
	}
	row := line - t.scrollback.Len()
	if row < 0 || row >= t.rows {
		return nil, false
	}
	s := t.active
	return s.cells[row*s.cols : (row+1)*s.cols], s.wrapped[row]
}

// VisibleLineIndex maps a screen row to a combined line index under the
// current scrollback view offset.
func (t *Terminal) VisibleLineIndex(y int) int {
	return t.scrollback.Len() + y - t.viewOffset
}

// VisibleLine returns the cells for screen row y, taking the view offset into
// account.
func (t *Terminal) VisibleLine(y int) []Cell {
	if y < 0 || y >= t.rows {
		return nil
	}
	line := t.VisibleLineIndex(y)
	cells, _ := t.LineAt(line)
	return cells
}

// DirtyRows returns the row dirty flags. The slice is owned by the terminal
// and valid until ClearDirty or the next resize.
func (t *Terminal) DirtyRows() []bool { return t.dirtyRows }

// ClearDirty resets all row dirty flags.
func (t *Terminal) ClearDirty() {
	for i := range t.dirtyRows {
		t.dirtyRows[i] = false
	}
	t.dirtyAll = false
}

// FullRedraw marks every row dirty.
func (t *Terminal) FullRedraw() { t.markAllDirty() }

func (t *Terminal) markDirty(y int) {
	if y >= 0 && y < len(t.dirtyRows) {
		t.dirtyRows[y] = true
	}
}

func (t *Terminal) markAllDirty() {
	for i := range t.dirtyRows {
		t.dirtyRows[i] = true
	}
	t.dirtyAll = true
}

func (t *Terminal) markOldNew(oldY int) {
	t.markDirty(oldY)
	t.markDirty(t.active.cy)
}

// Resize reflows the main screen and its history on width changes. The
// alternate screen is a fixed grid: clip or pad it, never feed it to history.
func (t *Terminal) Resize(cols, rows int) {
	cols, rows = max(1, cols), max(1, rows)
	if cols == t.cols && rows == t.rows {
		return
	}
	t.clearImages(false, true)
	if cols != t.cols {
		t.reflowMain(cols, rows)
	} else {
		t.resizeMainRows(rows)
	}
	t.alt.resize(cols, rows)

	t.cols = cols
	t.rows = rows
	newStops := make([]bool, cols)
	for i := 0; i < cols; i++ {
		if i%8 == 0 || (i < len(t.tabStops) && t.tabStops[i]) {
			newStops[i] = true
		}
	}
	t.tabStops = newStops
	t.dirtyRows = make([]bool, rows)
	t.markAllDirty()
}

// Height-only changes need not visit history. Push just enough rows to
// keep the cursor on screen and preserve a pending right-margin wrap.
func (t *Terminal) resizeMainRows(rows int) {
	s := t.main
	shift := max(0, s.cy-rows+1)
	t.pushMainRows(shift)
	if shift > 0 && t.scrollback.Max() == 0 {
		active := t.active
		t.active = s
		t.shiftImages(0, s.rows-1, shift)
		t.active = active
	}
	if t.viewOffset > 0 {
		t.viewOffset = min(t.viewOffset+shift, t.scrollback.Len())
	}
	next := newScreen(s.cols, rows)
	copy(next.cells, s.cells[shift*s.cols:])
	copy(next.wrapped, s.wrapped[shift:])
	next.wrapped[rows-1] = false // no continuation if the bottom was clipped
	gaps := make([]bool, rows)
	copy(gaps, t.mainGaps[shift:])
	t.mainGaps = gaps
	next.cx, next.cy, next.wrapNext = s.cx, s.cy-shift, s.wrapNext
	next.saved = s.saved
	next.saved.y = max(0, min(rows-1, s.saved.y-shift))
	*s = *next
}

func (t *Terminal) pushMainRows(n int) {
	s := t.main
	for y := 0; y < n; y++ {
		t.scrollback.push(s.cells[y*s.cols:(y+1)*s.cols], s.wrapped[y], t.mainGaps[y])
	}
}

func (t *Terminal) copyRows(s *Screen, dst, src, n int) {
	copy(s.cells[dst*s.cols:(dst+n)*s.cols], s.cells[src*s.cols:(src+n)*s.cols])
	copy(s.wrapped[dst:dst+n], s.wrapped[src:src+n])
	if s == t.main {
		copy(t.mainGaps[dst:dst+n], t.mainGaps[src:src+n])
	}
}

// printRune implements printable output with wide characters and combining
// marks.
func (t *Terminal) Print(r rune) {
	if r == 0 {
		return
	}
	w := RuneWidth(r)
	if w == 0 {
		t.combine(r)
		return
	}
	s := t.active
	if s.wrapNext {
		if s == t.main {
			t.mainGaps[s.cy] = false
		}
		s.wrapped[s.cy] = true
		s.cx = 0
		t.lineFeed()
		s.wrapNext = false
	}
	if w == 2 && s.cols < 2 {
		r = '?'
		w = 1
	}
	if w == 2 && s.cx == s.cols-1 {
		if t.autoWrap {
			if s == t.main {
				edge := *s.cell(s.cx, s.cy)
				t.mainGaps[s.cy] = edge == BlankCell(edge.Bg)
			}
			s.wrapped[s.cy] = true
			s.cx = 0
			t.lineFeed()
		} else if s.cols >= 2 {
			s.cx = s.cols - 2
		}
	}
	if t.insertMode {
		t.insertChars(w)
	}
	if s.cx+w > s.cols {
		if t.autoWrap {
			s.wrapped[s.cy] = true
			s.cx = 0
			t.lineFeed()
		} else if s.cols >= w {
			s.cx = s.cols - w
		}
	}
	x, y := s.cx, s.cy
	t.clearCellForWrite(s, x, y, t.pen.Bg)
	if w == 2 {
		t.clearCellForWrite(s, x+1, y, t.pen.Bg)
	}
	attr := t.pen.Attr
	if w == 2 {
		attr |= AttrWide
	}
	*s.cell(x, y) = Cell{Rune: r, Fg: t.pen.Fg, Bg: t.pen.Bg, Attr: attr, Link: t.link}
	if w == 2 {
		*s.cell(x+1, y) = Cell{Rune: 0, Fg: t.pen.Fg, Bg: t.pen.Bg, Attr: t.pen.Attr | AttrWideCont, Link: t.link}
	}
	t.lastRune = r
	t.markDirty(y)
	if x+w >= s.cols {
		if s == t.main {
			t.mainGaps[y] = false
		}
		s.cx = s.cols - 1
		s.wrapNext = t.autoWrap
	} else {
		s.cx = x + w
		s.wrapNext = false
	}
}

func (t *Terminal) combine(r rune) {
	s := t.active
	x, y := s.cx-1, s.cy
	if s.wrapNext {
		x, y = s.cols-1, s.cy
	}
	if x < 0 {
		return
	}
	c := s.cell(x, y)
	if c.IsWideCont() && x > 0 {
		c = s.cell(x-1, y)
	}
	for i := range c.Comb {
		if c.Comb[i] == 0 {
			c.Comb[i] = r
			t.markDirty(y)
			break
		}
	}
}

// clearCellForWrite blanks a cell and repairs any wide-character partner.
func (t *Terminal) clearCellForWrite(s *Screen, x, y int, bg uint32) {
	if x < 0 || x >= s.cols {
		return
	}
	c := s.cell(x, y)
	if c.IsWideCont() && x > 0 {
		*s.cell(x-1, y) = BlankCell(bg)
	}
	if c.IsWide() && x+1 < s.cols {
		*s.cell(x+1, y) = BlankCell(bg)
	}
	*s.cell(x, y) = BlankCell(bg)
}

// Execute handles C0 control bytes.
func (t *Terminal) Execute(b byte) {
	s := t.active
	switch b {
	case 0x07:
		if t.OnBell != nil {
			t.OnBell()
		}
	case 0x08:
		oldY := s.cy
		if s.wrapNext {
			s.wrapNext = false
		} else if s.cx > 0 {
			s.cx--
		}
		t.markOldNew(oldY)
	case 0x09:
		oldY := s.cy
		s.wrapNext = false
		s.cx = t.nextTabStop(s.cx)
		t.markOldNew(oldY)
	case 0x0A, 0x0B, 0x0C:
		t.lineFeed()
	case 0x0D:
		oldY := s.cy
		s.cx = 0
		s.wrapNext = false
		t.markOldNew(oldY)
	case 0x0E, 0x0F:
		// SO/SI charset shifts are accepted but only the default charset is
		// rendered in the MVP.
	}
}

func (t *Terminal) lineFeed() {
	s := t.active
	oldY := s.cy
	if s.cy == s.scrollBot {
		t.scrollUp(1)
	} else if s.cy < t.rows-1 {
		s.cy++
	}
	s.wrapNext = false
	t.markOldNew(oldY)
}

func (t *Terminal) reverseIndex() {
	s := t.active
	oldY := s.cy
	if s.cy == s.scrollTop {
		t.scrollDown(1)
	} else if s.cy > 0 {
		s.cy--
	}
	s.wrapNext = false
	t.markOldNew(oldY)
}

func (t *Terminal) scrollUp(n int) {
	s := t.active
	top, bot := s.scrollTop, s.scrollBot
	if top < 0 {
		top = 0
	}
	if bot >= s.rows {
		bot = s.rows - 1
	}
	if top > bot || n <= 0 {
		return
	}
	if n > bot-top+1 {
		n = bot - top + 1
	}
	if s == t.main && top == 0 && bot == t.rows-1 {
		t.pushMainRows(n)
	}
	if !t.scrollFeedsScrollback(top, bot) {
		t.shiftImages(top, bot, n)
	}
	t.copyRows(s, top, top+n, bot-top+1-n)
	for y := bot - n + 1; y <= bot; y++ {
		s.clearRow(y, t.pen.Bg)
		t.markDirty(y)
	}
	for y := top; y <= bot-n; y++ {
		t.markDirty(y)
	}
}

func (t *Terminal) scrollDown(n int) {
	s := t.active
	top, bot := s.scrollTop, s.scrollBot
	if top < 0 {
		top = 0
	}
	if bot >= s.rows {
		bot = s.rows - 1
	}
	if top >= bot || n <= 0 {
		return
	}
	if n > bot-top+1 {
		n = bot - top + 1
	}
	t.copyRows(s, top+n, top, bot-top+1-n)
	t.shiftImages(top, bot, -n)
	for y := top; y < top+n; y++ {
		s.clearRow(y, t.pen.Bg)
	}
	for y := top; y <= bot; y++ {
		t.markDirty(y)
	}
}

func (t *Terminal) insertChars(n int) {
	s := t.active
	if n < 1 {
		n = 1
	}
	if n > s.cols-s.cx {
		n = s.cols - s.cx
	}
	if n <= 0 {
		return
	}
	row := s.cells[s.cy*s.cols : (s.cy+1)*s.cols]
	copy(row[s.cx+n:], row[s.cx:s.cols-n])
	for i := 0; i < n; i++ {
		row[s.cx+i] = BlankCell(t.pen.Bg)
	}
	s.wrapped[s.cy] = false
	sanitizeWideRow(row)
	t.markDirty(s.cy)
}

func (t *Terminal) deleteChars(n int) {
	s := t.active
	if n < 1 {
		n = 1
	}
	if n > s.cols-s.cx {
		n = s.cols - s.cx
	}
	if n <= 0 {
		return
	}
	row := s.cells[s.cy*s.cols : (s.cy+1)*s.cols]
	copy(row[s.cx:], row[s.cx+n:])
	for i := s.cols - n; i < s.cols; i++ {
		row[i] = BlankCell(t.pen.Bg)
	}
	s.wrapped[s.cy] = false
	sanitizeWideRow(row)
	t.markDirty(s.cy)
}

func sanitizeWideRow(row []Cell) {
	for i := 0; i < len(row); i++ {
		c := &row[i]
		if c.IsWide() {
			if i+1 >= len(row) || !row[i+1].IsWideCont() {
				*c = BlankCell(ColorDefault)
			}
		} else if c.IsWideCont() {
			if i == 0 || !row[i-1].IsWide() {
				*c = BlankCell(ColorDefault)
			}
		}
	}
}

func (t *Terminal) insertLines(n int) {
	s := t.active
	if n < 1 {
		n = 1
	}
	if s.cy < s.scrollTop || s.cy > s.scrollBot {
		return
	}
	bot := s.scrollBot
	if n > bot-s.cy+1 {
		n = bot - s.cy + 1
	}
	t.copyRows(s, s.cy+n, s.cy, bot-s.cy+1-n)
	t.shiftImages(s.cy, bot, -n)
	for y := s.cy; y < s.cy+n; y++ {
		s.clearRow(y, t.pen.Bg)
	}
	for y := s.cy; y <= bot; y++ {
		t.markDirty(y)
	}
}

func (t *Terminal) deleteLines(n int) {
	s := t.active
	if n < 1 {
		n = 1
	}
	if s.cy < s.scrollTop || s.cy > s.scrollBot {
		return
	}
	bot := s.scrollBot
	if n > bot-s.cy+1 {
		n = bot - s.cy + 1
	}
	t.copyRows(s, s.cy, s.cy+n, bot-s.cy+1-n)
	t.shiftImages(s.cy, bot, n)
	for y := bot - n + 1; y <= bot; y++ {
		s.clearRow(y, t.pen.Bg)
	}
	for y := s.cy; y <= bot; y++ {
		t.markDirty(y)
	}
}

// eraseRange blanks columns x0..x1 on row y and repairs wide partners.
func (t *Terminal) eraseRange(s *Screen, y, x0, x1 int, bg uint32) {
	if y < 0 || y >= s.rows {
		return
	}
	if x0 < 0 {
		x0 = 0
	}
	if x1 >= s.cols {
		x1 = s.cols - 1
	}
	if x0 > x1 {
		return
	}
	if s == t.active {
		t.eraseImages(y, x0, x1)
	}
	row := s.cells[y*s.cols : (y+1)*s.cols]
	for x := x0; x <= x1; x++ {
		row[x] = BlankCell(bg)
	}
	if x0 > 0 && row[x0-1].IsWide() {
		row[x0-1] = BlankCell(bg)
	}
	if x1+1 < s.cols && row[x1+1].IsWideCont() {
		row[x1+1] = BlankCell(bg)
	}
	s.wrapped[y] = false
	t.markDirty(y)
}

func (t *Terminal) eraseDisplay(mode int) {
	s := t.active
	bg := t.pen.Bg
	switch mode {
	case 0:
		t.eraseRange(s, s.cy, s.cx, s.cols-1, bg)
		for y := s.cy + 1; y < s.rows; y++ {
			t.eraseRange(s, y, 0, s.cols-1, bg)
		}
	case 1:
		for y := 0; y < s.cy; y++ {
			t.eraseRange(s, y, 0, s.cols-1, bg)
		}
		t.eraseRange(s, s.cy, 0, s.cx, bg)
	case 2:
		for y := 0; y < s.rows; y++ {
			t.eraseRange(s, y, 0, s.cols-1, bg)
		}
	case 3:
		for y := 0; y < s.rows; y++ {
			t.eraseRange(s, y, 0, s.cols-1, bg)
		}
		if s == t.main {
			t.clearImages(false, false)
		}
		t.scrollback.Clear()
	}
	t.markAllDirty()
}

func (t *Terminal) eraseLine(mode int) {
	s := t.active
	switch mode {
	case 0:
		t.eraseRange(s, s.cy, s.cx, s.cols-1, t.pen.Bg)
	case 1:
		t.eraseRange(s, s.cy, 0, s.cx, t.pen.Bg)
	case 2:
		t.eraseRange(s, s.cy, 0, s.cols-1, t.pen.Bg)
	}
}

func (t *Terminal) moveTo(x, y int, origin bool) {
	s := t.active
	oldY := s.cy
	if origin {
		y += s.scrollTop
		if y < s.scrollTop {
			y = s.scrollTop
		}
		if y > s.scrollBot {
			y = s.scrollBot
		}
	} else {
		if y < 0 {
			y = 0
		}
		if y >= s.rows {
			y = s.rows - 1
		}
	}
	if x < 0 {
		x = 0
	}
	if x >= s.cols {
		x = s.cols - 1
	}
	s.cx, s.cy = x, y
	s.wrapNext = false
	t.markOldNew(oldY)
}

func (t *Terminal) cursorHome() {
	if t.originMode {
		t.moveTo(0, 0, true)
	} else {
		t.moveTo(0, 0, false)
	}
}

func (t *Terminal) cursorUp(n int) {
	s := t.active
	if n < 1 {
		n = 1
	}
	oldY := s.cy
	if s.cy >= s.scrollTop && s.cy <= s.scrollBot {
		s.cy -= n
		if s.cy < s.scrollTop {
			s.cy = s.scrollTop
		}
	} else {
		s.cy -= n
		if s.cy < 0 {
			s.cy = 0
		}
	}
	s.wrapNext = false
	t.markOldNew(oldY)
}

func (t *Terminal) cursorDown(n int) {
	s := t.active
	if n < 1 {
		n = 1
	}
	oldY := s.cy
	if s.cy >= s.scrollTop && s.cy <= s.scrollBot {
		s.cy += n
		if s.cy > s.scrollBot {
			s.cy = s.scrollBot
		}
	} else {
		s.cy += n
		if s.cy >= s.rows {
			s.cy = s.rows - 1
		}
	}
	s.wrapNext = false
	t.markOldNew(oldY)
}

func (t *Terminal) cursorLeft(n int) {
	s := t.active
	if n < 1 {
		n = 1
	}
	oldY := s.cy
	s.cx -= n
	if s.cx < 0 {
		s.cx = 0
	}
	s.wrapNext = false
	t.markOldNew(oldY)
}

func (t *Terminal) cursorRight(n int) {
	s := t.active
	if n < 1 {
		n = 1
	}
	oldY := s.cy
	s.cx += n
	if s.cx >= s.cols {
		s.cx = s.cols - 1
	}
	s.wrapNext = false
	t.markOldNew(oldY)
}

func (t *Terminal) nextTabStop(x int) int {
	for i := x + 1; i < t.cols; i++ {
		if t.tabStops[i] {
			return i
		}
	}
	return t.cols - 1
}

func (t *Terminal) prevTabStop(x int) int {
	for i := x - 1; i >= 0; i-- {
		if t.tabStops[i] {
			return i
		}
	}
	return 0
}

func (t *Terminal) saveCursor() {
	s := t.active
	s.saved = savedCursor{x: s.cx, y: s.cy, pen: t.pen, wrapNext: s.wrapNext, originMode: t.originMode}
}

func (t *Terminal) restoreCursor() {
	s := t.active
	oldY := s.cy
	s.cx, s.cy = s.saved.x, s.saved.y
	t.pen = s.saved.pen
	s.wrapNext = s.saved.wrapNext
	t.originMode = s.saved.originMode
	if s.cx < 0 {
		s.cx = 0
	}
	if s.cx >= s.cols {
		s.cx = s.cols - 1
	}
	if s.cy < 0 {
		s.cy = 0
	}
	if s.cy >= s.rows {
		s.cy = s.rows - 1
	}
	t.markOldNew(oldY)
}

func (t *Terminal) setAltScreen(on bool) {
	if on == (t.active == t.alt) {
		return
	}
	t.kitty.pending = nil // a chunked transfer cannot cross screens
	t.clearImages(false, true)
	if on {
		t.active = t.alt
		for y := 0; y < t.alt.rows; y++ {
			t.alt.clearRow(y, ColorDefault)
		}
		t.alt.cx, t.alt.cy = 0, 0
		t.alt.wrapNext = false
		t.alt.scrollTop, t.alt.scrollBot = 0, t.alt.rows-1
	} else {
		t.active = t.main
	}
	t.markAllDirty()
}

func (t *Terminal) resetModes() {
	t.autoWrap = true
	t.originMode = false
	t.insertMode = false
	t.newlineMode = false
	t.cursorKeysApp = false
	t.keypadApp = false
	t.reverseVideo = false
	t.cursorVisible = true
	t.bracketedPaste = false
	t.focusReporting = false
	t.mouseMode = 0
	t.mouseSGR = false
	t.cursorStyle = 0
	t.cursorBlink = false
	t.pen = Cell{Fg: ColorDefault, Bg: ColorDefault}
	t.link = 0
	t.main.scrollTop, t.main.scrollBot = 0, t.rows-1
	t.alt.scrollTop, t.alt.scrollBot = 0, t.rows-1
	t.tabStops = make([]bool, t.cols)
	for i := range t.tabStops {
		if i%8 == 0 {
			t.tabStops[i] = true
		}
	}
}

// softReset implements DECSTR.
func (t *Terminal) softReset() {
	t.resetModes()
	t.active.saved = savedCursor{pen: Cell{Fg: ColorDefault, Bg: ColorDefault}}
	t.main.scrollTop, t.main.scrollBot = 0, t.rows-1
	t.alt.scrollTop, t.alt.scrollBot = 0, t.rows-1
	t.markAllDirty()
}

// hardReset implements RIS (ESC c).
func (t *Terminal) hardReset() {
	t.resetModes()
	t.main = newScreen(t.cols, t.rows)
	clear(t.mainGaps)
	t.alt = newScreen(t.cols, t.rows)
	t.active = t.main
	t.clearImages(true, false)
	t.scrollback.Clear()
	t.viewOffset = 0
	t.lastRune = 0
	t.markAllDirty()
}

func (t *Terminal) setPrivateMode(mode int, on bool) {
	switch mode {
	case 1:
		t.cursorKeysApp = on
	case 5:
		t.reverseVideo = on
	case 6:
		t.originMode = on
		t.cursorHome()
	case 7:
		t.autoWrap = on
	case 12:
		t.cursorBlink = on
	case 25:
		t.cursorVisible = on
		t.markDirty(t.active.cy)
	case 47, 1047:
		t.setAltScreen(on)
		if !on && mode == 1047 {
			// 1047 clears the alternate screen when leaving it.
			for y := 0; y < t.alt.rows; y++ {
				t.alt.clearRow(y, ColorDefault)
			}
			t.markAllDirty()
		}
	case 1048:
		if on {
			t.saveCursor()
		} else {
			t.restoreCursor()
		}
	case 1049:
		if on {
			t.saveCursor()
			t.setAltScreen(true)
		} else {
			t.setAltScreen(false)
			t.restoreCursor()
		}
	case 1000, 1002, 1003:
		if on {
			t.mouseMode = mode
		} else if t.mouseMode == mode {
			t.mouseMode = 0
		}
	case 1004:
		t.focusReporting = on
	case 1006:
		t.mouseSGR = on
	case 2004:
		t.bracketedPaste = on
	case 9:
		if on {
			t.mouseMode = 1000
		} else if t.mouseMode == 1000 {
			t.mouseMode = 0
		}
	}
}

func (t *Terminal) setAnsiMode(mode int, on bool) {
	switch mode {
	case 4:
		t.insertMode = on
	case 20:
		t.newlineMode = on
	}
}

// CSI is the Action implementation for CSI sequences.
func (t *Terminal) CSI(p *Params, prefix byte, inter []byte, final byte) {
	if prefix == '?' {
		switch final {
		case 'h', 'l':
			on := final == 'h'
			for i := 0; i < p.Count(); i++ {
				t.setPrivateMode(p.First(i, 0), on)
			}
			return
		case 'n':
			if p.First(0, 0) == 6 {
				t.reply(fmt.Sprintf("\x1b[?%d;%dR", t.active.cy+1, t.active.cx+1))
			}
			return
		case 'S':
			t.graphicsAttributes(p)
			return
		case 'J', 'K':
			// Private erase variants are not standard; fall through to common.
		default:
			return
		}
	}
	if prefix == '>' {
		switch final {
		case 'c':
			t.reply("\x1b[>0;10;1c")
		case 'q':
			// XTVERSION query.
			t.reply("\x1bP>|MethoTTY(0.1)\x1b\\")
		}
		return
	}
	if len(inter) > 0 {
		// DECSTR is CSI ! p.
		if len(inter) == 1 && inter[0] == '!' && final == 'p' {
			t.softReset()
		}
		return
	}
	switch final {
	case 'A':
		t.cursorUp(p.First(0, 1))
	case 'B':
		t.cursorDown(p.First(0, 1))
	case 'C':
		t.cursorRight(p.First(0, 1))
	case 'D':
		t.cursorLeft(p.First(0, 1))
	case 'E':
		t.cursorDown(p.First(0, 1))
		t.active.cx = 0
	case 'F':
		t.cursorUp(p.First(0, 1))
		t.active.cx = 0
	case 'G', '`':
		oldY := t.active.cy
		t.active.cx = p.First(0, 1) - 1
		if t.active.cx < 0 {
			t.active.cx = 0
		}
		if t.active.cx >= t.cols {
			t.active.cx = t.cols - 1
		}
		t.active.wrapNext = false
		t.markOldNew(oldY)
	case 'H', 'f':
		row := p.First(0, 1) - 1
		col := p.First(1, 1) - 1
		t.moveTo(col, row, t.originMode)
	case 'I':
		n := p.First(0, 1)
		oldY := t.active.cy
		for i := 0; i < n; i++ {
			t.active.cx = t.nextTabStop(t.active.cx)
		}
		t.active.wrapNext = false
		t.markOldNew(oldY)
	case 'J':
		t.eraseDisplay(p.First(0, 0))
	case 'K':
		t.eraseLine(p.First(0, 0))
	case 'L':
		t.insertLines(p.First(0, 1))
	case 'M':
		t.deleteLines(p.First(0, 1))
	case 'P':
		t.deleteChars(p.First(0, 1))
	case 'S':
		t.scrollUp(p.First(0, 1))
	case 'T':
		if p.Count() <= 1 {
			t.scrollDown(p.First(0, 1))
		}
	case 'X':
		n := p.First(0, 1)
		t.eraseRange(t.active, t.active.cy, t.active.cx, t.active.cx+n-1, t.pen.Bg)
	case 'Z':
		n := p.First(0, 1)
		oldY := t.active.cy
		for i := 0; i < n; i++ {
			t.active.cx = t.prevTabStop(t.active.cx)
		}
		t.active.wrapNext = false
		t.markOldNew(oldY)
	case '@':
		t.insertChars(p.First(0, 1))
	case 'a':
		t.cursorRight(p.First(0, 1))
	case 'b':
		n := p.First(0, 1)
		if t.lastRune != 0 {
			for i := 0; i < n; i++ {
				t.Print(t.lastRune)
			}
		}
	case 'c':
		t.reply(deviceAttributes)
	case 'd':
		row := p.First(0, 1) - 1
		t.moveTo(t.active.cx, row, t.originMode)
	case 'e':
		t.cursorDown(p.First(0, 1))
	case 'g':
		switch p.First(0, 0) {
		case 0:
			if t.active.cx >= 0 && t.active.cx < len(t.tabStops) {
				t.tabStops[t.active.cx] = false
			}
		case 3:
			for i := range t.tabStops {
				t.tabStops[i] = false
			}
		}
	case 'h':
		for i := 0; i < p.Count(); i++ {
			t.setAnsiMode(p.First(i, 0), true)
		}
	case 'l':
		for i := 0; i < p.Count(); i++ {
			t.setAnsiMode(p.First(i, 0), false)
		}
	case 'm':
		t.handleSGR(p)
	case 'n':
		switch p.First(0, 0) {
		case 5:
			t.reply("\x1b[0n")
		case 6:
			t.reply(fmt.Sprintf("\x1b[%d;%dR", t.active.cy+1, t.active.cx+1))
		}
	case 'q':
		t.cursorStyle = p.First(0, 1)
		if t.cursorStyle == 0 {
			t.cursorStyle = 1
		}
		t.cursorBlink = t.cursorStyle%2 == 1
		t.markDirty(t.active.cy)
	case 'r':
		top := p.First(0, 1) - 1
		bot := p.First(1, t.rows) - 1
		if top < 0 {
			top = 0
		}
		if bot >= t.rows {
			bot = t.rows - 1
		}
		if top < bot {
			t.active.scrollTop = top
			t.active.scrollBot = bot
			t.cursorHome()
		}
	case 's':
		t.saveCursor()
	case 'u':
		t.restoreCursor()
	case 't':
		cw, ch := t.cellSize()
		switch p.First(0, 0) {
		case 14: // text area in pixels
			t.reply(fmt.Sprintf("\x1b[4;%d;%dt", t.rows*ch, t.cols*cw))
		case 16: // cell size in pixels
			t.reply(fmt.Sprintf("\x1b[6;%d;%dt", ch, cw))
		case 18:
			t.reply(fmt.Sprintf("\x1b[8;%d;%dt", t.rows, t.cols))
		}
	}
}

// ESC is the Action implementation for ESC sequences.
func (t *Terminal) ESC(inter []byte, final byte) {
	if len(inter) == 0 {
		switch final {
		case '7':
			t.saveCursor()
		case '8':
			t.restoreCursor()
		case 'D':
			t.lineFeed()
		case 'E':
			t.active.cx = 0
			t.lineFeed()
		case 'M':
			t.reverseIndex()
		case 'H':
			if t.active.cx >= 0 && t.active.cx < len(t.tabStops) {
				t.tabStops[t.active.cx] = true
			}
		case 'c':
			t.hardReset()
		case '=':
			t.keypadApp = true
		case '>':
			t.keypadApp = false
		case 'Z':
			t.reply(deviceAttributes)
		}
		return
	}
	if len(inter) == 1 && inter[0] == '#' {
		switch final {
		case '8': // DECALN: fill screen with E
			s := t.active
			for y := 0; y < s.rows; y++ {
				for x := 0; x < s.cols; x++ {
					*s.cell(x, y) = Cell{Rune: 'E', Fg: t.pen.Fg, Bg: t.pen.Bg}
				}
				s.wrapped[y] = false
			}
			t.moveTo(0, 0, false)
			t.markAllDirty()
		case '3':
			// DECDMAC / double-height line: ignored.
		}
	}
	// Character set designations ESC ( B / ESC ( 0 etc. are accepted but the
	// MVP always renders the default charset.
}

func (t *Terminal) reply(s string) {
	if t.OnReply != nil {
		t.OnReply([]byte(s))
	}
}

type dirMark struct {
	line      uint64 // absolute line: DroppedLines() + combined line index
	host, dir string
}

const maxDirMarks = 4096

// markDir records an OSC 7 report ("file://host/path") for the cursor line.
func (t *Terminal) markDir(report string) {
	u, err := url.Parse(report)
	if err != nil || !strings.EqualFold(u.Scheme, "file") || !strings.HasPrefix(u.Path, "/") {
		return
	}
	line := t.DroppedLines() + uint64(t.scrollback.Len()+t.active.cy)
	mark := dirMark{line: line, host: u.Host, dir: u.Path}
	if n := len(t.dirMarks); n > 0 && t.dirMarks[n-1].line >= line {
		// Same line again, or the screen was cleared: newer report wins.
		for n > 0 && t.dirMarks[n-1].line >= line {
			n--
		}
		t.dirMarks = t.dirMarks[:n]
	}
	t.dirMarks = append(t.dirMarks, mark)
	// Forget marks whose lines left the scrollback, keeping the one that
	// still applies to the oldest line.
	dropped := t.DroppedLines()
	i := 0
	for i+1 < len(t.dirMarks) && t.dirMarks[i+1].line <= dropped {
		i++
	}
	if len(t.dirMarks)-i > maxDirMarks {
		i = len(t.dirMarks) - maxDirMarks
	}
	t.dirMarks = t.dirMarks[i:]
}

// DirAt returns the working directory that the shell reported (OSC 7) for
// a combined line index, and the host it belongs to.
func (t *Terminal) DirAt(line int) (host, dir string, ok bool) {
	target := t.DroppedLines() + uint64(max(0, line))
	i := sort.Search(len(t.dirMarks), func(i int) bool { return t.dirMarks[i].line > target }) - 1
	if i < 0 {
		return "", "", false
	}
	return t.dirMarks[i].host, t.dirMarks[i].dir, true
}

// maxLinks bounds the hyperlink table. Further links are shown as plain text.
const maxLinks = 1<<16 - 1

func (t *Terminal) internLink(uri string) uint16 {
	if uri == "" || len(uri) > 4096 {
		return 0
	}
	if id, ok := t.linkIndex[uri]; ok {
		return id
	}
	if t.linkIndex == nil {
		t.linkIndex = make(map[string]uint16)
		t.links = []string{""}
	}
	if len(t.links) > maxLinks {
		return 0
	}
	id := uint16(len(t.links))
	t.links = append(t.links, uri)
	t.linkIndex[uri] = id
	return id
}

// LinkURL returns the URI of an OSC 8 link id from Cell.Link.
func (t *Terminal) LinkURL(id uint16) string {
	if int(id) >= len(t.links) {
		return ""
	}
	return t.links[id]
}

// OSC is the Action implementation for OSC strings.
func (t *Terminal) OSC(data []byte) {
	codeEnd := 0
	for codeEnd < len(data) && data[codeEnd] >= '0' && data[codeEnd] <= '9' {
		codeEnd++
	}
	code, err := strconv.Atoi(string(data[:codeEnd]))
	if err != nil {
		return
	}
	rest := data[codeEnd:]
	if len(rest) > 0 && rest[0] == ';' {
		rest = rest[1:]
	}
	switch code {
	case 7:
		t.markDir(string(rest))
	case 8:
		// OSC 8 ; params ; URI. An empty URI ends the link.
		_, uri, ok := strings.Cut(string(rest), ";")
		if !ok {
			return
		}
		t.link = t.internLink(uri)
	case 0, 2:
		t.title = string(rest)
		if t.OnTitle != nil {
			t.OnTitle(t.title)
		}
	case 1337:
		t.inlineImage(string(rest))
	case 52:
		// OSC 52 ; c|p ; base64
		parts := strings.SplitN(string(rest), ";", 2)
		if len(parts) != 2 {
			return
		}
		primary := strings.Contains(parts[0], "p")
		if parts[1] == "?" {
			return
		}
		decoded, err := base64.StdEncoding.DecodeString(parts[1])
		if err != nil {
			return
		}
		if !utf8.Valid(decoded) {
			return
		}
		if t.OnClipboard != nil {
			t.OnClipboard(string(decoded), primary)
		}
	}
}
