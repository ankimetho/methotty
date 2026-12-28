// Package render draws a vt.Terminal into an RGBA image.
package render

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"

	"methotty/config"
	"methotty/platform/fonts"
	"methotty/vt"
)

// Position identifies a cell in the terminal's combined scrollback/screen.
type Position struct {
	Line int
	Col  int
}

// Selection is an ordered, half-open cell range. Start and End may be in any
// order; the renderer normalizes them. A rectangular selection covers the
// columns [Start.Col, End.Col) on every line from Start.Line to End.Line.
type Selection struct {
	Start Position
	End   Position
	Valid bool
	Rect  bool
}

func (s Selection) contains(line, col int) bool {
	if !s.Valid {
		return false
	}
	a, b := s.Start, s.End
	if s.Rect {
		return line >= min(a.Line, b.Line) && line <= max(a.Line, b.Line) &&
			col >= min(a.Col, b.Col) && col < max(a.Col, b.Col)
	}
	if b.Line < a.Line || (b.Line == a.Line && b.Col < a.Col) {
		a, b = b, a
	}
	p := Position{Line: line, Col: col}
	return (p.Line > a.Line || (p.Line == a.Line && p.Col >= a.Col)) &&
		(p.Line < b.Line || (p.Line == b.Line && p.Col < b.Col))
}

// Renderer owns the frame and resolves terminal colors and font styles.
type Renderer struct {
	fonts            *fonts.FontSet
	frame            *image.RGBA
	width            int
	height           int
	pad              int
	palette          [256]color.RGBA
	fg               color.RGBA
	bg               color.RGBA
	selectBG         color.RGBA
	fgBrush, bgBrush *image.Uniform
	fullRedraw       bool
	ligatures        bool
	tiles            map[tileKey]*image.RGBA
	shapes           map[runKey][]fonts.PositionedGlyph
	text             []byte
	columns          []int
	// Hover is underlined, e.g. the link under the mouse pointer.
	Hover Selection
	// images caches scaled inline images by ID.
	images map[uint64]scaledImage
}

func New(fs *fonts.FontSet) *Renderer {
	r := &Renderer{fonts: fs, pad: 4, tiles: make(map[tileKey]*image.RGBA)}
	r.SetTheme(config.Theme{})
	for i := 16; i < 232; i++ {
		n := i - 16
		v := [3]uint8{uint8(n / 36), uint8((n / 6) % 6), uint8(n % 6)}
		for j, x := range v {
			if x != 0 {
				v[j] = uint8(55 + int(x)*40)
			}
		}
		r.palette[i] = color.RGBA{v[0], v[1], v[2], 255}
	}
	for i := 232; i < 256; i++ {
		v := uint8(8 + (i-232)*10)
		r.palette[i] = color.RGBA{v, v, v, 255}
	}
	return r
}

// SetTheme updates the terminal defaults and ANSI colors. The xterm color
// cube, grayscale ramp and explicit RGB colors are independent of the theme.
func (r *Renderer) SetTheme(theme config.Theme) {
	r.fg, r.bg, r.selectBG = theme.Foreground(), theme.Background(), theme.Selection()
	r.fgBrush, r.bgBrush = image.NewUniform(r.fg), image.NewUniform(r.bg)
	base := theme.Palette()
	copy(r.palette[:], base[:])
	r.fullRedraw = r.frame != nil
}

// SetBackgroundAlpha changes only the default canvas, not matching RGB
// colors in images, reversed text, selections or explicit cell backgrounds.
func (r *Renderer) SetBackgroundAlpha(alpha uint8) {
	c := r.bg
	r.bgBrush = image.NewUniform(color.RGBAModel.Convert(color.NRGBA{R: c.R, G: c.G, B: c.B, A: alpha}))
	r.fullRedraw = r.frame != nil
}

func (r *Renderer) Metrics() fonts.Metrics { return r.fonts.Metrics() }

// GridForSize returns the largest grid that fits the given pixel size.
func (r *Renderer) GridForSize(width, height int) (int, int) {
	m := r.fonts.Metrics()
	cols := (width - 2*r.pad) / m.CellW
	rows := (height - 2*r.pad) / m.CellH
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	return cols, rows
}

// ResizeFrame resizes an exclusively owned, zero-origin frame. Pixels are
// undefined until the caller repaints. It reuses storage for small resizes
// but releases oversized allocations after the window has shrunk substantially.
func ResizeFrame(frame *image.RGBA, width, height int) *image.RGBA {
	if width < 0 || height < 0 || width > math.MaxInt/4 || (height > 0 && width*4 > math.MaxInt/height) {
		panic("invalid RGBA frame dimensions")
	}
	if frame == nil {
		frame = &image.RGBA{}
	}
	stride := width * 4
	size := stride * height
	if cap(frame.Pix)/4 > size {
		frame.Pix = nil
	}
	frame.Pix = slices.Grow(frame.Pix[:0], size)[:size]
	frame.Stride = stride
	frame.Rect = image.Rect(0, 0, width, height)
	return frame
}

