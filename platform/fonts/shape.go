package fonts

import (
	"bytes"
	"image"
	"image/draw"

	textfont "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/harfbuzz"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// PositionedGlyph is relative to the baseline of its cluster. Start and End
// are rune indices, not pixels or bytes. RTL runs return clusters in visual order.
type PositionedGlyph struct {
	Glyph
	Start, End int
	X, Y       int
}

type shaper struct {
	data  []byte
	index int
	scale fixed.Int26_6
	font  *harfbuzz.Font
	buf   *harfbuzz.Buffer
	masks map[sfnt.GlyphIndex]Glyph
	rast  vector.Rasterizer
}

// Parse the same face as x/image, only on the first request for shaping.
func (s *shaper) init() {
	faces, err := textfont.ParseTTC(bytes.NewReader(s.data))
	s.data = nil
	if err != nil || s.index >= len(faces) {
		return
	}
	s.font = harfbuzz.NewFont(faces[s.index])
	s.font.XScale, s.font.YScale = int32(s.scale), int32(s.scale)
	s.buf = harfbuzz.NewBuffer()
	s.masks = make(map[sfnt.GlyphIndex]Glyph)
}

// Shape applies OpenType defaults to a single script and style. A nil result
// requests ordinary per-rune fallback for the entire run.
func (f *Face) Shape(text []rune) []PositionedGlyph {
	s := f.shaping
	if s.data != nil {
		s.init()
	}
	if s.font == nil {
		return nil
	}
	b := s.buf
	b.Clear()
	b.AddRunes(text, 0, len(text))
	b.GuessSegmentProperties()
	b.Shape(s.font, nil)
	out := make([]PositionedGlyph, 0, len(b.Info))
	for i := 0; i < len(b.Info); {
		start, end := b.Info[i].Cluster, len(text)
		j := i + 1
		for j < len(b.Info) && b.Info[j].Cluster == start {
			j++
		}
		if b.Props.Direction == harfbuzz.RightToLeft {
			if i > 0 {
				end = b.Info[i-1].Cluster
			}
		} else if j < len(b.Info) {
			end = b.Info[j].Cluster
		}
		// Reset advances at each cluster: proportional metrics must not
		// move later terminal cells, but mark offsets still need the pen.
		var x, y fixed.Int26_6
		for ; i < j; i++ {
			id := sfnt.GlyphIndex(b.Info[i].Glyph)
			if id == 0 {
				return nil
			}
			g, ok := s.masks[id]
			if !ok {
				g, ok = f.rasterizeID(id)
				if !ok {
					return nil
				}
				if len(s.masks) >= 4096 {
					clear(s.masks)
				}
				s.masks[id] = g
			}
			p := b.Pos[i]
			out = append(out, PositionedGlyph{Glyph: g, Start: start, End: end,
				X: (x + fixed.Int26_6(p.XOffset)).Round(), Y: -(y + fixed.Int26_6(p.YOffset)).Round()})
			x += fixed.Int26_6(p.XAdvance)
			y += fixed.Int26_6(p.YAdvance)
		}
	}
	return out
}

// Substituted glyphs need not have Unicode code points. Rasterize their
// outlines directly, with the same pixel bounds as opentype.Face.Glyph.
func (f *Face) rasterizeID(id sfnt.GlyphIndex) (Glyph, bool) {
	s := f.shaping
	segments, err := f.font.LoadGlyph(&f.buf, id, s.scale, nil)
	if err != nil {
		return Glyph{}, false
	}
	bounds := segments.Bounds()
	x, y := bounds.Min.X.Floor(), bounds.Min.Y.Floor()
	w, h := bounds.Max.X.Ceil()-x, bounds.Max.Y.Ceil()-y
	if w <= 0 || h <= 0 {
		return Glyph{}, true
	}
	g := Glyph{BearingX: x, BearingY: y, Width: w, Height: h, Mask: image.NewAlpha(image.Rect(0, 0, w, h))}
	r := &s.rast
	r.Reset(w, h)
	r.DrawOp = draw.Src
	for _, seg := range segments {
		var p [3]struct{ x, y float32 }
		for i, a := range seg.Args {
			p[i].x = float32(a.X)/64 - float32(x)
			p[i].y = float32(a.Y)/64 - float32(y)
		}
		switch seg.Op {
		case sfnt.SegmentOpMoveTo:
			r.MoveTo(p[0].x, p[0].y)
		case sfnt.SegmentOpLineTo:
			r.LineTo(p[0].x, p[0].y)
		case sfnt.SegmentOpQuadTo:
			r.QuadTo(p[0].x, p[0].y, p[1].x, p[1].y)
		case sfnt.SegmentOpCubeTo:
			r.CubeTo(p[0].x, p[0].y, p[1].x, p[1].y, p[2].x, p[2].y)
		}
	}
	r.Draw(g.Mask, g.Mask.Bounds(), image.Opaque, image.Point{})
	return g, true
}
