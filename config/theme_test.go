package config

import (
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestThemePresets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.ini")
	for name, bg := range map[string]color.RGBA{
		"default": {24, 28, 36, 255}, "dracula": {40, 42, 54, 255},
		"nord": {46, 52, 64, 255}, "gruvbox": {40, 40, 40, 255},
		"solarized": {0, 43, 54, 255}, "catppuccin": {30, 30, 46, 255},
	} {
		if err := os.WriteFile(path, []byte("[theme]\nname = "+strings.ToUpper(name)), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(path)
		if err != nil || cfg.Theme.Name != name || cfg.Theme.Background() != bg {
			t.Errorf("%s: name=%q background=%v err=%v", name, cfg.Theme.Name, cfg.Theme.Background(), err)
		}
	}
}

func TestThemeSaveKeepsColorOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.ini")
	original := "[colors]\r\nfg = '#aAbBcC'\r\nbackground = #000000\r\nansi0 = #123456\r\n" +
		"[theme]\r\n; keep this\r\nselection = #abcdef\r\nName = nord\r\ncolor15 = #010203\r\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Theme.Name = "dracula"
	pal := cfg.Theme.Palette()
	if cfg.Theme.Foreground() != (color.RGBA{170, 187, 204, 255}) || cfg.Theme.Background() != (color.RGBA{0, 0, 0, 255}) ||
		cfg.Theme.Selection() != (color.RGBA{171, 205, 239, 255}) || pal[0] != (color.RGBA{18, 52, 86, 255}) ||
		pal[1] != (color.RGBA{255, 85, 85, 255}) || pal[15] != (color.RGBA{1, 2, 3, 255}) {
		t.Fatalf("wrong custom colors: %+v, palette=%v", cfg.Theme, pal)
	}
	if err := SavePreferences(path, Preferences{Theme: cfg.Theme, FontSize: cfg.FontSize, Mouse: cfg.Mouse, Links: cfg.Links, Shortcuts: cfg.Shortcuts}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(data), strings.Replace(original, "nord", "dracula", 1)) {
		t.Fatalf("changes outside the theme name: %q, err=%v", data, err)
	}
	saved, err := Load(path)
	if err != nil || saved.Theme != cfg.Theme {
		t.Fatalf("reloaded theme = %+v, err=%v", saved.Theme, err)
	}
}

func TestLoadRejectsInvalidSettingsAtSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.ini")
	for _, data := range []string{
		"theme.name = nope", "theme.name =", "theme.fg = #12345", "theme.bg = #12gg56",
		"theme.selection = 123456", "colors.color0 =", "theme.color15 = #12345678",
		"theme.color16 = #000000", "colors.ansi-1 = #000000", "theme.colorX = #123456",
		"font.size = NaN\nfont.size = 14", "scrollback = -1\nscrollback = 10",
		"columns = 0\ncolumns = 80", "rows = 0\nrows = 24", "links.urls = maybe",
	} {
		if err := os.WriteFile(path, []byte("# config\n"+data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), path+":2:") {
			t.Errorf("Load(%q) expected error on line 2, got %v", data, err)
		}
	}
}
