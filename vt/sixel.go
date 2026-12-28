package vt

import (
	"image"
	"math"
)

// Sixel decoding (DEC VT340 / xterm). Data consists of:
//
//	"Pan;Pad;Ph;Pv  raster attributes: pixel aspect and image size
//	#Pc             select color register Pc
//	#Pc;Pu;Px;Py;Pz define register Pc (Pu 1 = HLS, 2 = RGB, values 0..100)
//	!Pn c           repeat sixel c Pn times
//	$               back to the start of the current band
//	-               next band (6 pixels down)
//	? .. ~          a column of six pixels, bit 0 at the top
//
// The image is decoded in two passes: the first finds the size, so the
// pixel buffer is allocated once and the size limit applies before any
// large allocation.

const sixelRegisters = 1024

// VT340 default colors, in percent.
var sixelDefaults = [16][3]int{
	{0, 0, 0}, {20, 20, 80}, {80, 13, 13}, {20, 80, 20},
	{80, 20, 80}, {20, 80, 80}, {80, 80, 20}, {53, 53, 53},
	{26, 26, 26}, {33, 33, 60}, {60, 26, 26}, {33, 60, 33},
	{60, 33, 60}, {33, 60, 60}, {60, 60, 33}, {80, 80, 80},
}

type sixelState struct {
	data    []byte
	i       int
	x, band int
	color   int
	scale   int // pixel rows per sixel row, from the raster aspect ratio
	palette [sixelRegisters][4]uint8
	img     *image.RGBA // nil during the sizing pass
	maxX    int
	maxY    int
}

func (s *sixelState) number() (int, bool) {
	n, ok := 0, false
	for s.i < len(s.data) && s.data[s.i] >= '0' && s.data[s.i] <= '9' {
		if n < 1_000_000 {
			n = n*10 + int(s.data[s.i]-'0')
		}
		s.i++
		ok = true
	}
	return n, ok
}

// numbers reads a ';'-separated list; missing values are -1.
func (s *sixelState) numbers() []int {
	var out []int
	for {
		n, ok := s.number()
		if !ok {
			n = -1
		}
		out = append(out, n)
		if s.i < len(s.data) && s.data[s.i] == ';' {
			s.i++
			continue
		}
		return out
	}
}

func percent(v int) uint8 { return uint8(min(100, max(0, v)) * 255 / 100) }

func hlsToRGB(h, l, sat int) (uint8, uint8, uint8) {
	// DEC hue 0 is blue, 120 red, 240 green; standard HSL has red at 0.
	hue := math.Mod(float64(h+240), 360) / 360
	light, s := float64(l)/100, float64(sat)/100
	if s == 0 {
		v := uint8(math.Round(light * 255))
		return v, v, v
	}
	q := light + s - light*s
	if light < 0.5 {
		q = light * (1 + s)
	}
	p := 2*light - q
	conv := func(t float64) uint8 {
		t = t - math.Floor(t)
		var v float64
		switch {
		case t < 1.0/6:
			v = p + (q-p)*6*t
		case t < 0.5:
			v = q
		case t < 2.0/3:
			v = p + (q-p)*(2.0/3-t)*6
		default:
			v = p
		}
		return uint8(math.Round(v * 255))
	}
	return conv(hue + 1.0/3), conv(hue), conv(hue - 1.0/3)
}

