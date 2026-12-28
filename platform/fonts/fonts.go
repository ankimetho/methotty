// Package fonts loads system fonts, resolves per-rune fallbacks and rasterizes
// glyphs for the renderer. It is independent of the window backend.
package fonts

import (
	"embed"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"os"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// JetBrains Mono is bundled under the SIL Open Font License; see assets/OFL.txt.
//
//go:embed assets/JetBrainsMono-Regular.ttf
var jetBrainsMonoRegular []byte

//go:embed assets/JetBrainsMono-Bold.ttf
var jetBrainsMonoBold []byte

//go:embed assets/JetBrainsMono-Italic.ttf
var jetBrainsMonoItalic []byte

//go:embed assets/JetBrainsMono-BoldItalic.ttf
var jetBrainsMonoBoldItalic []byte

//go:embed assets/*.ttf
var bundledFiles embed.FS

var bundledFamilies = []struct {
	name string
	file string
}{
	{"Anonymous Pro", "AnonymousPro.ttf"},
	{"B612 Mono", "B612Mono.ttf"},
	{"Chivo Mono", "ChivoMono.ttf"},
	{"Courier Prime", "CourierPrime.ttf"},
	{"Cutive Mono", "CutiveMono.ttf"},
	{"DM Mono", "DMMono.ttf"},
	{"Fira Code", "FiraCode.ttf"},
	{"Geist Mono", "GeistMono.ttf"},
	{"IBM Plex Mono", "IBMPlexMono.ttf"},
	{"Intel One Mono", "IntelOneMono.ttf"},
	{"JetBrains Mono", "JetBrainsMono-Regular.ttf"},
	{"Lekton", "Lekton.ttf"},
	{"Major Mono Display", "MajorMonoDisplay.ttf"},
	{"Martian Mono", "MartianMono.ttf"},
	{"Noto Sans Mono", "NotoSansMono.ttf"},
	{"Overpass Mono", "OverpassMono.ttf"},
	{"Oxygen Mono", "OxygenMono.ttf"},
	{"Red Hat Mono", "RedHatMono.ttf"},
	{"Roboto Mono", "RobotoMono.ttf"},
	{"Share Tech Mono", "ShareTechMono.ttf"},
	{"Sometype Mono", "SometypeMono.ttf"},
	{"Source Code Pro", "SourceCodePro.ttf"},
	{"Space Mono", "SpaceMono.ttf"},
	{"Spline Sans Mono", "SplineSansMono.ttf"},
	{"VT323", "VT323.ttf"},
	{"Xanh Mono", "XanhMono.ttf"},
}

// Families returns the bundled font family names in menu order.
func Families() []string {
	out := make([]string, len(bundledFamilies))
	for i, family := range bundledFamilies {
		out[i] = family.name
	}
	return out
}

// Style is the font style requested for a cell.
type Style uint8

const (
	Regular Style = iota
	Bold
	Italic
	BoldItalic
)

// Config controls font discovery.
type Config struct {
	// Size is the font size in pixels (72 DPI rasterization).
	Size float64
	// Family selects one of the bundled families returned by Families.
	Family string
	// Primary is an optional path to a preferred monospace font.
	Primary string
	// Extra lists additional fallback font files.
	Extra []string
	// Dirs overrides the font search directories. Empty uses system defaults.
	Dirs []string
}

// Glyph is a rasterized alpha mask plus placement metrics. BearingX and
// BearingY are relative to the cell's left edge and baseline.
type Glyph struct {
	Mask     *image.Alpha
	BearingX int
	BearingY int
	Advance  int
	Width    int
	Height   int
}

type glyphCacheEntry struct {
	glyph Glyph
	ok    bool
}

// Face wraps one parsed font and its opentype face at the configured size.
type Face struct {
	font          *sfnt.Font
	face          font.Face
	style         Style
	syntheticBold bool
	primary       bool
	glyphs        map[rune]glyphCacheEntry
	buf           sfnt.Buffer
	shaping       *shaper
}

// Style returns the face's style.
func (f *Face) Style() Style { return f.style }

// SyntheticBold reports whether the renderer should embolden this face.
func (f *Face) SyntheticBold() bool { return f.syntheticBold }

// Primary reports whether this is one of the primary monospace faces.
func (f *Face) Primary() bool { return f.primary }

// Glyph returns the rasterized glyph for r, caching the result. It returns
// false if the font has no renderable glyph for r.
func (f *Face) Glyph(r rune) (Glyph, bool) {
	if g, ok := f.glyphs[r]; ok {
		return g.glyph, g.ok
	}
	g, ok := f.rasterize(r)
	if len(f.glyphs) >= 4096 {
		clear(f.glyphs)
	}
	f.glyphs[r] = glyphCacheEntry{glyph: g, ok: ok}
	return g, ok
}

func (f *Face) hasGlyph(r rune) bool {
	idx, err := f.font.GlyphIndex(&f.buf, r)
	return err == nil && idx != 0
}

func (f *Face) rasterize(r rune) (Glyph, bool) {
	if !f.hasGlyph(r) {
		return Glyph{}, false
	}
	dr, mask, maskp, adv, ok := f.face.Glyph(fixed.Point26_6{}, r)
	if !ok {
		return Glyph{}, false
	}
	g := Glyph{
		BearingX: dr.Min.X,
		BearingY: dr.Min.Y,
		Advance:  adv.Round(),
		Width:    dr.Dx(),
		Height:   dr.Dy(),
	}
	if g.Width > 0 && g.Height > 0 && mask != nil {
		m := image.NewAlpha(image.Rect(0, 0, g.Width, g.Height))
		draw.Draw(m, m.Bounds(), mask, maskp, draw.Src)
		g.Mask = m
	}
	return g, true
}

// Metrics describes the cell grid derived from the primary font.
type Metrics struct {
	CellW   int
	CellH   int
	Ascent  int
	Descent int
}

type lookupKey struct {
	r     rune
	style Style
}

// FontSet owns the primary faces and the fallback chain.
type FontSet struct {
	size            float64
	primary         [4]*Face
	fallback        []*Face
	metrics         Metrics
	cache           map[lookupKey]*Face
	embeddedPrimary bool
}

// Load builds a FontSet. A primary font is always available: if system fonts
// cannot be found, the embedded Go Mono font is used. Fallback fonts are best
// effort and may be absent on minimal systems.
func Load(cfg Config) (*FontSet, error) {
	if cfg.Size <= 0 {
		cfg.Size = 15
	}
	dirs := cfg.Dirs
	if len(dirs) == 0 {
		dirs = defaultDirs()
	}
	index := discoverFonts(dirs)
	opts := &opentype.FaceOptions{Size: cfg.Size, DPI: 72, Hinting: font.HintingFull}

	fs := &FontSet{
		size:  cfg.Size,
		cache: make(map[lookupKey]*Face),
	}

	primaryPath := cfg.Primary
	if primaryPath == "" && cfg.Family == "" {
		primaryPath = findFirst(index, primaryRegularNames...)
	}
	var base *Face
	if cfg.Family != "" && cfg.Primary == "" {
		for _, family := range bundledFamilies {
			if family.name == cfg.Family {
				data, err := bundledFiles.ReadFile("assets/" + family.file)
				if err != nil {
					return nil, fmt.Errorf("fonts: bundled family %q: %w", cfg.Family, err)
				}
				sf, err := sfnt.Parse(data)
				if err != nil {
					return nil, fmt.Errorf("fonts: bundled family %q: %w", cfg.Family, err)
				}
				face, err := opentype.NewFace(sf, opts)
				if err != nil {
					return nil, fmt.Errorf("fonts: bundled family %q: %w", cfg.Family, err)
				}
				base = newFace(sf, face, Regular, true, data, 0, opts.Size)
				fs.embeddedPrimary = true
				break
			}
		}
		if base == nil {
			return nil, fmt.Errorf("fonts: unknown bundled family %q", cfg.Family)
		}
	}
	if primaryPath != "" {
		if f, err := loadFirstFace(primaryPath, Regular, false, opts); err == nil {
			base = f
		} else if cfg.Primary != "" {
			return nil, fmt.Errorf("fonts: cannot load %q: %w", primaryPath, err)
		}
	}
	if base == nil {
		f, err := loadEmbeddedJetBrains(Regular, opts)
		if err != nil {
			return nil, fmt.Errorf("fonts: embedded JetBrains Mono failed: %w", err)
		}
		base = f
		fs.embeddedPrimary = true
		primaryPath = ""
	}
	base.primary = true
	fs.primary[Regular] = base

	// Load real bold/italic variants when available; otherwise synthesize bold
	// from the regular face. Italic fallback is upright.
	variants := []struct {
		style Style
		names []string
	}{
		{Bold, primaryBoldNames},
		{Italic, primaryItalicNames},
		{BoldItalic, primaryBoldItalicNames},
	}
	for _, v := range variants {
		var face *Face
		if primaryPath != "" {
			if p := findFirst(index, v.names...); p != "" && p != primaryPath {
				if f, err := loadFirstFace(p, v.style, false, opts); err == nil {
					face = f
				}
			}
		}
		if face == nil && fs.embeddedPrimary && (cfg.Family == "" || cfg.Family == "JetBrains Mono") {
			face, _ = loadEmbeddedJetBrains(v.style, opts)
		}
		if face == nil {
			synth := v.style == Bold || v.style == BoldItalic
			face = &Face{
				font:          base.font,
				face:          base.face,
				style:         v.style,
				syntheticBold: synth,
				primary:       true,
				glyphs:        base.glyphs,
				shaping:       base.shaping,
			}
		}
		fs.primary[v.style] = face
	}

	// Build the fallback chain, skipping the primary file and duplicates.
	seen := map[string]bool{}
	if primaryPath != "" {
		if abs, err := cleanAbs(primaryPath); err == nil {
			seen[abs] = true
		}
	}
	addFallback := func(path string) {
		abs, err := cleanAbs(path)
		if err != nil || seen[abs] {
			return
		}
		seen[abs] = true
		f, err := loadFirstFace(abs, Regular, false, opts)
		if err != nil {
			return
		}
		if !f.hasGlyph('A') && !f.hasGlyph('あ') && !f.hasGlyph('中') && !f.hasGlyph('ا') {
			// A font without any representative glyph is unlikely to help.
			if !f.hasGlyph('🙂') && !f.hasGlyph('★') {
				return
			}
		}
		fs.fallback = append(fs.fallback, f)
	}
	for _, p := range cfg.Extra {
		addFallback(p)
	}
	for _, p := range findFallbacks(index) {
		addFallback(p)
	}
	if !fs.embeddedPrimary {
		if f, err := loadEmbeddedMono(Regular, opts); err == nil {
			f.primary = false
			fs.fallback = append(fs.fallback, f)
		}
	}

	fs.computeMetrics()
	return fs, nil
}

func (fs *FontSet) computeMetrics() {
	f := fs.primary[Regular]
	m := f.face.Metrics()
	ascent := m.Ascent.Round()
	descent := m.Descent.Round()
	if ascent <= 0 {
		ascent = int(fs.size)
	}
	if descent <= 0 {
		descent = int(fs.size / 4)
	}
	cellW := 1
	if g, ok := f.Glyph('M'); ok && g.Advance > 0 {
		cellW = g.Advance
	}
	cellH := ascent + descent + 2
	if h := m.Height.Round() + 1; h > cellH {
		cellH = h
	}
	if cellH < 1 {
		cellH = 1
	}
	fs.metrics = Metrics{CellW: cellW, CellH: cellH, Ascent: ascent, Descent: descent}
}

// Metrics returns the cell dimensions for the configured primary font.
func (fs *FontSet) Metrics() Metrics { return fs.metrics }

// Size returns the configured font size in pixels.
func (fs *FontSet) Size() float64 { return fs.size }

// FaceFor resolves the face that should render r in the given style. It
// prefers the primary style face, then the fallback chain. The boolean is
// false only if no font can render the rune.
func (fs *FontSet) FaceFor(r rune, style Style) (*Face, bool) {
	key := lookupKey{r: r, style: style}
	if f, ok := fs.cache[key]; ok {
		return f, f != nil
	}
	var found *Face
	if f := fs.primary[style]; f != nil {
		if _, ok := f.Glyph(r); ok {
			found = f
		}
	}
	if found == nil && style != Regular {
		if f := fs.primary[Regular]; f != nil {
			if _, ok := f.Glyph(r); ok {
				found = f
			}
		}
	}
	if found == nil {
		for _, f := range fs.fallback {
			if _, ok := f.Glyph(r); ok {
				found = f
				break
			}
		}
	}
	if found == nil && r != '?' {
		// Last resort: let the primary render '?' rather than dropping text.
		if f := fs.primary[Regular]; f != nil {
			if _, ok := f.Glyph('?'); ok {
				found = f
			}
		}
	}
	if len(fs.cache) >= 8192 {
		clear(fs.cache)
	}
	fs.cache[key] = found
	return found, found != nil
}

// FallbackCount returns the number of loaded fallback faces.
func (fs *FontSet) FallbackCount() int { return len(fs.fallback) }

// Close releases opentype faces. sfnt font data is owned by Go byte slices.
func (fs *FontSet) Close() {
	closed := map[font.Face]bool{}
	for _, f := range fs.primary {
		if f != nil && f.face != nil && !closed[f.face] {
			_ = f.face.Close()
			closed[f.face] = true
		}
	}
	for _, f := range fs.fallback {
		if f.face != nil && !closed[f.face] {
			_ = f.face.Close()
			closed[f.face] = true
		}
	}
}

func newFace(sf *sfnt.Font, face font.Face, style Style, primary bool, data []byte, index int, size float64) *Face {
	return &Face{
		font: sf, face: face, style: style, primary: primary,
		glyphs:  make(map[rune]glyphCacheEntry),
		shaping: &shaper{data: data, index: index, scale: fixed.Int26_6(size*64 + 0.5)},
	}
}

func loadFirstFace(path string, style Style, primary bool, opts *opentype.FaceOptions) (*Face, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	col, err := sfnt.ParseCollection(data)
	if err != nil {
		return nil, err
	}
	n := col.NumFonts()
	if n == 0 {
		return nil, errors.New("fonts: empty collection")
	}
	var lastErr error
	for i := 0; i < n; i++ {
		sf, err := col.Font(i)
		if err != nil {
			lastErr = err
			continue
		}
		face, err := opentype.NewFace(sf, opts)
		if err != nil {
			lastErr = err
			continue
		}
		return newFace(sf, face, style, primary, data, i, opts.Size), nil
	}
	if lastErr == nil {
		lastErr = errors.New("fonts: no usable face")
	}
	return nil, lastErr
}

func loadEmbeddedJetBrains(style Style, opts *opentype.FaceOptions) (*Face, error) {
	data := jetBrainsMonoRegular
	switch style {
	case Bold:
		data = jetBrainsMonoBold
	case Italic:
		data = jetBrainsMonoItalic
	case BoldItalic:
		data = jetBrainsMonoBoldItalic
	}
	sf, err := sfnt.Parse(data)
	if err != nil {
		return nil, err
	}
	face, err := opentype.NewFace(sf, opts)
	if err != nil {
		return nil, err
	}
	return newFace(sf, face, style, true, data, 0, opts.Size), nil
}

func loadEmbeddedMono(style Style, opts *opentype.FaceOptions) (*Face, error) {
	sf, err := sfnt.Parse(gomono.TTF)
	if err != nil {
		return nil, err
	}
	face, err := opentype.NewFace(sf, opts)
	if err != nil {
		return nil, err
	}
	return newFace(sf, face, style, true, gomono.TTF, 0, opts.Size), nil
}
