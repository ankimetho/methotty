package vt

// RuneWidth returns the number of terminal cells occupied by r: 0 for
// combining/format/control code points, 2 for East Asian Wide/Fullwidth
// characters and 1 otherwise.
func RuneWidth(r rune) int {
	if r < 0x20 || (r >= 0x7F && r < 0xA0) {
		return 0
	}
	if r < 0xAD {
		return 1
	}
	if inRanges(zeroWidthRanges[:], r) {
		return 0
	}
	if inRanges(wideRanges[:], r) {
		return 2
	}
	return 1
}

// IsWide reports whether r occupies two cells.
func IsWide(r rune) bool { return RuneWidth(r) == 2 }

// IsZeroWidth reports whether r is a combining or zero-width format rune.
func IsZeroWidth(r rune) bool { return RuneWidth(r) == 0 }

func inRanges(ranges []runeRange, r rune) bool {
	lo, hi := 0, len(ranges)-1
	for lo <= hi {
		mid := int(uint(lo+hi) >> 1)
		rr := ranges[mid]
		switch {
		case r < rr.lo:
			hi = mid - 1
		case r > rr.hi:
			lo = mid + 1
		default:
			return true
		}
	}
	return false
}
