package vt

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/draw"
	"math"
	"slices"
	"strconv"
	"strings"

	// Formats accepted by iTerm2 inline images.
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"

	xdraw "golang.org/x/image/draw"
)

// Inline images (Sixel, iTerm2 OSC 1337 and Kitty) are anchored to the text
// grid: an image covers a block of cells starting at the cursor and moves
// with the text when it scrolls, including into the scrollback. Erasing
// any of its cells removes the image; text printed over it is drawn on top.
//
// Limits protect against huge or hostile input: a single image may have at
// most maxImagePixels pixels (checked before decoding), and each terminal
// keeps at most maxImageBytes of image data, dropping the oldest first.

const (
	maxImagePixels = 25_000_000
	maxImageSide   = 16384
	maxImageBytes  = 256 << 20
	maxImageCount  = 1024 // also bound tiny images and repeated placements
)

func validImageSize(w, h int) bool {
	return w > 0 && h > 0 && w <= maxImageSide && h <= maxImageSide && w <= maxImagePixels/h
}

// The renderer's separable bilinear scaler needs a temporary [4]float64
// per destination column and source row. Bound that cross product too.
func validDisplaySize(pix *image.RGBA, w, h int) bool {
	return validImageSize(w, h) && (pix.Bounds().Size() == image.Pt(w, h) || w*pix.Rect.Dy() <= maxImageBytes/32)
}

// Image is a placed image as seen by the renderer.
type Image struct {
	ID uint64
	// Pix holds the pixels. It is shared and must not be modified.
	Pix *image.RGBA
	// Line is the combined line index (see LineAt) of the top row; it may
	// be negative when the top has left the scrollback.
	Line, Col  int
	Cols, Rows int
	// Width and Height are the intended size in pixels for a cell of
	// CellW x CellH. Renderers scale this when the font size differs.
	Width, Height int
	CellW, CellH  int
}

type placement struct {
	Image
	abs   int64 // absolute line of the top row: DroppedLines() + combined index
	alt   bool  // on the alternate screen
	cost  int   // owned pixels and any scaled renderer copy
	kitty *kittyImage
	pid   uint32
	z     int32
}

// SetCellSize tells the terminal the size of a cell in pixels. It is used
// to size images and to answer pixel-size queries.
func (t *Terminal) SetCellSize(w, h int) {
	if w > 0 && h > 0 && w <= maxImageSide && h <= maxImageSide {
		t.cellW, t.cellH = w, h
	}
}

func (t *Terminal) cellSize() (int, int) {
	if t.cellW <= 0 || t.cellH <= 0 {
		return 10, 20
	}
	return t.cellW, t.cellH
}

// absRow is the absolute line of screen row y.
func (t *Terminal) absRow(y int) int64 {
	return int64(t.DroppedLines()) + int64(t.scrollback.Len()+y)
}

// screenRow is the screen row of an absolute line.
func (t *Terminal) screenRow(abs int64) int {
	return int(abs - int64(t.DroppedLines()) - int64(t.scrollback.Len()))
}

// Images returns the images of the active screen.
func (t *Terminal) Images() []Image {
	t.pruneImages()
	alt := t.active == t.alt
	dropped := int64(t.DroppedLines())
	var out []Image
	cw, ch := t.cellSize()
	scaleBudget := maxImageBytes
	placements := t.images
	if !slices.IsSortedFunc(placements, placementOrder) {
		placements = slices.Clone(placements)
		slices.SortStableFunc(placements, placementOrder)
	}
	for _, p := range placements {
		if p.alt == alt {
			img := p.Image
			// Zoom can change the allocation since placement. Do not hand
			// the renderer an unbounded scale request after a font change.
			w, h := max(1, img.Width*cw/img.CellW), max(1, img.Height*ch/img.CellH)
			if !validDisplaySize(img.Pix, w, h) {
				continue
			}
			if img.Pix.Bounds().Size() != image.Pt(w, h) {
				if w*h*4 > scaleBudget {
					continue
				}
				scaleBudget -= w * h * 4
			}
			img.Line = int(p.abs - dropped)
			out = append(out, img)
		}
	}
	return out
}

