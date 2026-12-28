package app

import (
	"os"
	"path/filepath"
	"testing"

	"methotty/config"
	"methotty/platform/fonts"
	"methotty/shortcut"
)

func TestConfigWatch(t *testing.T) {
	w := configWatch{path: filepath.Join(t.TempDir(), "config.ini")}
	unchanged := func() {
		t.Helper()
		if _, ok, err := w.poll(); ok || err != nil {
			t.Fatalf("unexpected change: %v %v", ok, err)
		}
	}
	save := func(data string) {
		t.Helper()
		if err := os.WriteFile(w.path+".tmp", []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(w.path+".tmp", w.path); err != nil {
			t.Fatal(err)
		}
		unchanged()
	}
	unchanged()
	save("[font]\nsize = 18")
	save("[font]\nsize = 19")
	if cfg, ok, err := w.poll(); err != nil || !ok || cfg.FontSize != 19 {
		t.Fatalf("replacement not detected: %v %v %v", cfg.FontSize, ok, err)
	}
	unchanged()
	save("[font]\nsize = invalid")
	if _, ok, err := w.poll(); ok || err == nil {
		t.Fatal("invalid file was not rejected")
	}
	unchanged()
	if err := os.Remove(w.path); err != nil {
		t.Fatal(err)
	}
	unchanged()
	save("[font]\nsize = 21")
	if cfg, ok, err := w.poll(); err != nil || !ok || cfg.FontSize != 21 {
		t.Fatal("did not recover after missing configuration")
	}
}

func TestReloadTransactionalAndOverrides(t *testing.T) {
	a, _ := drawingApp(t)
	a.fontConfig = fonts.Config{Size: 15}
	a.config.Font = a.fontConfig
	a.config.Shell = "/bin/sh"
	a.config.Scrollback = 100
	a.config.Overrides = map[string]bool{"shell": true, "font-size": true}
	cfg := config.Defaults()
	cfg.Theme.Name = "nord"
	cfg.FontSize = 20
	cfg.FontPath = filepath.Join(t.TempDir(), "missing.ttf")
	cfg.Shell = "/bin/bash"
	cfg.Scrollback = 1
	cfg.Mouse.Buttons = config.MouseXterm
	for range 60 {
		a.active().term.Write([]byte("abc\r\n"))
	}
	history := a.active().term.ScrollbackLen()
	if err := a.reload(cfg); err == nil || a.config.Theme.Name == "nord" || a.active().term.ScrollbackLen() != history || history < 2 {
		t.Fatal("invalid font partially applied")
	}
	cfg.FontPath = ""
	if err := a.reload(cfg); err != nil {
		t.Fatal(err)
	}
	if a.config.Shell != "/bin/sh" || a.fontConfig.Size != 15 || a.defaultSize != 15 || a.active().term.ScrollbackLen() != 1 || a.config.Mouse != cfg.Mouse || a.config.Theme != cfg.Theme || len(a.config.Shortcuts[shortcut.Search]) == 0 {
		t.Fatal("wrong settings after reload")
	}
	if got := a.active().renderer.Frame().RGBAAt(1, 1); got != cfg.Theme.Background() {
		t.Fatalf("background %v, want %v", got, cfg.Theme.Background())
	}
}