// Reuse the two common brushes without retaining arbitrary TrueColor values.
func (r *Renderer) brush(c color.RGBA) *image.Uniform {
	switch c {
	case r.bgBrush.C.(color.RGBA):
		return r.bgBrush
	case r.fg:
		return r.fgBrush
	default:
		return image.NewUniform(c)
	}
}

// Resize changes the frame size and returns the corresponding terminal grid.
func (r *Renderer) Resize(width, height int) (int, int) {
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	if r.frame == nil || r.width != width || r.height != height {
		r.width, r.height = width, height
		r.frame = ResizeFrame(r.frame, width, height)
		draw.Draw(r.frame, r.frame.Bounds(), r.bgBrush, image.Point{}, draw.Src)
	}
	return r.GridForSize(width, height)
}

func (r *Renderer) Frame() *image.RGBA { return r.frame }

func (r *Renderer) resolve(c uint32, foreground bool) color.RGBA {
	if vt.IsRGBColor(c) {
		return color.RGBA{uint8(c >> 16), uint8(c >> 8), uint8(c), 255}
	}
	if vt.IsPaletteColor(c) {
		return r.palette[vt.PaletteIndex(c)]
	}
	if foreground {
		return r.fg
	}
	return r.bg
}

func brighten(c color.RGBA) color.RGBA {
	return color.RGBA{uint8((int(c.R)*3 + 255) / 4), uint8((int(c.G)*3 + 255) / 4), uint8((int(c.B)*3 + 255) / 4), 255}
}

func dim(c color.RGBA) color.RGBA {
	scale := func(v uint8) uint8 { return uint8(int(v) * 2 / 3) }
	return color.RGBA{scale(c.R), scale(c.G), scale(c.B), 255}
}

// Draw redraws all terminal rows marked dirty. cursorOn also controls blinking.
func (r *Renderer) Draw(t *vt.Terminal, sel Selection, focused, cursorOn bool) []image.Rectangle {
	if r.frame == nil {
		return nil
	}
	if r.fullRedraw {
		// Repaint the padding as well as rows with no new terminal output.
		draw.Draw(r.frame, r.frame.Bounds(), r.bgBrush, image.Point{}, draw.Src)
		t.FullRedraw()
	}
	m := r.fonts.Metrics()
	dirty := t.DirtyRows()
	rects := make([]image.Rectangle, 0, t.Rows())
	cx, cy, cursorVisible, cursorStyle := t.Cursor()
	for y := 0; y < t.Rows(); y++ {
		if y >= len(dirty) || !dirty[y] {
			continue
		}
		rowRect := image.Rect(0, r.pad+y*m.CellH, r.width, r.pad+(y+1)*m.CellH)
		draw.Draw(r.frame, rowRect, r.bgBrush, image.Point{}, draw.Src)
		line := t.VisibleLineIndex(y)
		cells := t.VisibleLine(y)
		block := -1
		if cursorVisible && focused && cursorOn && y == cy && cursorStyle == 0 {
			block = cx
		}
		// The row fill already covered trailing blank cells. Leave one
		// after the last glyph to clip possible right-side overhangs.
		end := len(cells)
		if !sel.Valid && !r.Hover.Valid && !t.ReverseVideo() {
			for end > 0 && cells[end-1] == vt.BlankCell(vt.ColorDefault) {
				end--
			}
			if end > 0 && end < len(cells) {
				end++
			}
		}
		for x := 0; x < end; {
			if r.ligatures && x != block && cells[x].Rune > ' ' && !cells[x].IsWideCont() {
				x += r.drawRun(t, line, x, y, cells[x:], sel, block)
				continue
			}
			if !cells[x].IsWideCont() {
				r.drawCell(t, line, x, y, cells[x], sel.contains(line, x))
			}
			x++
		}
		if cursorVisible && focused && cursorOn && y == cy && cx >= 0 && cx < len(cells) {
			r.drawCursor(t, line, cx, cy, cells[cx], cursorStyle)
		}
		rects = append(rects, rowRect)
	}
	r.drawImages(t, sel, func(x, y int) {
		if cursorVisible && focused && cursorOn && x == cx && y == cy {
			cells := t.VisibleLine(y)
			r.drawCursor(t, t.VisibleLineIndex(y), x, y, cells[x], cursorStyle)
		}
	})
	t.ClearDirty()
	if r.fullRedraw {
		r.fullRedraw = false
		return append(rects[:0], r.frame.Bounds())
	}
	return rects
}

