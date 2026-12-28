package app

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"strings"
	"time"

	// Formats for the preview.
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"

	xdraw "golang.org/x/image/draw"
)

// Image preview: when the pointer rests on the name of an image file (for
// example in "ls" output), a popup shows the image next to the pointer.
// It relies on the path detection of links.go. Images load in the
// background after a short delay, so moving across a directory listing
// does not decode every file on the way.

const (
	previewDelay    = 250 * time.Millisecond
	previewMaxW     = 320 // logical pixels; multiplied by the output scale
	previewMaxH     = 240
	previewMaxFile  = 64 << 20
	previewMaxPix   = 25_000_000
	previewCacheMax = 32
	previewCacheTTL = 30 * time.Second
)

var previewExtensions = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
	".bmp": true, ".tif": true, ".tiff": true,
}

func isImageFile(path string) bool {
	return previewExtensions[strings.ToLower(filepath.Ext(path))]
}

type preview struct {
	img      *image.RGBA // nil if the file could not be shown
	width    int         // original size
	height   int
	loadedAt time.Time
	lastUsed time.Time
}

type previewResult struct {
	path string
	preview
}

type previewState struct {
	path    string // image under the pointer, "" for none
	since   time.Time
	loading string
	cache   map[string]preview
	results chan previewResult
}

// setPreview changes the image under the pointer and reports whether the
// display changed.
func (a *App) setPreview(path string) bool {
	pv := &a.preview
	if path == pv.path {
		return false
	}
	_, wasShown := a.shownPreview()
	pv.path, pv.since = path, time.Now()
	if cached, ok := pv.cache[path]; ok {
		cached.lastUsed = pv.since
		pv.cache[path] = cached
	}
	_, shown := a.shownPreview()
	return wasShown || shown
}

// shownPreview returns the preview to draw, if any.
func (a *App) shownPreview() (preview, bool) {
	pv := &a.preview
	if pv.path == "" || a.settings.open || a.helpOpen {
		return preview{}, false
	}
	p, ok := pv.cache[pv.path]
	return p, ok && p.img != nil
}

// previewTick starts loading the hovered image once the pointer has rested
// on it long enough.
func (a *App) previewTick(now time.Time) {
	pv := &a.preview
	if pv.path == "" || pv.loading != "" || now.Sub(pv.since) < previewDelay {
		return
	}
	if p, ok := pv.cache[pv.path]; ok && now.Sub(p.loadedAt) < previewCacheTTL {
		return
	}
	if pv.results == nil {
		pv.results = make(chan previewResult, 1)
	}
	path, results, stop := pv.path, pv.results, a.stop
	maxW, maxH := int(previewMaxW*max(1, a.fontScale)), int(previewMaxH*max(1, a.fontScale))
	pv.loading = path
	go func() {
		r := previewResult{path: path, preview: loadPreview(path, maxW, maxH)}
		select {
		case results <- r:
		case <-stop:
		}
	}()
}

func (a *App) handlePreviewResult(r previewResult) {
	pv := &a.preview
	pv.loading = ""
	_, wasShown := a.shownPreview()
	if pv.cache == nil {
		pv.cache = make(map[string]preview)
	}
	if _, exists := pv.cache[r.path]; !exists && len(pv.cache) >= previewCacheMax {
		// A linear scan for a single victim is cheap at 32 entries. Never
		// evict the displayed image for a late result from another path.
		var oldest string
		for path, cached := range pv.cache {
			if path != pv.path && (oldest == "" || cached.lastUsed.Before(pv.cache[oldest].lastUsed)) {
				oldest = path
			}
		}
		delete(pv.cache, oldest)
	}
	r.lastUsed = time.Now()
	pv.cache[r.path] = r.preview
	if r.path == pv.path && (wasShown || r.img != nil) {
		a.redraw()
	}
}

// loadPreview decodes an image file and scales it to fit maxW x maxH. The
// size checks run before decoding, so huge files cannot exhaust memory.
func loadPreview(path string, maxW, maxH int) preview {
	out := preview{loadedAt: time.Now()}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > previewMaxFile {
		return out
	}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > previewMaxPix {
		return out
	}
	if _, err := f.Seek(0, 0); err != nil {
		return out
	}
	src, _, err := image.Decode(f)
	if err != nil {
		return out
	}
	w, h := cfg.Width, cfg.Height
	if w > maxW || h > maxH {
		if w*maxH > h*maxW {
			w, h = maxW, max(1, h*maxW/w)
		} else {
			w, h = max(1, w*maxH/h), maxH
		}
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.BiLinear.Scale(img, img.Bounds(), src, src.Bounds(), draw.Src, nil)
	out.img, out.width, out.height = img, cfg.Width, cfg.Height
	return out
}

// drawPreview paints the popup beside the pointer, flipped to stay inside
// the window.
func (a *App) drawPreview() {
	p, ok := a.shownPreview()
	if !ok {
		return
	}
	const pad, gap, caption = 6, 18, 20
	b := p.img.Bounds()
	w := max(b.Dx(), 160) + 2*pad
	h := b.Dy() + 2*pad + caption
	frame := a.frame.Bounds()
	x, y := a.pointer.X+gap, a.pointer.Y+gap
	if x+w > frame.Max.X {
		x = a.pointer.X - gap - w
	}
	if y+h > frame.Max.Y {
		y = a.pointer.Y - gap - h
	}
	x = max(0, min(x, frame.Max.X-w))
	y = max(0, min(y, frame.Max.Y-h))
	box := image.Rect(x, y, x+w, y+h)
	draw.Draw(a.frame, box, image.NewUniform(color.RGBA{70, 81, 94, 255}), image.Point{}, draw.Src)
	draw.Draw(a.frame, box.Inset(1), image.NewUniform(color.RGBA{35, 41, 51, 255}), image.Point{}, draw.Src)
	origin := image.Pt(x+(w-b.Dx())/2, y+pad)
	draw.Draw(a.frame, image.Rectangle{Min: origin, Max: origin.Add(b.Size())}, p.img, image.Point{}, draw.Over)
	label := fmt.Sprintf("%s  %dx%d", filepath.Base(a.preview.path), p.width, p.height)
	drawUIText(a.frame, label, x+pad, y+h-pad-2, w-2*pad)
}