// pruneImages drops images that left the scrollback completely.
func (t *Terminal) pruneImages() {
	dropped := int64(t.DroppedLines())
	t.removeImages(func(p *placement) bool { return p.abs+int64(p.Rows) <= dropped })
}

func (t *Terminal) removeImages(drop func(*placement) bool) {
	kept := t.images[:0]
	for _, p := range t.images {
		if drop(p) {
			t.imageBytes -= p.cost
			continue
		}
		kept = append(kept, p)
	}
	if len(kept) < len(t.images) {
		t.markAllDirty()
	}
	clear(t.images[len(kept):])
	t.images = kept
}

// onScreen reports whether p belongs to the active screen.
func (t *Terminal) onScreen(p *placement) bool { return p.alt == (t.active == t.alt) }

// eraseImages removes images of the active screen that overlap the screen
// cells x0..x1 on row y.
func (t *Terminal) eraseImages(y, x0, x1 int) {
	if len(t.images) == 0 {
		return
	}
	abs := t.absRow(y)
	t.removeImages(func(p *placement) bool {
		return t.onScreen(p) && abs >= p.abs && abs < p.abs+int64(p.Rows) &&
			x1 >= p.Col && x0 < p.Col+p.Cols
	})
}

// shiftImages moves images whose top row lies in rows top..bot up by n
// (down for negative n), for scrolls that do not feed the scrollback.
// Images moved out of the region are removed.
func (t *Terminal) shiftImages(top, bot, n int) {
	if len(t.images) == 0 || n == 0 {
		return
	}
	t.removeImages(func(p *placement) bool {
		if !t.onScreen(p) {
			return false
		}
		row := t.screenRow(p.abs)
		if row+p.Rows <= top || row > bot {
			return false
		}
		row -= n
		p.abs -= int64(n)
		return row+p.Rows <= top || row > bot
	})
}

// scrollFeedsScrollback reports whether scrolling the active region moves
// lines into the scrollback, which keeps absolute lines stable.
func (t *Terminal) scrollFeedsScrollback(top, bot int) bool {
	return t.active == t.main && top == 0 && bot == t.rows-1 && t.scrollback.Max() > 0
}

// clearImages removes images, all of them or those of one screen.
func (t *Terminal) clearImages(all bool, alt bool) {
	t.removeImages(func(p *placement) bool { return all || p.alt == alt })
	if all || alt == (t.active == t.alt) {
		t.kitty.pending = nil
	}
	t.removeKittyData(func(k *kittyImage) bool { return all || k.alt == alt })
}

// placeImage puts img at the cursor, covering width x height pixels, and
// moves the cursor: below the image (Sixel) or behind its last row (iTerm2).
func (t *Terminal) placeImage(img *image.RGBA, width, height int, cursorBelow bool) {
	t.place(img, width, height, cursorBelow, nil, kittyCommand{})
}

