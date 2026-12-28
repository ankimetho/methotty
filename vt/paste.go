package vt

import "unicode/utf8"

// SanitizePaste makes pasted text safe for injection into a PTY. It maps
// CRLF/CR/LF to CR, keeps tabs, drops other C0/C1 control characters (notably
// ESC) and DEL, and replaces invalid UTF-8 with U+FFFD.
func SanitizePaste(data []byte) []byte {
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		b := data[i]
		switch {
		case b == '\r':
			if i+1 < len(data) && data[i+1] == '\n' {
				i++
			}
			out = append(out, '\r')
			i++
		case b == '\n':
			out = append(out, '\r')
			i++
		case b == '\t':
			out = append(out, '\t')
			i++
		case b < 0x20 || b == 0x7f:
			i++
		case b < 0x80:
			out = append(out, b)
			i++
		default:
			r, size := utf8.DecodeRune(data[i:])
			if r == utf8.RuneError && size == 1 {
				out = utf8.AppendRune(out, utf8.RuneError)
				i++
				continue
			}
			if r < 0xA0 {
				i += size
				continue
			}
			out = append(out, data[i:i+size]...)
			i += size
		}
	}
	return out
}

// PreparePaste returns bytes for a clipboard paste, honoring bracketed paste.
func (t *Terminal) PreparePaste(data []byte) []byte {
	clean := SanitizePaste(data)
	if !t.bracketedPaste {
		return clean
	}
	out := make([]byte, 0, len(clean)+12)
	out = append(out, "\x1b[200~"...)
	out = append(out, clean...)
	out = append(out, "\x1b[201~"...)
	return out
}