// run executes the data. With s.img nil it only measures.
func (s *sixelState) run() {
	s.i, s.x, s.band, s.color = 0, 0, 0, 0
	for s.i < len(s.data) {
		c := s.data[s.i]
		s.i++
		switch {
		case c == '"':
			v := s.numbers()
			if len(v) >= 2 && v[0] > 0 && v[1] > 0 {
				s.scale = max(1, min(10, int(math.Round(float64(v[0])/float64(v[1])))))
			}
			if len(v) >= 4 {
				s.maxX = max(s.maxX, min(v[2], maxImageSide))
				s.maxY = max(s.maxY, min(v[3], maxImageSide))
			}
		case c == '#':
			v := s.numbers()
			if v[0] < 0 || v[0] >= sixelRegisters {
				continue
			}
			s.color = v[0]
			if len(v) >= 5 && s.img != nil {
				switch v[1] {
				case 1:
					r, g, b := hlsToRGB(v[2], v[3], v[4])
					s.palette[s.color] = [4]uint8{r, g, b, 255}
				case 2:
					s.palette[s.color] = [4]uint8{percent(v[2]), percent(v[3]), percent(v[4]), 255}
				}
			}
		case c == '!':
			n, _ := s.number()
			if s.i < len(s.data) && s.data[s.i] >= '?' && s.data[s.i] <= '~' {
				bits := s.data[s.i] - '?'
				s.i++
				s.sixel(bits, max(1, n))
			}
		case c == '$':
			s.x = 0
		case c == '-':
			s.x = 0
			s.band++
		case c >= '?' && c <= '~':
			s.sixel(c-'?', 1)
		}
	}
}

func (s *sixelState) sixel(bits byte, repeat int) {
	top := s.band * 6 * s.scale
	if s.img == nil {
		if bits != 0 {
			for k := 5; k >= 0; k-- {
				if bits&(1<<k) != 0 {
					s.maxY = max(s.maxY, min(top+(k+1)*s.scale, maxImageSide))
					break
				}
			}
		}
		s.x = min(s.x+repeat, maxImageSide)
		s.maxX = max(s.maxX, s.x)
		return
	}
	b := s.img.Bounds()
	col := s.palette[s.color]
	for k := range 6 {
		if bits&(1<<k) == 0 {
			continue
		}
		for dy := range s.scale {
			y := top + k*s.scale + dy
			if y >= b.Max.Y {
				break
			}
			row := s.img.Pix[y*s.img.Stride:]
			for x := s.x; x < s.x+repeat && x < b.Max.X; x++ {
				copy(row[x*4:x*4+4], col[:])
			}
		}
	}
	s.x = min(s.x+repeat, maxImageSide)
}

// decodeSixel decodes a Sixel DCS. params are the DCS parameters before
// 'q'. It returns nil for empty or oversized images.
func decodeSixel(params, data []byte) (*image.RGBA, int, int) {
	// P2 = 1 keeps unset pixels transparent; otherwise they get color 0.
	transparent := false
	if fields := splitParams(params); len(fields) >= 2 && fields[1] == 1 {
		transparent = true
	}
	s := &sixelState{data: data, scale: 1}
	s.run()
	w, h := s.maxX, s.maxY
	if w <= 0 || h <= 0 || w*h > maxImagePixels {
		return nil, 0, 0
	}
	for i, c := range sixelDefaults {
		s.palette[i] = [4]uint8{percent(c[0]), percent(c[1]), percent(c[2]), 255}
	}
	for i := len(sixelDefaults); i < sixelRegisters; i++ {
		s.palette[i] = [4]uint8{0, 0, 0, 255}
	}
	s.img = image.NewRGBA(image.Rect(0, 0, w, h))
	s.scale = 1
	s.run()
	if !transparent {
		bg := s.palette[0]
		for i := 0; i < len(s.img.Pix); i += 4 {
			if s.img.Pix[i+3] == 0 {
				copy(s.img.Pix[i:i+4], bg[:])
			}
		}
	}
	return s.img, w, h
}

func splitParams(b []byte) []int {
	var out []int
	n, set := 0, false
	for _, c := range b {
		switch {
		case c >= '0' && c <= '9':
			n, set = min(n*10+int(c-'0'), 1_000_000), true
		case c == ';':
			if !set {
				n = -1
			}
			out = append(out, n)
			n, set = 0, false
		}
	}
	if !set {
		n = -1
	}
	return append(out, n)
}
