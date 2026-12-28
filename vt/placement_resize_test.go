package vt

import "testing"

func TestImageRowFollowsReflow(t *testing.T) {
	term := NewTerminal(8, 4, 10)
	term.Write([]byte("abcdef\r\n\x1b_Ga=T,f=24,s=1,v=1,C=1;/wAA\x1b\\\x1b[H"))
	for _, tc := range []struct{ width, row int }{{8, 1}, {3, 2}, {8, 1}} {
		term.Resize(tc.width, 4)
		images := term.Images()
		if len(images) != 1 || images[0].Line != tc.row {
			t.Fatalf("width %d: expected one image on row %d, got %+v", tc.width, tc.row, images)
		}
	}
}
