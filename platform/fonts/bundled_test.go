package fonts

import "testing"

func TestBundledFamiliesLoad(t *testing.T) {
	for _, name := range Families() {
		t.Run(name, func(t *testing.T) {
			fs, err := Load(Config{Family: name, Size: 15})
			if err != nil {
				t.Fatal(err)
			}
			defer fs.Close()
			if fs.Metrics().CellW <= 0 || fs.Metrics().CellH <= 0 {
				t.Fatal("invalid metrics")
			}
			face, ok := fs.FaceFor('A', Regular)
			if !ok {
				t.Fatal("missing regular face")
			}
			if _, ok := face.Glyph('A'); !ok {
				t.Fatal("missing A glyph")
			}
		})
	}
}
