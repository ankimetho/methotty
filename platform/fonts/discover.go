package fonts

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Primary monospace candidates in priority order. Exact basenames are matched
// case-insensitively against the discovered font index.
var primaryRegularNames = []string{
	"JetBrainsMono-Regular.ttf",
	"DejaVuSansMono.ttf",
	"LiberationMono-Regular.ttf",
	"NotoSansMono-Regular.ttf",
	"Hack-Regular.ttf",
	"UbuntuMono-R.ttf",
	"DejaVuSans.ttf",
	"LiberationSans-Regular.ttf",
}

var primaryBoldNames = []string{
	"JetBrainsMono-Bold.ttf",
	"DejaVuSansMono-Bold.ttf",
	"LiberationMono-Bold.ttf",
	"NotoSansMono-Bold.ttf",
	"Hack-Bold.ttf",
	"UbuntuMono-B.ttf",
}

var primaryItalicNames = []string{
	"JetBrainsMono-Italic.ttf",
	"DejaVuSansMono-Oblique.ttf",
	"LiberationMono-Italic.ttf",
	"NotoSansMono-Italic.ttf",
	"Hack-Italic.ttf",
	"UbuntuMono-RI.ttf",
}

var primaryBoldItalicNames = []string{
	"JetBrainsMono-BoldItalic.ttf",
	"DejaVuSansMono-BoldOblique.ttf",
	"LiberationMono-BoldItalic.ttf",
	"NotoSansMono-BoldItalic.ttf",
	"Hack-BoldItalic.ttf",
	"UbuntuMono-BI.ttf",
}

// Fallback candidates in priority order. Noto script fonts come first so
// non-Latin text uses a purpose-built face before generic symbol fonts.
var fallbackNames = []string{
	// CJK
	"NotoSansCJK-Regular.ttc",
	"NotoSansCJKsc-Regular.otf",
	"NotoSansCJKjp-Regular.otf",
	"NotoSansCJKkr-Regular.otf",
	"NotoSansCJKtc-Regular.otf",
	"NotoSansMonoCJKjp-Regular.otf",
	"NotoSansMonoCJKsc-Regular.otf",
	"DroidSansFallbackFull.ttf",
	"DroidSansFallback.ttf",
	"wqy-zenhei.ttc",
	"wqy-microhei.ttc",
	"uming.ttc",
	"ukai.ttc",
	// Arabic, Hebrew and major Indic/SE-Asian scripts
	"NotoSansArabic-Regular.ttf",
	"NotoSansArabicUI-Regular.ttf",
	"NotoSansHebrew-Regular.ttf",
	"NotoSansDevanagari-Regular.ttf",
	"NotoSansBengali-Regular.ttf",
	"NotoSansTamil-Regular.ttf",
	"NotoSansTelugu-Regular.ttf",
	"NotoSansGujarati-Regular.ttf",
	"NotoSansKannada-Regular.ttf",
	"NotoSansMalayalam-Regular.ttf",
	"NotoSansGurmukhi-Regular.ttf",
	"NotoSansOriya-Regular.ttf",
	"NotoSansSinhala-Regular.ttf",
	"NotoSansKhmer-Regular.ttf",
	"NotoSansLao-Regular.ttf",
	"NotoSansMyanmar-Regular.ttf",
	"NotoSansThai-Regular.ttf",
	"NotoSansGeorgian-Regular.ttf",
	"NotoSansArmenian-Regular.ttf",
	"NotoSansEthiopic-Regular.ttf",
	// Symbols and emoji
	"NotoSansSymbols-Regular.ttf",
	"NotoSansSymbols2-Regular.ttf",
	"NotoSansMath-Regular.ttf",
	"NotoEmoji-Regular.ttf",
	"NotoColorEmoji.ttf",
	"Symbola.ttf",
	// Broad coverage sans faces
	"DejaVuSans.ttf",
	"FreeSerif.ttf",
	"FreeSans.ttf",
	"LiberationSans-Regular.ttf",
	"NotoSans-Regular.ttf",
}

func defaultDirs() []string {
	home, _ := os.UserHomeDir()
	dirs := []string{
		"/usr/share/fonts",
		"/usr/local/share/fonts",
	}
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".local/share/fonts"),
			filepath.Join(home, ".fonts"),
		)
	}
	return dirs
}

// discoverFonts walks the font directories and returns an index of font
// files. Walking metadata is cheap compared to parsing every font, so parsing
// is restricted to the selected candidates in findFirst/findFallbacks.
func discoverFonts(dirs []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(path))
			if ext != ".ttf" && ext != ".otf" && ext != ".ttc" && ext != ".otc" {
				return nil
			}
			if !seen[path] {
				seen[path] = true
				out = append(out, path)
			}
			return nil
		})
	}
	sort.Strings(out)
	return out
}

func baseLower(path string) string {
	return strings.ToLower(filepath.Base(path))
}

func findFirst(index []string, names ...string) string {
	byBase := make(map[string]string, len(index))
	for _, p := range index {
		b := baseLower(p)
		if _, ok := byBase[b]; !ok {
			byBase[b] = p
		}
	}
	for _, n := range names {
		if p, ok := byBase[strings.ToLower(n)]; ok {
			return p
		}
	}
	return ""
}

// findFallbacks returns existing fallback candidates in priority order.
func findFallbacks(index []string) []string {
	byBase := make(map[string]string, len(index))
	for _, p := range index {
		b := baseLower(p)
		if _, ok := byBase[b]; !ok {
			byBase[b] = p
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, n := range fallbackNames {
		if p, ok := byBase[strings.ToLower(n)]; ok && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

func cleanAbs(p string) (string, error) {
	return filepath.Abs(p)
}
