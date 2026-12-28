package fonts

import (
	"os"
	"testing"
)

func TestShapeArabicFallback(t *testing.T) {
	const path = "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("DejaVu Sans not installed")
	}
	fs, err := Load(Config{Family: "JetBrains Mono", Size: 18, Dirs: []string{t.TempDir()}, Extra: []string{path}})
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	face, ok := fs.FaceFor('س', Regular)
	if !ok || face.Primary() {
		t.Fatal("expected Arabic fallback face")
	}
	glyphs := face.Shape([]rune("سلام"))
	// DejaVu Sans joins lam-alef. Output order is visual; clusters are
	// logical rune ranges, not byte offsets into the UTF-8 input.
	if len(glyphs) != 3 || glyphs[0].Start != 3 || glyphs[1].Start != 1 || glyphs[1].End != 3 || glyphs[2].Start != 0 {
		t.Fatalf("unexpected Arabic clusters: %+v", glyphs)
	}
	again := face.Shape([]rune("سلام"))
	for i, g := range glyphs {
		if g.Mask == nil || g.Mask != again[i].Mask {
			t.Errorf("missing or uncached mask %d", i)
		}
	}
}