func (t *Terminal) place(img *image.RGBA, width, height int, cursorBelow bool, k *kittyImage, cmd kittyCommand) {
	if img == nil || !validDisplaySize(img, width, height) {
		return
	}
	cw, ch := t.cellSize()
	s := t.active
	cols := min((width+cw-1)/cw, t.cols-s.cx)
	rows := (height + ch - 1) / ch
	if cols <= 0 || rows <= 0 {
		return
	}
	// Named Kitty images are already charged to the store, just once.
	size := 0
	if k == nil {
		size = len(img.Pix)
	} else if k.id == 0 {
		size = len(k.pix.Pix) // a crop still retains the full source
	}
	if img.Bounds().Size() != image.Pt(width, height) {
		size += 4 * width * height
	}
	t.nextImageID++
	p := &placement{
		Image: Image{ID: t.nextImageID, Pix: img, Col: s.cx, Cols: cols, Rows: rows,
			Width: width, Height: height, CellW: cw, CellH: ch},
		abs: t.absRow(s.cy),
		alt: s == t.alt, cost: size, kitty: k, pid: cmd.pid, z: cmd.z,
	}
	t.removeImages(func(o *placement) bool {
		if k != nil {
			return cmd.pid != 0 && o.kitty == k && o.pid == cmd.pid
		}
		// Sixel/iTerm2 previews redraw in place. Kitty permits layering.
		return o.kitty == nil && o.alt == p.alt && o.abs >= p.abs && o.abs+int64(o.Rows) <= p.abs+int64(rows) &&
			o.Col >= p.Col && o.Col+o.Cols <= p.Col+cols
	})
	t.reserveImage(size, k, false)
	t.images = append(t.images, p)
	t.imageBytes += size
	t.markAllDirty()
	if cmd.noMove {
		return
	}
	s.wrapNext = false
	startCol := s.cx
	for range rows - 1 {
		t.lineFeed()
	}
	if cursorBelow {
		t.lineFeed()
		s.cx = startCol
	} else {
		s.cx = startCol + cols
		if s.cx >= t.cols {
			s.cx = t.cols - 1
			s.wrapNext = t.autoWrap
		}
	}
}

func ignoreImage(*Terminal) {}

// Bound work even for Sixel streams that repeatedly overpaint a tiny raster.
// Also cap parameter lists before the decoder allocates a slice per list.
func boundedSixel(data []byte) bool {
	budget := 4 * maxImagePixels
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '#', '"':
			fields := 1
			for i+1 < len(data) {
				b := data[i+1]
				if b == ';' {
					fields++
					if fields > 16 {
						return false
					}
				} else if b < '0' || b > '9' {
					break
				}
				i++
			}
		case '!':
			n := 0
			for i+1 < len(data) && data[i+1] >= '0' && data[i+1] <= '9' {
				i++
				n = min(maxImageSide, 10*n+int(data[i]-'0'))
			}
			if i+1 < len(data) && data[i+1] > '?' {
				budget -= n
				if budget < 0 {
					return false
				}
			}
		}
	}
	return true
}

// DCS is the Action implementation for device control strings.
func (t *Terminal) DCS(data []byte) {
	// Parameters and intermediates come first, then the final byte.
	i := 0
	for i < len(data) && (data[i] >= 0x20 && data[i] <= 0x3F) {
		i++
	}
	if i >= len(data) || data[i] != 'q' {
		return
	}
	if i > 256 || len(data) > maxImageString {
		return
	}
	if t.OnImageReady != nil {
		data = bytes.Clone(data)
	}
	t.decodeImage(func() imageResult {
		if !boundedSixel(data[i+1:]) {
			return ignoreImage
		}
		img, width, height := decodeSixel(data[:i], data[i+1:])
		return func(t *Terminal) { t.placeImage(img, width, height, true) }
	})
}

// iTerm2 inline images: OSC 1337 ; File = key=value;... : base64 ST.
func (t *Terminal) inlineImage(rest string) {
	args, payload, ok := strings.Cut(strings.TrimPrefix(rest, "File="), ":")
	if !ok || !strings.HasPrefix(rest, "File=") || len(args) > maxOSC || len(payload) > maxImageString {
		return
	}
	opts := map[string]string{}
	for _, kv := range strings.Split(args, ";") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			opts[strings.ToLower(k)] = v
		}
	}
	if opts["inline"] != "1" {
		return // a file transfer, not an image to show
	}
	cw, ch := t.cellSize()
	areaW, areaH, room := t.cols*cw, t.rows*ch, (t.cols-t.active.cx)*cw
	t.decodeImage(func() imageResult {
		data, err := decodeBase64(payload)
		if err != nil {
			return ignoreImage
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || !validImageSize(cfg.Width, cfg.Height) {
			return ignoreImage
		}
		w, h := imageBox(cfg.Width, cfg.Height, opts["width"], opts["height"], opts["preserveaspectratio"] != "0",
			areaW, areaH, room, cw, ch)
		if !validImageSize(w, h) {
			return ignoreImage
		}
		src, _, err := image.Decode(bytes.NewReader(data))
		if err != nil || !validImageSize(src.Bounds().Dx(), src.Bounds().Dy()) {
			return ignoreImage
		}
		img := toRGBA(src, w, h)
		return func(t *Terminal) { t.placeImage(img, w, h, false) }
	})
}

