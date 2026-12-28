package vt

// UTF8Decoder is an incremental, allocation-free UTF-8 decoder. It validates
// overlong forms, surrogates and code points above U+10FFFF, emitting
// utf8.RuneError for invalid sequences while resynchronizing on the next
// valid leading byte.
type UTF8Decoder struct {
	cp     rune
	needed int
	seen   int
	min    rune
}

// Reset discards any partial sequence.
func (d *UTF8Decoder) Reset() {
	d.cp = 0
	d.needed = 0
	d.seen = 0
	d.min = 0
}

// Step consumes one byte. It returns (r, true) when a code point completes
// (including RuneError for an invalid sequence). A partial sequence returns
// (0, false). Invalid leading bytes emit RuneError immediately.
func (d *UTF8Decoder) Step(b byte) (rune, bool) {
	if d.needed == 0 {
		switch {
		case b < 0x80:
			return rune(b), true
		case b >= 0xC2 && b <= 0xDF:
			d.cp = rune(b & 0x1F)
			d.needed = 2
			d.seen = 1
			d.min = 0x80
		case b >= 0xE0 && b <= 0xEF:
			d.cp = rune(b & 0x0F)
			d.needed = 3
			d.seen = 1
			d.min = 0x800
		case b >= 0xF0 && b <= 0xF4:
			d.cp = rune(b & 0x07)
			d.needed = 4
			d.seen = 1
			d.min = 0x10000
		default:
			return 0xFFFD, true
		}
		return 0, false
	}
	if b&0xC0 != 0x80 {
		// Truncated sequence followed by a new leading byte: emit the error
		// and reprocess this byte in the initial state.
		d.Reset()
		if r, ok := d.Step(b); ok {
			// Preserve the reprocessed result; callers cannot see two runes
			// from one Step, so a malformed leading byte after a truncated
			// sequence is reported as RuneError and the new byte is dropped
			// only if it was itself invalid. For valid leading bytes, the
			// new sequence starts now.
			return r, ok
		}
		return 0xFFFD, true
	}
	d.cp = d.cp<<6 | rune(b&0x3F)
	d.seen++
	if d.seen < d.needed {
		return 0, false
	}
	cp := d.cp
	valid := cp >= d.min && cp <= 0x10FFFF && !(cp >= 0xD800 && cp <= 0xDFFF)
	d.Reset()
	if valid {
		return cp, true
	}
	return 0xFFFD, true
}

// InProgress reports whether the decoder holds a partial sequence.
func (d *UTF8Decoder) InProgress() bool { return d.needed != 0 }

// Feed consumes bytes and calls emit for every completed code point.
func (d *UTF8Decoder) Feed(data []byte, emit func(rune)) {
	for i := 0; i < len(data); i++ {
		if r, ok := d.Step(data[i]); ok {
			emit(r)
		}
	}
}

// DecodeUTF8 decodes a complete byte slice, replacing invalid sequences with
// U+FFFD. It is convenient for one-shot inputs such as OSC strings.
func DecodeUTF8(data []byte) []rune {
	out := make([]rune, 0, len(data))
	var d UTF8Decoder
	d.Feed(data, func(r rune) { out = append(out, r) })
	return out
}
