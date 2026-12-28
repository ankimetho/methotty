package vt

import "unicode"

// Attr is a bit mask of cell rendition attributes.
type Attr uint16

const (
	AttrBold Attr = 1 << iota
	AttrDim
	AttrItalic
	AttrUnderline
	AttrBlink
	AttrReverse
	AttrHidden
	AttrStrike
	AttrWide     // leading cell of a double-width character
	AttrWideCont // trailing cell of a double-width character
)

// Color encoding. Zero means the terminal default. Values 1..256 are palette
// indices (index = value-1). Values with the rgbFlag bit set are 24-bit RGB.
const rgbFlag uint32 = 0x01000000

// ColorDefault is the default foreground/background sentinel.
const ColorDefault uint32 = 0

// PaletteColor returns the encoded color for palette index i (0..255).
func PaletteColor(i int) uint32 {
	if i < 0 {
		i = 0
	}
	if i > 255 {
		i = 255
	}
	return uint32(i) + 1
}

// RGBColor returns an encoded 24-bit color.
func RGBColor(r, g, b uint8) uint32 {
	return rgbFlag | uint32(r)<<16 | uint32(g)<<8 | uint32(b)
}

// IsRGBColor reports whether c encodes a 24-bit color.
func IsRGBColor(c uint32) bool { return c&rgbFlag != 0 }

// IsPaletteColor reports whether c encodes a palette index.
func IsPaletteColor(c uint32) bool { return c != 0 && c&rgbFlag == 0 }

// PaletteIndex returns the palette index for a palette color.
func PaletteIndex(c uint32) int { return int(c) - 1 }

// Cell is one terminal cell. It is deliberately compact (24 bytes) so grids
// and scrollback remain cache-friendly and allocate no per-cell objects.
type Cell struct {
	Rune rune
	Fg   uint32
	Bg   uint32
	Attr Attr
	// Link is the OSC 8 hyperlink of the cell (see Terminal.LinkURL); 0 is
	// none.
	Link uint16
	// Comb holds up to two combining marks; unused slots are 0.
	Comb [2]rune
}

// BlankCell returns a space cell with the given background color.
func BlankCell(bg uint32) Cell {
	return Cell{Rune: ' ', Bg: bg}
}

// IsWide reports whether the cell is the leading half of a wide character.
func (c Cell) IsWide() bool { return c.Attr&AttrWide != 0 }

// IsWideCont reports whether the cell is the trailing half of a wide character.
func (c Cell) IsWideCont() bool { return c.Attr&AttrWideCont != 0 }

// IsWordRune reports whether r is part of a word for double-click selection.
func IsWordRune(r rune) bool {
	if r == '_' {
		return true
	}
	if r <= ' ' {
		return false
	}
	if r < 0x80 {
		return (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')
	}
	if unicode.IsSpace(r) {
		return false
	}
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}
