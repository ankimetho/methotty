package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.ini")
	data := "[font]\nsize = 17\nfamily = \"Fira Code\"\n[terminal]\ncolumns = 100\nrows = 30\nscrollback = 5000\n[shell]\nprogram = /bin/sh\ndirectory = /tmp\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FontSize != 17 || cfg.FontFamily != "Fira Code" || cfg.Columns != 100 || cfg.Rows != 30 || cfg.Scrollback != 5000 || cfg.Shell != "/bin/sh" || cfg.Dir != "/tmp" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestMissingFileUsesDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "missing.ini"))
	if err != nil || !reflect.DeepEqual(cfg, Defaults()) {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
}

func TestInvalidSetting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.ini")
	_ = os.WriteFile(path, []byte("[font]\nsize = nope\n"), 0o600)
	if _, err := Load(path); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestAppDirFallsBackToOldName(t *testing.T) {
	base := t.TempDir()
	current, old := filepath.Join(base, "methotty"), filepath.Join(base, "gterm")
	check := func(want string) {
		t.Helper()
		if got := AppDir(base); got != want {
			t.Fatalf("AppDir = %q, want %q", got, want)
		}
	}
	check(current)
	if err := os.Mkdir(old, 0o700); err != nil {
		t.Fatal(err)
	}
	check(old)
	if err := os.Mkdir(current, 0o700); err != nil {
		t.Fatal(err)
	}
	check(current)
}