func (r *Renderer) colors(t *vt.Terminal, cell vt.Cell, selected bool) (color.RGBA, color.RGBA) {
	fg, bg := r.resolve(cell.Fg, true), r.resolve(cell.Bg, false)
	if cell.Attr&vt.AttrBold != 0 {
		fg = brighten(fg)
	}
	if cell.Attr&vt.AttrDim != 0 {
		fg = dim(fg)
	}
	if cell.Attr&vt.AttrReverse != 0 {
		fg, bg = bg, fg
	}
	if t.ReverseVideo() {
		fg, bg = bg, fg
	}
	// Check against the opaque theme color before applying canvas transparency.
	// Leave application-defined background pairs (including terminal art) alone.
	defaultBG := cell.Bg == vt.ColorDefault && (cell.Attr&vt.AttrReverse != 0) == t.ReverseVideo()
	if selected {
		bg = r.selectBG
	}
	if (selected || defaultBG) && cell.Attr&vt.AttrHidden == 0 {
		ratio := 4.5
		if cell.Attr&vt.AttrDim != 0 && !selected {
			ratio = 3
		}
		fg = readableColor(fg, bg, ratio)
	}
	if defaultBG && !selected {
		bg = r.bgBrush.C.(color.RGBA)
	}
	if cell.Attr&vt.AttrHidden != 0 {
		fg = bg
		if bg.A != 255 {
			fg = color.RGBA{}
		}
	}
	return fg, bg
}

func (r *Renderer) drawCell(t *vt.Terminal, line, x, y int, cell vt.Cell, selected bool) {
	m := r.fonts.Metrics()
	fg, bg := r.colors(t, cell, selected)
	rect := image.Rect(r.pad+x*m.CellW, r.pad+y*m.CellH, r.pad+(x+1)*m.CellW, r.pad+(y+1)*m.CellH)
	if cell.IsWide() {
		rect.Max.X += m.CellW
	}
	if !r.drawTile(rect, cell, fg, bg) {
		draw.Draw(r.frame, rect, r.brush(bg), image.Point{}, draw.Src)
		r.drawRune(cell.Rune, cell.Attr, x, y, fg)
	}
	for _, mark := range cell.Comb {
		if mark != 0 {
			r.drawRune(mark, cell.Attr, x, y, fg)
		}
	}
	r.decorate(rect, cell.Attr, fg, r.Hover.contains(line, x))
}

func (r *Renderer) decorate(rect image.Rectangle, attr vt.Attr, fg color.RGBA, hover bool) {
	if attr&vt.AttrUnderline != 0 || hover {
		yy := rect.Max.Y - 2
		draw.Draw(r.frame, image.Rect(rect.Min.X, yy, rect.Max.X, yy+1), r.brush(fg), image.Point{}, draw.Src)
	}
	if attr&vt.AttrStrike != 0 {
		yy := rect.Min.Y + rect.Dy()/2
		draw.Draw(r.frame, image.Rect(rect.Min.X, yy, rect.Max.X, yy+1), r.brush(fg), image.Point{}, draw.Src)
	}
}

func fontStyle(attr vt.Attr) fonts.Style {
	style := fonts.Regular
	if attr&vt.AttrBold != 0 && attr&vt.AttrItalic != 0 {
		style = fonts.BoldItalic
	} else if attr&vt.AttrBold != 0 {
		style = fonts.Bold
	} else if attr&vt.AttrItalic != 0 {
		style = fonts.Italic
	}
	return style
}

func (r *Renderer) drawRune(ch rune, attr vt.Attr, x, y int, fg color.RGBA) {
	if ch == 0 || ch == ' ' {
		return
	}
	face, ok := r.fonts.FaceFor(ch, fontStyle(attr))
	if !ok {
		return
	}
	g, ok := face.Glyph(ch)
	if !ok || g.Mask == nil {
		return
	}
	m := r.fonts.Metrics()
	r.paintGlyph(r.frame, image.Pt(r.pad+x*m.CellW, r.pad+y*m.CellH+m.Ascent), face, g, r.brush(fg))
}

func (r *Renderer) paintGlyph(frame *image.RGBA, baseline image.Point, face *fonts.Face, g fonts.Glyph, brush *image.Uniform) {
	p := baseline.Add(image.Pt(g.BearingX, g.BearingY))
	dst := g.Mask.Bounds().Add(p)
	draw.DrawMask(frame, dst, brush, image.Point{}, g.Mask, image.Point{}, draw.Over)
	if face.SyntheticBold() {
		dst.Min.X++
		dst.Max.X++
		draw.DrawMask(frame, dst, brush, image.Point{}, g.Mask, image.Point{}, draw.Over)
	}
}

func (r *Renderer) drawCursor(t *vt.Terminal, line, x, y int, cell vt.Cell, style int) {
	m := r.fonts.Metrics()
	rect := image.Rect(r.pad+x*m.CellW, r.pad+y*m.CellH, r.pad+(x+1)*m.CellW, r.pad+(y+1)*m.CellH)
	switch style {
	case 1:
		rect.Min.Y = rect.Max.Y - 2
	case 2:
		rect.Max.X = rect.Min.X + 2
	default:
		draw.Draw(r.frame, rect, r.fgBrush, image.Point{}, draw.Src)
		r.drawRune(cell.Rune, cell.Attr, x, y, r.bg)
		return
	}
	draw.Draw(r.frame, rect, r.fgBrush, image.Point{}, draw.Src)
}
