package vt

// handleSGR applies Select Graphic Rendition parameters to the current pen.
func (t *Terminal) handleSGR(p *Params) {
	if p.Count() == 0 {
		t.pen = Cell{Fg: ColorDefault, Bg: ColorDefault}
		return
	}
	for i := 0; i < p.Count(); i++ {
		g := p.Group(i)
		if len(g) == 0 {
			continue
		}
		v := g[0]
		if v < 0 {
			v = 0
		}
		switch {
		case v == 0:
			t.pen.Attr = 0
			t.pen.Fg = ColorDefault
			t.pen.Bg = ColorDefault
		case v == 1:
			t.pen.Attr |= AttrBold
		case v == 2:
			t.pen.Attr |= AttrDim
		case v == 3:
			t.pen.Attr |= AttrItalic
		case v == 4:
			if len(g) >= 2 && g[1] == 0 {
				t.pen.Attr &^= AttrUnderline
			} else {
				t.pen.Attr |= AttrUnderline
			}
		case v == 5 || v == 6:
			t.pen.Attr |= AttrBlink
		case v == 7:
			t.pen.Attr |= AttrReverse
		case v == 8:
			t.pen.Attr |= AttrHidden
		case v == 9:
			t.pen.Attr |= AttrStrike
		case v == 21:
			t.pen.Attr |= AttrUnderline
		case v == 22:
			t.pen.Attr &^= AttrBold | AttrDim
		case v == 23:
			t.pen.Attr &^= AttrItalic
		case v == 24:
			t.pen.Attr &^= AttrUnderline
		case v == 25:
			t.pen.Attr &^= AttrBlink
		case v == 27:
			t.pen.Attr &^= AttrReverse
		case v == 28:
			t.pen.Attr &^= AttrHidden
		case v == 29:
			t.pen.Attr &^= AttrStrike
		case v >= 30 && v <= 37:
			t.pen.Fg = PaletteColor(v - 30)
		case v == 38:
			if c, consumed, ok := extendedColor(p, i); ok {
				t.pen.Fg = c
				i += consumed
			}
		case v == 39:
			t.pen.Fg = ColorDefault
		case v >= 40 && v <= 47:
			t.pen.Bg = PaletteColor(v - 40)
		case v == 48:
			if c, consumed, ok := extendedColor(p, i); ok {
				t.pen.Bg = c
				i += consumed
			}
		case v == 49:
			t.pen.Bg = ColorDefault
		case v >= 90 && v <= 97:
			t.pen.Fg = PaletteColor(v - 90 + 8)
		case v >= 100 && v <= 107:
			t.pen.Bg = PaletteColor(v - 100 + 8)
		}
	}
}

// extendedColor parses 38/48 with semicolon groups or colon subparameters.
func extendedColor(p *Params, i int) (color uint32, consumed int, ok bool) {
	g := p.Group(i)
	if len(g) >= 2 && g[1] >= 0 {
		mode := g[1]
		switch mode {
		case 5:
			if len(g) >= 3 && g[2] >= 0 {
				return PaletteColor(g[2]), 0, true
			}
		case 2:
			var r, gg, b int
			if len(g) >= 6 && g[2] < 0 {
				r, gg, b = g[3], g[4], g[5]
			} else if len(g) >= 5 {
				r, gg, b = g[2], g[3], g[4]
			} else {
				return 0, 0, false
			}
			return RGBColor(clampByte(r), clampByte(gg), clampByte(b)), 0, true
		}
		return 0, 0, false
	}
	if i+1 >= p.Count() {
		return 0, 0, false
	}
	mode := p.First(i+1, -1)
	switch mode {
	case 5:
		if i+2 < p.Count() {
			return PaletteColor(p.First(i+2, 0)), 2, true
		}
	case 2:
		if i+4 < p.Count() {
			r := p.First(i+2, 0)
			gg := p.First(i+3, 0)
			b := p.First(i+4, 0)
			return RGBColor(clampByte(r), clampByte(gg), clampByte(b)), 4, true
		}
	}
	return 0, 0, false
}

func clampByte(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}
