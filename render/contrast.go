package render

import (
	"image/color"
	"math"
)

// Linearize sRGB once rather than computing powers for every cell.
var linearRGB = func() [256]float64 {
	var table [256]float64
	for i := range table {
		v := float64(i) / 255
		if v <= 0.04045 {
			table[i] = v / 12.92
		} else {
			table[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return table
}()

func luminance(c color.RGBA) float64 {
	return 0.2126*linearRGB[c.R] + 0.7152*linearRGB[c.G] + 0.0722*linearRGB[c.B]
}

// readableColor mixes in just enough white or black to reach the requested
// contrast. For ratios up to 4.5 at least one endpoint always works.
func readableColor(fg, bg color.RGBA, ratio float64) color.RGBA {
	f, b := luminance(fg)+0.05, luminance(bg)+0.05
	if f >= ratio*b || b >= ratio*f {
		return fg
	}
	end := 0
	if 1.05/b >= b/0.05 {
		end = 255
	}
	lo, hi := 0, 255
	best := color.RGBA{uint8(end), uint8(end), uint8(end), 255}
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		mix := func(v uint8) uint8 { return uint8((int(v)*(255-mid) + end*mid + 127) / 255) }
		c := color.RGBA{mix(fg.R), mix(fg.G), mix(fg.B), 255}
		l := luminance(c) + 0.05
		if l >= ratio*b || b >= ratio*l {
			hi, best = mid, c
		} else {
			lo = mid
		}
	}
	return best
}
