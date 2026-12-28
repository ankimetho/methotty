package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestProfiles(t *testing.T) {
	base := filepath.Join(t.TempDir(), "config.ini")
	for _, name := range []string{"", "../other", "/path", ".", "a.ini", "a/b"} {
		if _, err := ProfilePath(base, name); err == nil {
			t.Fatalf("accepted name %q", name)
		}
	}
	if _, err := CreateProfile(base, "Standard"); err != nil {
		t.Fatal(err)
	}
	const data = "# keep\n[window]\nopacity = 0.8\n[session]\nrestore = true\n"
	if err := os.WriteFile(base, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	path, err := CreateProfile(base, "Arbeit-2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = CreateProfile(base, "Standard"); !os.IsExist(err) {
		t.Fatalf("overwrite: %v", err)
	}
	names, err := Profiles(base)
	if err != nil || !slices.Equal(names, []string{"Arbeit-2", "Standard"}) {
		t.Fatalf("profiles %v: %v", names, err)
	}
	cfg, err := Load(path)
	if err != nil || !cfg.Restore || cfg.Opacity != .8 {
		t.Fatalf("profile not copied: %v", err)
	}
	restore := false
	prefs := Preferences{FontSize: 15, Mouse: cfg.Mouse, Links: cfg.Links, Shortcuts: cfg.Shortcuts, Opacity: .65, Restore: &restore}
	if err := SavePreferences(path, prefs); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path)
	if err != nil || cfg.Restore || cfg.Opacity != .65 {
		t.Fatalf("preferences not saved: %v", err)
	}
	if got, err := os.ReadFile(base); err != nil || string(got) != data {
		t.Fatal("base config changed")
	}
}

func TestInvalidSessionOptions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.ini")
	for _, data := range []string{"[window]\nopacity = NaN", "[window]\nopacity = 0.19", "[window]\nopacity = 1.1", "[session]\nrestore = invalid"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Errorf("accepted %q", data)
		}
	}
}
