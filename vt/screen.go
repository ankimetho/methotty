package vt

// savedCursor is the state stored by DECSC / CSI s.
type savedCursor struct {
	x, y       int
	pen        Cell
	wrapNext   bool
	originMode bool
}

// Screen is one terminal buffer (main or alternate). Cells are stored in a
// single flat slice in row-major order to keep allocation and GC pressure low.
type Screen struct {
	cols, rows int
	cells      []Cell
	wrapped    []bool

	cx, cy    int
	scrollTop int
	scrollBot int
	wrapNext  bool
	saved     savedCursor
}

func newScreen(cols, rows int) *Screen {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	s := &Screen{cols: cols, rows: rows}
	s.cells = make([]Cell, cols*rows)
	for i := range s.cells {
		s.cells[i] = BlankCell(ColorDefault)
	}
	s.wrapped = make([]bool, rows)
	s.scrollTop = 0
	s.scrollBot = rows - 1
	return s
}

func (s *Screen) idx(x, y int) int { return y*s.cols + x }

func (s *Screen) cell(x, y int) *Cell {
	return &s.cells[y*s.cols+x]
}

func (s *Screen) clearRow(y int, bg uint32) {
	if y < 0 || y >= s.rows {
		return
	}
	row := s.cells[y*s.cols : (y+1)*s.cols]
	for i := range row {
		row[i] = BlankCell(bg)
	}
	s.wrapped[y] = false
}

func (s *Screen) resize(cols, rows int) {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	if cols == s.cols && rows == s.rows {
		return
	}
	oldCells, oldCols, oldRows := s.cells, s.cols, s.rows
	oldWrapped := s.wrapped
	newCells := make([]Cell, cols*rows)
	for i := range newCells {
		newCells[i] = BlankCell(ColorDefault)
	}
	newWrapped := make([]bool, rows)
	copyRows := oldRows
	if rows < copyRows {
		copyRows = rows
	}
	copyCols := oldCols
	if cols < copyCols {
		copyCols = cols
	}
	for y := 0; y < copyRows; y++ {
		copy(newCells[y*cols:y*cols+copyCols], oldCells[y*oldCols:y*oldCols+copyCols])
		newWrapped[y] = oldWrapped[y]
		// Clear an orphaned wide half at the cut boundary.
		if cols < oldCols && copyCols > 0 {
			if newCells[y*cols+copyCols-1].IsWide() {
				newCells[y*cols+copyCols-1] = BlankCell(ColorDefault)
			}
		}
	}
	s.cells = newCells
	s.wrapped = newWrapped
	s.cols = cols
	s.rows = rows
	s.scrollTop = 0
	s.scrollBot = rows - 1
	if s.cx >= cols {
		s.cx = cols - 1
	}
	if s.cy >= rows {
		s.cy = rows - 1
	}
	s.wrapNext = false
}
