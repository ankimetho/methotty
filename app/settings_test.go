package app

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"methotty/config"
	"methotty/platform"
	"methotty/platform/fonts"
	"methotty/shortcut"
)

func TestSettingsKeyboardSaveLogicalFontSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.ini")
	fs, err := fonts.Load(fonts.Config{Size: 30})
	if err != nil {
		t.Fatal(err)
	}
	a := &App{fontConfig: fonts.Config{Size: 15}, fonts: fs, fontScale: 2, config: Config{ConfigPath: path, Shortcuts: shortcut.Defaults()}}
	defer func() { a.fonts.Close() }()
	key := func(k platform.KeyCode) { a.handleKey(platform.Event{Key: k, Pressed: true}) }
	a.handleKey(platform.Event{Rune: 19, Mods: platform.ModCtrl | platform.ModShift, Pressed: true})
	if !a.settings.open {
		t.Fatal("shortcut did not open settings")
	}
	key(platform.KeyRight)
	key(platform.KeyTab)
	key(platform.KeyRight)
	if a.fontConfig.Family == "" || a.fonts.Size() != 32 || a.fontConfig.Size != 16 {
		t.Fatalf("wrong live font: %+v, actual size %v", a.fontConfig, a.fonts.Size())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("live change wrote to disk: %v", err)
	}
	for range settingsSave - settingsSize {
		key(platform.KeyDown)
	}
	key(platform.KeyEnter)
	cfg, err := config.Load(path)
	if err != nil || cfg.FontSize != 16 || cfg.FontFamily != a.fontConfig.Family || a.defaultSize != 16 {
		t.Fatalf("wrong saved preferences: %+v, err=%v", cfg, err)
	}
	key(platform.KeyTab)
	key(platform.KeyEnter)
	if a.settings.open || !a.helpOpen {
		t.Fatal("settings did not open the shortcut overview")
	}
	key(platform.KeyEscape)
	if a.helpOpen {
		t.Fatal("Escape did not close the shortcut overview")
	}
}

func TestSettingsThemePreviewAndSave(t *testing.T) {
	a, _ := drawingApp(t)
	path := filepath.Join(t.TempDir(), "config.ini")
	original := "[colors]\nfg = #123456\n[terminal]\nscrollback = 123\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	a.fontConfig.Size = cfg.FontSize
	a.config = Config{ConfigPath: path, Theme: cfg.Theme, Mouse: cfg.Mouse, Links: cfg.Links, Shortcuts: cfg.Shortcuts}
	a.toggleSettings()
	a.selectSettingsRow(settingsTheme)
	key := func(k platform.KeyCode) { a.handleSettingsKey(platform.Event{Key: k, Pressed: true}) }
	key(platform.KeyLeft)
	if a.config.Theme.Name != "catppuccin" {
		t.Fatalf("theme did not wrap: %q", a.config.Theme.Name)
	}
	key(platform.KeyRight)
	key(platform.KeyEnter)
	want := cfg.Theme
	want.Name = "dracula"
	if a.config.Theme != want || a.settingsRowsFor()[settingsTheme].value != "Dracula" || a.active().renderer.Frame().RGBAAt(0, 0) != want.Background() {
		t.Fatalf("wrong live theme: %+v", a.config.Theme)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != original {
		t.Fatalf("preview changed the file: %q, err=%v", data, err)
	}
	a.selectSettingsRow(settingsSave)
	key(platform.KeyEnter)
	saved, err := config.Load(path)
	if err != nil || saved.Theme != want || saved.Scrollback != cfg.Scrollback || saved.Mouse != cfg.Mouse || saved.Links != cfg.Links {
		t.Fatalf("wrong saved preferences: %+v, err=%v", saved, err)
	}
}

type opacityWindow struct {
	*recordingWindow
	value float64
}

func (w *opacityWindow) SetOpacity(v float64) { w.value = v }

func TestWindowSettingsAndOverrides(t *testing.T) {
	a, win := drawingApp(t)
	w := &opacityWindow{recordingWindow: win}
	a.window = w
	a.fontConfig.Size = 15
	a.config.Font = a.fontConfig
	a.applyOpacity(1)
	a.toggleSettings()
	a.selectSettingsRow(settingsOpacity)
	a.changeSetting(-1)
	if w.value != .95 || a.config.Opacity != .95 {
		t.Fatal("opacity not previewed")
	}
	a.selectSettingsRow(settingsRestore)
	a.changeSetting(1)
	if !a.config.Restore {
		t.Fatal("restore not enabled")
	}
	cfg := config.Defaults()
	cfg.Opacity = .6
	a.config.Overrides = map[string]bool{"restore": true, "opacity": true}
	if err := a.reload(cfg); err != nil || w.value != .95 || !a.config.Restore {
		t.Fatalf("overrides lost: %v", err)
	}
	a.config.Overrides = nil
	if err := a.reload(cfg); err != nil || w.value != .6 || a.config.Restore {
		t.Fatalf("window preferences not reloaded: %v", err)
	}
}

func TestSettingsMouseAndSaveError(t *testing.T) {
	a := &App{frame: image.NewRGBA(image.Rect(0, 0, 600, 370)), fontConfig: fonts.Config{Size: 15}}
	a.toggleSettings()
	click := func(p image.Point) {
		a.handleSettingsMouse(platform.Event{Action: platform.MousePress, Button: 1, X: p.X, Y: p.Y})
	}
	a.selectSettingsRow(settingsSave) // scroll the row into view on small screens
	click(a.settingsLayout().rows[settingsSave].Min)
	if !a.settings.open || !strings.HasPrefix(a.settings.status, "Save failed:") {
		t.Fatalf("saving without a config path did not report an error: %+v", a.settings)
	}
	a.drawSettings()
	click(image.Pt(1, 100))
	if a.settings.open {
		t.Fatal("outside click did not close settings")
	}
}
