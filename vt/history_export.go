package vt

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxHistoryRows = 1000

// ExportHistory returns the newest complete scrollback rows fitting maxBytes
// and 1000 physical rows. LF ends a logical line; soft wraps are joined. Never
// include either screen, even when the last row wraps onto the main screen.
func (t *Terminal) ExportHistory(maxBytes int) string {
	end := t.ScrollbackLen()
	var rows []string
	for i := end - 1; i >= max(0, end-maxHistoryRows) && maxBytes > 0; i-- {
		cells, wrapped := t.reflowLine(i)
		var b strings.Builder
		for _, c := range cells {
			if c.IsWideCont() {
				continue
			}
			if c.Attr&AttrHidden != 0 || unicode.IsControl(c.Rune) {
				b.WriteByte(' ')
				if c.IsWide() {
					b.WriteByte(' ')
				}
			} else {
				b.WriteRune(c.Rune)
				for _, r := range c.Comb {
					if r != 0 && !unicode.IsControl(r) {
						b.WriteRune(r)
					}
				}
			}
			if b.Len() > maxBytes {
				break
			}
		}
		if !wrapped || i == end-1 {
			b.WriteByte('\n')
		}
		if b.Len() > maxBytes {
			break
		}
		rows = append(rows, b.String())
		maxBytes -= b.Len()
	}
	slices.Reverse(rows)
	return strings.Join(rows, "")
}

// RestoreHistory seeds a fresh terminal's scrollback from LF-terminated plain
// text. Rewrap at the current width, keeping at most 1000 physical rows and
// respecting the configured limit. Reject controls rather than parsing input.
func (t *Terminal) RestoreHistory(text string) {
	limit := min(maxHistoryRows, t.scrollback.Max())
	if limit == 0 || t.ScrollbackLen() != 0 || t.active != t.main || !strings.HasSuffix(text, "\n") || !utf8.ValidString(text) {
		return
	}
	// Stage in a bounded ring so even one very long line can be rewrapped
	// without expanding the terminal's configured history or dropping live rows.
	h := NewScrollback(limit, t.cols)
	var row []Cell
	for _, r := range text {
		if r == '\n' {
			h.Push(row, false)
			row = row[:0]
			continue
		}
		if unicode.IsControl(r) {
			return
		}
		width := min(t.cols, RuneWidth(r))
		if width == 0 {
			i := len(row) - 1
			if i >= 0 && row[i].IsWideCont() {
				i--
			}
			if i >= 0 {
				if j := slices.Index(row[i].Comb[:], 0); j >= 0 {
					row[i].Comb[j] = r
				}
			}
			continue
		}
		if len(row)+width > t.cols {
			h.push(row, true, len(row) < t.cols)
			row = row[:0]
		}
		if width == 2 {
			row = append(row, Cell{Rune: r, Attr: AttrWide}, Cell{Attr: AttrWideCont})
		} else {
			row = append(row, Cell{Rune: r})
		}
	}
	for i := 0; i < h.count; i++ {
		*t.scrollback.nextLine() = h.lines[(h.head+i)%h.max]
	}
}
