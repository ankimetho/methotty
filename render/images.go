package render

import (
	"image"
	"image/draw"

	"methotty/vt"

	xdraw "golang.org/x/image/draw"
)

// scaledImage caches an image at its current display size, so scaling
// happens once per image and font size, not on every frame.
type scaledImage struct {
	w, h int
	img  *image.RGBA
}

// drawImages paints the terminal's images over the text rows and then
// repaints cells that hold text, a background color, the selection or the
// cursor, so that text written over an image stays readable.
func (r *Renderer) drawImages(t *vt.Terminal, sel Selection, cursor func(x, y int)) {
	images := t.Images()
	if len(images) == 0 {
		r.images = nil
		return
	}
	m := r.fonts.Metrics()
	used := make(map[uint64]bool, len(images))
	area := image.Rect(r.pad, r.pad, r.pad+t.Cols()*m.CellW, r.pad+t.Rows()*m.CellH).Intersect(r.frame.Bounds())
	top := t.ScrollbackLen() - t.ViewOffset() // combined line of screen row 0
	for _, im := range images {
		row := im.Line - top
		if row >= t.Rows() || row+im.Rows <= 0 {
			continue
		}
		used[im.ID] = true
		w := max(1, im.Width*m.CellW/max(1, im.CellW))
		h := max(1, im.Height*m.CellH/max(1, im.CellH))
		scaled := r.scaled(im, w, h)
		origin := image.Pt(r.pad+im.Col*m.CellW, r.pad+row*m.CellH)
		dst := image.Rectangle{Min: origin, Max: origin.Add(image.Pt(w, h))}.Intersect(area)
		if dst.Empty() {
			continue
		}
		draw.Draw(r.frame, dst, scaled, dst.Min.Sub(origin), draw.Over)
		for y := max(0, row); y < min(t.Rows(), row+im.Rows); y++ {
			cells := t.VisibleLine(y)
			line := t.VisibleLineIndex(y)
			for x := im.Col; x < min(len(cells), im.Col+im.Cols); x++ {
				c := cells[x]
				selected := sel.contains(line, x)
				if c.IsWideCont() {
					continue
				}
				if c.Rune != ' ' && c.Rune != 0 || c.Bg != vt.ColorDefault || c.Attr&vt.AttrReverse != 0 ||
					selected || r.Hover.contains(line, x) {
					r.drawCell(t, line, x, y, c, selected)
				}
			}
			for x := im.Col; x < min(len(cells), im.Col+im.Cols); x++ {
				cursor(x, y)
			}
		}
	}
	for id := range r.images {
		if !used[id] {
			delete(r.images, id)
		}
	}
}

func (r *Renderer) scaled(im vt.Image, w, h int) *image.RGBA {
	if c, ok := r.images[im.ID]; ok && c.w == w && c.h == h {
		return c.img
	}
	img := im.Pix
	if b := img.Bounds(); b.Dx() != w || b.Dy() != h {
		img = image.NewRGBA(image.Rect(0, 0, w, h))
		xdraw.BiLinear.Scale(img, img.Bounds(), im.Pix, b, draw.Src, nil)
	}
	if r.images == nil {
		r.images = make(map[uint64]scaledImage)
	}
	r.images[im.ID] = scaledImage{w: w, h: h, img: img}
	return img
}
