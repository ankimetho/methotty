package config

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestSaveFontPreservesOtherSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.ini")
	original := "; my config\r\nfont-size=11\r\nfont = /tmp/custom.ttf\r\n[FONT]\r\n# keep me\r\nSize\t=\t17\r\n[terminal]\r\nscrollback=700\r\n[shell]\r\nprogram = /bin/zsh"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := SaveFont(path, 19.5, "Fira Code", ""); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "; my config\r\nfont-size=11\r\nfont = \r\n[FONT]\r\n# keep me\r\nSize\t=\t19.5\r\nfamily = Fira Code\r\n[terminal]\r\nscrollback=700\r\n[shell]\r\nprogram = /bin/zsh"
	if string(data) != want {
		t.Fatalf("saved file = %q, want %q", data, want)
	}
	cfg, err := Load(path)
	if err != nil || cfg.FontSize != 19.5 || cfg.FontFamily != "Fira Code" || cfg.FontPath != "" || cfg.Scrollback != 700 || cfg.Shell != "/bin/zsh" {
		t.Fatalf("saved config = %+v, err=%v", cfg, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("saved config mode = %v", info.Mode().Perm())
	}
}

func TestSaveFontCreatesConfigAndClearsFamily(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "config.ini")
	for _, family := range []string{"JetBrains Mono", ""} {
		if err := SaveFont(path, 15, family, " 'custom path' "); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(path)
		if err != nil || cfg.FontFamily != family || cfg.FontPath != " 'custom path' " || cfg.Scrollback != Defaults().Scrollback {
			t.Fatalf("saved config = %+v, err=%v", cfg, err)
		}
	}
	if err := SaveFont(path, math.NaN(), "", ""); err == nil {
		t.Fatal("invalid font size was saved")
	}
}

func TestSaveFontKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "target.ini"), filepath.Join(dir, "config.ini")
	if err := SaveFont(target, 13, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target.ini", link); err != nil {
		t.Fatal(err)
	}
	if err := SaveFont(link, 20, "", ""); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(link); err != nil || got != "target.ini" {
		t.Fatalf("config symlink was replaced: got %q, err=%v", got, err)
	}
	cfg, err := Load(target)
	if err != nil || cfg.FontSize != 20 {
		t.Fatalf("target config = %+v, err=%v", cfg, err)
	}
}
