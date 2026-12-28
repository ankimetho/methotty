# Text rendering

`Renderer.SetLigatures(true)` enables the pure-Go HarfBuzz port in
`github.com/go-text/typesetting`. No system HarfBuzz, FreeType, cgo, or
build tags are required. The default is off. Changing the setting repaints
the entire frame on the next Draw. Fonts are parsed for shaping on first use.

The renderer caches single-cell composites by rune, style and resolved colors
(up to 1,024 entries or 4 MiB of tile pixels). Overhanging and wide glyphs
use ordinary masks. Decorations and combining marks are not baked into tiles.
Shaped runs reuse up to 512 layouts and per-face glyph-ID masks. Caches clear
at their limits; high-cardinality colors or text can reduce hit rates.

## Scope

- OpenType defaults, including contextual substitutions, depend on the font.
  Runs split at whitespace, script, face, style, link, selection, hover,
  block cursor and row boundaries, and after 128 columns. Shaping failures
  revert to per-rune rendering. Text repainted over inline images uses the
  per-cell path.
- Cluster origins snap to the existing grid. Proportional advances do not
  reflow cells; wide outlines can overlap and narrow glyphs may leave gaps.
  Marks use the VT's existing two combining slots. No new emoji, color-font
  or grapheme support is added.
- RTL clusters display in visual order **within a run**. This is not paragraph
  bidi layout. Selection, cursor, copy and hit testing still use terminal
  coordinates; splitting a run can change its visual order or joining forms.

## Benchmark

`go test ./render -run '^$' -bench 'Draw(Text|Shaped)' -benchtime=350ms -count=3`
forces a full 80×24 redraw of repeated colored code with bundled JetBrains
Mono at 15 px. On linux/amd64 (Ryzen AI 7 350), median warm time per frame
was 453 µs before composite caching (241 allocations), 242 µs cached (1),
and 390 µs with shaping enabled (49). These measure CPU drawing only, not
cold font parsing, unique runs, terminal parsing, or window presentation.