func decodeBase64(s string) ([]byte, error) {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, s)
	if data, err := base64.StdEncoding.DecodeString(s); err == nil {
		return data, nil
	}
	return base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
}

// imageBox computes the displayed size in pixels from iTerm2's width and
// height arguments ("auto", N cells, Npx or N% of the terminal). Without
// arguments, images wider than the room right of the cursor shrink to fit.
func imageBox(natW, natH int, wSpec, hSpec string, keepAspect bool, areaW, areaH, room, cw, ch int) (int, int) {
	parse := func(spec string, cell, area int) (int, bool) {
		spec = strings.TrimSpace(strings.ToLower(spec))
		switch {
		case spec == "" || spec == "auto":
			return 0, false
		case strings.HasSuffix(spec, "px"):
			n, err := strconv.Atoi(strings.TrimSuffix(spec, "px"))
			return n, err == nil && n > 0
		case strings.HasSuffix(spec, "%"):
			n, err := strconv.Atoi(strings.TrimSuffix(spec, "%"))
			return area * n / 100, err == nil && n > 0
		default:
			n, err := strconv.Atoi(spec)
			return n * cell, err == nil && n > 0
		}
	}
	w, wSet := parse(wSpec, cw, areaW)
	h, hSet := parse(hSpec, ch, areaH)
	ratio := float64(natW) / float64(natH)
	switch {
	case !wSet && !hSet:
		w, h = natW, natH
		if w > room {
			w, h = room, int(math.Round(float64(room)/ratio))
		}
	case wSet && !hSet:
		h = natH
		if keepAspect {
			h = int(math.Round(float64(w) / ratio))
		}
	case hSet && !wSet:
		w = natW
		if keepAspect {
			w = int(math.Round(float64(h) * ratio))
		}
	case keepAspect:
		// Fit into the box.
		if float64(w)/float64(h) > ratio {
			w = int(math.Round(float64(h) * ratio))
		} else {
			h = int(math.Round(float64(w) / ratio))
		}
	}
	w, h = min(w, maxImageSide), min(h, maxImageSide)
	return w, h
}

// toRGBA converts src. Images much larger than their display size are
// scaled down to save memory.
func toRGBA(src image.Image, w, h int) *image.RGBA {
	b := src.Bounds()
	if b.Dx()*b.Dy() > 4*w*h {
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
		return dst
	}
	if rgba, ok := src.(*image.RGBA); ok && b.Min == (image.Point{}) {
		return rgba
	}
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

// deviceAttributes answers DA1: a VT220 with Sixel graphics (4) and ANSI
// color (22). Programs such as chafa and yazi look for the 4.
const deviceAttributes = "\x1b[?62;4;22c"

// graphicsAttributes answers XTSMGRAPHICS (CSI ? Pi ; Pa ; Pv S) queries
// for the number of Sixel color registers and the largest Sixel image.
func (t *Terminal) graphicsAttributes(p *Params) {
	item, action := p.First(0, 0), p.First(1, 0)
	if action != 1 && action != 4 { // only "read" and "read maximum"
		t.reply("\x1b[?" + strconv.Itoa(item) + ";3;0S")
		return
	}
	switch item {
	case 1:
		t.reply("\x1b[?1;0;" + strconv.Itoa(sixelRegisters) + "S")
	case 2:
		cw, ch := t.cellSize()
		w, h := min(t.cols*cw, maxImageSide), min(t.rows*ch, maxImageSide)
		t.reply("\x1b[?2;0;" + strconv.Itoa(w) + ";" + strconv.Itoa(h) + "S")
	default:
		t.reply("\x1b[?" + strconv.Itoa(item) + ";1;0S")
	}
}
