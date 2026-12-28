package render

import (
	"image"
	"image/color"
	"image/draw"

	"methotty/platform/fonts"
	"methotty/vt"
)

type tileKey struct {
	ch     rune
	style  fonts.Style
	fg, bg color.RGBA
}

// Cache the premultiplied composite, not just the alpha mask. Decorations and
// combining marks stay separate. Overhangs need the original blending path.
func (r *Renderer) drawTile(rect image.Rectangle, cell vt.Cell, fg, bg color.RGBA) bool {
	if cell.Rune <= ' ' || cell.IsWide() {
		return false
	}
	key := tileKey{cell.Rune, fontStyle(cell.Attr), fg, bg}
	tile, hit := r.tiles[key]
	if !hit {
		m := r.Metrics()
		limit := min(1024, (4<<20)/(4*m.CellW*m.CellH))
		if limit == 0 {
			return false
		}
		if len(r.tiles) >= limit {
			clear(r.tiles)
		}
		face, ok := r.fonts.FaceFor(key.ch, key.style)
		if !ok {
			return false
		}
		g, ok := face.Glyph(key.ch)
		if !ok || g.Mask == nil {
			return false
		}
		width := g.Width
		if face.SyntheticBold() {
			width++
		}
		if g.BearingX >= 0 && g.BearingX+width <= m.CellW && m.Ascent+g.BearingY >= 0 && m.Ascent+g.BearingY+g.Height <= m.CellH {
			tile = image.NewRGBA(image.Rect(0, 0, m.CellW, m.CellH))
			draw.Draw(tile, tile.Bounds(), r.brush(bg), image.Point{}, draw.Src)
			r.paintGlyph(tile, image.Pt(0, m.Ascent), face, g, r.brush(fg))
		}
		r.tiles[key] = tile
	}
	if tile == nil {
		return false
	}
	draw.Draw(r.frame, rect, tile, image.Point{}, draw.Src)
	return true
}
