package vt

import (
	"cmp"
	"image"
)

// Protocol IDs are scoped to a screen and are distinct from renderer IDs.
// Placements borrow immutable pixels; only named images outlive their last
// placement. Storage and placement costs share the terminal's image budget.
type kittyImage struct {
	id, number uint32
	alt        bool
	seq        uint64
	pix        *image.RGBA
}

func placementOrder(a, b *placement) int {
	if a.z != b.z {
		return cmp.Compare(a.z, b.z)
	}
	var aid, bid uint32
	if a.kitty != nil {
		aid = a.kitty.id
	}
	if b.kitty != nil {
		bid = b.kitty.id
	}
	return cmp.Compare(aid, bid)
}

func (t *Terminal) findKitty(c kittyCommand) *kittyImage {
	images := t.kitty.images
	for i := len(images) - 1; i >= 0; i-- {
		k := images[i]
		if k.alt == (t.active == t.alt) && (k.id == c.id || c.number != 0 && k.number == c.number) {
			return k
		}
	}
	return nil
}

// removeKittyData releases named images whose placements are already gone.
func (t *Terminal) removeKittyData(drop func(*kittyImage) bool) {
	kept := t.kitty.images[:0]
	for _, k := range t.kitty.images {
		if drop(k) {
			t.imageBytes -= len(k.pix.Pix)
		} else {
			kept = append(kept, k)
		}
	}
	clear(t.kitty.images[len(kept):])
	t.kitty.images = kept
}

func (t *Terminal) forgetKitty(k *kittyImage) {
	t.removeImages(func(p *placement) bool { return p.kitty == k })
	t.removeKittyData(func(o *kittyImage) bool { return o == k })
}

// Evict oldest entries first, without invalidating the source of a new
// placement. Even at maximum size a source and one scaled copy fit together.
func (t *Terminal) reserveImage(size int, keep *kittyImage, storing bool) {
	for {
		storeFull := storing && len(t.kitty.images) >= maxImageCount
		placementsFull := !storing && len(t.images) >= maxImageCount
		if !storeFull && !placementsFull && t.imageBytes+size <= maxImageBytes {
			return
		}
		var oldest *kittyImage
		for _, k := range t.kitty.images {
			if k != keep {
				oldest = k
				break
			}
		}
		if storeFull || !placementsFull && oldest != nil && (len(t.images) == 0 || oldest.seq < t.images[0].ID) {
			t.forgetKitty(oldest)
		} else {
			t.imageBytes -= t.images[0].cost
			t.images[0] = nil
			t.images = t.images[1:]
			t.markAllDirty()
		}
	}
}

// A failed transmission or invalid display rectangle must not replace an
// existing image. Validate both before committing the new pixels.
func (t *Terminal) commitKitty(c kittyCommand, k *kittyImage) {
	pix := k.pix
	var w, h int
	if c.action != 't' {
		var failure string
		pix, w, h, failure = t.kittyLayout(c, pix)
		if failure != "" {
			c.reply(t, failure)
			return
		}
	}
	if c.action != 'p' {
		t.storeKitty(k)
		c.id = k.id
	}
	if k.id == 0 {
		c.pid = 0
	}
	if c.action != 't' {
		t.place(pix, w, h, false, k, c)
	}
	c.reply(t, "OK")
}

func (t *Terminal) storeKitty(k *kittyImage) {
	if k.number != 0 {
		for {
			t.kitty.nextID++
			if t.kitty.nextID != 0 && t.findKitty(kittyCommand{id: t.kitty.nextID}) == nil {
				k.id = t.kitty.nextID
				break
			}
		}
	}
	if k.id == 0 {
		return
	}
	if old := t.findKitty(kittyCommand{id: k.id}); old != nil {
		t.forgetKitty(old)
	}
	t.reserveImage(len(k.pix.Pix), nil, true)
	t.nextImageID++
	k.seq = t.nextImageID
	t.kitty.images = append(t.kitty.images, k)
	t.imageBytes += len(k.pix.Pix)
}

func (t *Terminal) kittyLayout(c kittyCommand, pix *image.RGBA) (*image.RGBA, int, int, string) {
	if c.x != 0 || c.y != 0 || c.w != 0 || c.h != 0 {
		w, h := c.w, c.h
		if w == 0 {
			w = pix.Rect.Dx()
		}
		if h == 0 {
			h = pix.Rect.Dy()
		}
		r := image.Rect(c.x, c.y, c.x+w, c.y+h).Intersect(pix.Rect)
		if r.Empty() {
			return nil, 0, 0, kittyInvalid
		}
		pix = pix.SubImage(r).(*image.RGBA)
		pix.Rect = r.Sub(r.Min)
	}
	w, h := pix.Rect.Dx(), pix.Rect.Dy()
	cw, ch := t.cellSize()
	if c.cols != 0 {
		w = c.cols * cw
	}
	if c.rows != 0 {
		h = c.rows * ch
	}
	if w > maxImageSide || h > maxImageSide {
		return nil, 0, 0, kittyTooLarge
	}
	if c.cols != 0 && c.rows == 0 {
		h = max(1, (w*pix.Rect.Dy()+pix.Rect.Dx()/2)/pix.Rect.Dx())
	} else if c.rows != 0 && c.cols == 0 {
		w = max(1, (h*pix.Rect.Dx()+pix.Rect.Dy()/2)/pix.Rect.Dy())
	}
	if !validDisplaySize(pix, w, h) {
		return nil, 0, 0, kittyTooLarge
	}
	return pix, w, h, ""
}

func (t *Terminal) deleteKitty(c kittyCommand) {
	mode := c.del | 0x20
	free := mode != c.del
	var target *kittyImage
	if mode == 'i' || mode == 'n' {
		target = t.findKitty(c)
		if target == nil {
			return
		}
	}
	if mode == 'c' {
		c.x, c.y = t.active.cx+1, t.active.cy+1
	}
	freed := make(map[*kittyImage]bool)
	t.removeImages(func(p *placement) bool {
		if p.kitty == nil || !t.onScreen(p) {
			return false
		}
		row := t.screenRow(p.abs)
		x := c.x > p.Col && c.x <= p.Col+p.Cols
		y := c.y > row && c.y <= row+p.Rows
		var drop bool
		switch mode {
		case 'a':
			drop = row < t.rows && row+p.Rows > 0
		case 'i', 'n':
			drop = p.kitty == target && (c.pid == 0 || c.pid == p.pid)
		case 'c', 'p':
			drop = x && y
		case 'q':
			drop = x && y && c.z == p.z
		case 'x':
			drop = x
		case 'y':
			drop = y
		case 'z':
			drop = c.z == p.z
		case 'r':
			drop = p.kitty.id >= uint32(c.x) && p.kitty.id <= uint32(c.y)
		}
		if drop && free {
			freed[p.kitty] = true
		}
		return drop
	})
	if !free {
		return
	}
	if target != nil && c.pid == 0 {
		freed[target] = true
	}
	if mode == 'a' || mode == 'r' {
		for _, k := range t.kitty.images {
			if k.alt == (t.active == t.alt) && (mode == 'a' || k.id >= uint32(c.x) && k.id <= uint32(c.y)) {
				freed[k] = true
			}
		}
	}
	for _, p := range t.images {
		delete(freed, p.kitty)
	}
	t.removeKittyData(func(k *kittyImage) bool { return freed[k] })
}
