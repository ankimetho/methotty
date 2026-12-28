package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"methotty/config"
	"methotty/platform"
)

func TestSSHList(t *testing.T) {
	aliases, err := sshAliases(strings.NewReader(`Host beta * !test a? [abc] alpha # ignore
 HostName real.example.org
 Host=beta
 HOST "build" -option
Match host other
 Include more/*.conf
`))
	if err != nil || !slices.Equal(aliases, []string{"alpha", "beta", "build"}) {
		t.Fatalf("aliases=%q err=%v", aliases, err)
	}
	for _, bad := range []string{"", "-v", "a b", "host;date", "\n", "user@foo/bar"} {
		if validDestination(bad) {
			t.Fatalf("accepted %q", bad)
		}
	}
	for _, host := range []string{"work", "alice@example.org", "::1"} {
		if !validDestination(host) {
			t.Fatalf("rejected %q", host)
		}
	}
}

func TestLauncherProfileFromProfile(t *testing.T) {
	base := filepath.Join(t.TempDir(), "config.ini")
	path, err := config.CreateProfile(base, "work")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("[theme]\nname = nord\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a := &App{config: Config{BasePath: base, ConfigPath: path, Profile: "work"}}
	a.toggleSettings()
	a.selectSettingsRow(settingsProfiles)
	a.activateSetting()
	key := func(k platform.KeyCode) { a.handleSettingsKey(platform.Event{Key: k, Pressed: true}) }
	key(platform.KeyEnter)
	a.handleSettingsKey(platform.Event{Text: "copy", Pressed: true})
	key(platform.KeyEnter)
	copied, _ := config.ProfilePath(base, "copy")
	cfg, err := config.Load(copied)
	if err != nil || cfg.Theme.Name != "nord" || a.settingsRowsFor()[a.settings.row].label != "copy" {
		t.Fatalf("%+v %v", a.settings, err)
	}
	key(platform.KeyEscape)
	if a.settings.row != settingsProfiles || a.settings.page != pageMain {
		t.Fatal(a.settings)
	}
}

func TestNewPreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.ini")
	d := config.Defaults()
	a := &App{config: Config{ConfigPath: path, Opacity: .5, Mouse: d.Mouse, Links: d.Links, Shortcuts: d.Shortcuts}}
	a.fontConfig.Size = 15
	a.toggleSettings()
	if len(a.settingsRowsFor()) != settingsRows {
		t.Fatal("menu indices out of sync")
	}
	for _, row := range []int{settingsHistory, settingsBackground, settingsLigatures, settingsSave} {
		a.selectSettingsRow(row)
		a.activateSetting()
	}
	cfg, err := config.Load(path)
	if err != nil || !cfg.Ligatures || !cfg.BackgroundOnly || !cfg.SaveHistory || cfg.Restore {
		t.Fatalf("settings=%+v err=%v", a.settings, err)
	}
}

func TestOnlyDefaultCanvasFades(t *testing.T) {
	a, _ := drawingApp(t)
	p := a.active()
	m := p.renderer.Metrics()
	p.term.Write([]byte("\x1b[2J\x1b[H\x1b[?25lAA\x1b[48;2;24;28;36m \x1b[0m"))
	a.config.Opacity = .5
	a.config.BackgroundOnly = true
	for _, shape := range []bool{false, true} {
		a.config.Ligatures = shape
		a.applyTheme(a.config.Theme)
		a.draw()
		frame := p.renderer.Frame()
		if frame.RGBAAt(0, 0).A != 128 || frame.RGBAAt(4, 4).A != 128 || frame.RGBAAt(4+2*m.CellW, 4).A != 255 {
			t.Fatalf("incorrect canvas/explicit color alpha (shape=%v)", shape)
		}
		var maxAlpha uint8
		for y := 4; y < 4+m.CellH; y++ {
			for x := 4; x < 4+m.CellW; x++ {
				maxAlpha = max(maxAlpha, frame.RGBAAt(x, y).A)
			}
		}
		if maxAlpha < 240 {
			t.Fatalf("faded text alpha %d", maxAlpha)
		}
	}
	a.config.BackgroundOnly = false
	a.applyTheme(a.config.Theme)
	a.draw()
	if p.renderer.Frame().RGBAAt(4, 4).A != 255 {
		t.Fatal("stale translucent tile")
	}
}
