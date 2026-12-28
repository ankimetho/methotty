package render

import (
	"image"
	"image/draw"
	"unicode/utf8"

	"github.com/go-text/typesetting/language"

	"methotty/platform/fonts"
	"methotty/vt"
)

// SetLigatures enables OpenType shaping, including contextual forms and
// ligatures. It never changes terminal metrics or the contents of cells.
func (r *Renderer) SetLigatures(enabled bool) {
	if r.ligatures == enabled {
		return
	}
	r.ligatures = enabled
	r.fullRedraw = r.frame != nil
	r.shapes = nil
	if enabled {
		r.shapes = make(map[runKey][]fonts.PositionedGlyph)
	}
}

type runKey struct {
	face *fonts.Face
	text string
}

// drawRun consumes a nonempty prefix of cells. Keep cluster-to-column
// mapping separate from the shape cache: marks consume no cells, wide
// characters consume two, and identical text can appear at any origin.
func (r *Renderer) drawRun(t *vt.Terminal, line, x, y int, cells []vt.Cell, sel Selection, block int) int {
	first := cells[0]
	style := fontStyle(first.Attr)
	face, _ := r.fonts.FaceFor(first.Rune, style)
	selected, hover := sel.contains(line, x), r.Hover.contains(line, x)
	var script language.Script
	r.text, r.columns = r.text[:0], r.columns[:0]
	n := 0
	for n < len(cells) && n < 128 {
		c := cells[n]
		if c.IsWideCont() {
			n++
			continue
		}
		if c.Rune <= ' ' || x+n == block || c.Attr != first.Attr || c.Fg != first.Fg || c.Bg != first.Bg || c.Link != first.Link ||
			sel.contains(line, x+n) != selected || r.Hover.contains(line, x+n) != hover {
			break
		}
		if next, _ := r.fonts.FaceFor(c.Rune, style); next != face {
			break
		}
		if s := language.LookupScript(c.Rune); s.Strong() {
			if script != 0 && s != script {
				break
			}
			script = s
		}
		r.text = utf8.AppendRune(r.text, c.Rune)
		r.columns = append(r.columns, n)
		for _, mark := range c.Comb {
			if mark != 0 {
				r.text = utf8.AppendRune(r.text, mark)
				r.columns = append(r.columns, n)
			}
		}
		n++
	}
	if n < len(cells) && cells[n].IsWideCont() {
		n++
	}
	var glyphs []fonts.PositionedGlyph
	if face != nil && len(r.columns) > 1 {
		var hit bool
		glyphs, hit = r.shapes[runKey{face, string(r.text)}]
		if !hit {
			key := runKey{face, string(r.text)}
			glyphs = face.Shape([]rune(key.text))
			if len(r.shapes) >= 512 {
				clear(r.shapes)
			}
			r.shapes[key] = glyphs
		}
	}
	if len(glyphs) == 0 {
		for i, c := range cells[:n] {
			if !c.IsWideCont() {
				r.drawCell(t, line, x+i, y, c, selected)
			}
		}
		return n
	}
	r.columns = append(r.columns, n)
	m := r.Metrics()
	fg, bg := r.colors(t, first, selected)
	rect := image.Rect(r.pad+x*m.CellW, r.pad+y*m.CellH, r.pad+(x+n)*m.CellW, r.pad+(y+1)*m.CellH)
	draw.Draw(r.frame, rect, r.brush(bg), image.Point{}, draw.Src)
	brush := r.brush(fg)
	rtl := glyphs[0].Start > glyphs[len(glyphs)-1].Start
	for _, g := range glyphs {
		if g.Mask == nil {
			continue
		}
		col := r.columns[g.Start]
		if rtl {
			col = n - r.columns[g.End]
		}
		p := rect.Min.Add(image.Pt(col*m.CellW+g.X, m.Ascent+g.Y))
		r.paintGlyph(r.frame, p, face, g.Glyph, brush)
	}
	r.decorate(rect, first.Attr, fg, hover)
	return n
}
