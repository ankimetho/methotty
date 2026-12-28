package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"runtime/debug"

	"methotty/app"
	configfile "methotty/config"
	"methotty/platform"
	"methotty/platform/fonts"
	"methotty/platform/wayland"
	"methotty/platform/x11"
)

func main() {
	version := flag.Bool("version", false, "show build version and exit")
	verbose := flag.Bool("debug", false, "log startup information to stderr")
	logPath := flag.String("log-file", "", "append diagnostics to a file instead of stderr")
	configPath := flag.String("config", configfile.DefaultPath(), "configuration file (INI)")
	profile := flag.String("profile", "", "load a named profile instead of the base INI")
	createProfile := flag.String("create-profile", "", "copy the base INI to a new named profile and exit")
	listProfiles := flag.Bool("list-profiles", false, "list named profiles and exit")
	restore := flag.Bool("restore", false, "restore and save tab layouts (no explicit command)")
	opacity := flag.Float64("opacity", 1, "window opacity (0.2 to 1)")
	backend := flag.String("backend", "auto", "window backend: auto, x11, wayland")
	fontSize := flag.Float64("font-size", 15, "font size in pixels")
	fontPath := flag.String("font", "", "path to a monospace TrueType/OpenType font")
	fontFamily := flag.String("font-family", "", "bundled font family name")
	scrollback := flag.Int("scrollback", 10000, "maximum scrollback lines")
	dir := flag.String("dir", "", "initial working directory")
	shell := flag.String("shell", "", "shell to run (default: $SHELL)")
	columns := flag.Int("columns", 80, "initial terminal columns")
	rows := flag.Int("rows", 24, "initial terminal rows")
	flag.Parse()
	if *version {
		fmt.Println("methotty", buildVersion())
		return
	}
	if *listProfiles && (*createProfile != "" || *profile != "") || *createProfile != "" && *profile != "" {
		fatal(fmt.Errorf("choose only one profile operation"))
	}
	if *listProfiles {
		names, err := configfile.Profiles(*configPath)
		if err != nil {
			fatal(err)
		}
		for _, name := range names {
			fmt.Println(name)
		}
		return
	}
	if *createProfile != "" {
		path, err := configfile.CreateProfile(*configPath, *createProfile)
		if err != nil {
			fatal(err)
		}
		fmt.Println(path)
		return
	}
	basePath := *configPath
	if *profile != "" {
		path, err := configfile.ProfilePath(*configPath, *profile)
		if err != nil {
			fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			fatal(err)
		}
		if !info.Mode().IsRegular() {
			fatal(fmt.Errorf("not a regular profile: %s", path))
		}
		*configPath = path
	}
	output := os.Stderr
	if *logPath != "" {
		f, err := os.OpenFile(*logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			fatal(err)
		}
		defer f.Close()
		output = f
	}
	level := slog.LevelWarn
	if *verbose {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(output, &slog.HandlerOptions{Level: level})))

	fileCfg, err := configfile.Load(*configPath)
	if err != nil {
		fatal(err)
	}
	set := make(map[string]bool)
	flag.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if !set["restore"] {
		*restore = fileCfg.Restore
	}
	if !set["opacity"] {
		*opacity = fileCfg.Opacity
	}
	if !configfile.ValidOpacity(*opacity) {
		fatal(fmt.Errorf("opacity must be between 0.2 and 1"))
	}
	if !set["font-size"] {
		*fontSize = fileCfg.FontSize
	}
	if !set["font"] {
		*fontPath = fileCfg.FontPath
	}
	if !set["font-family"] {
		*fontFamily = fileCfg.FontFamily
	}
	if !set["scrollback"] {
		*scrollback = fileCfg.Scrollback
	}
	if !set["dir"] {
		*dir = fileCfg.Dir
	}
	if !set["shell"] {
		*shell = fileCfg.Shell
	}
	if !set["columns"] {
		*columns = fileCfg.Columns
	}
	if !set["rows"] {
		*rows = fileCfg.Rows
	}

	fontCfg := fonts.Config{Size: *fontSize, Primary: *fontPath, Family: *fontFamily}
	fs, err := fonts.Load(fontCfg)
	if err != nil {
		fatal(err)
	}
	m := fs.Metrics()
	win, err := openBackend(*backend, *columns*m.CellW+8, *rows*m.CellH+8+28)
	if err != nil {
		fs.Close()
		fatal(err)
	}
	slog.Debug("window opened", "backend", fmt.Sprintf("%T", win), "cols", *columns, "rows", *rows, "cellWidth", m.CellW, "cellHeight", m.CellH)
	cfg := app.Config{
		BasePath: basePath, BackgroundOnly: fileCfg.BackgroundOnly, SaveHistory: fileCfg.SaveHistory, Ligatures: fileCfg.Ligatures,
		Profile: *profile, Restore: *restore, Opacity: *opacity, ExplicitCommand: flag.NArg() > 0,
		Theme: fileCfg.Theme, Mouse: fileCfg.Mouse, Links: fileCfg.Links, Shortcuts: fileCfg.Shortcuts,
		Shell: *shell, Dir: *dir, Scrollback: *scrollback, Font: fontCfg, ConfigPath: *configPath, Overrides: set,
	}
	if flag.NArg() > 0 {
		set["shell"] = true
		cfg.Shell = flag.Arg(0)
		cfg.Args = flag.Args()[1:]
	}
	a, err := app.New(win, fs, cfg)
	if err != nil {
		win.Close()
		fs.Close()
		fatal(err)
	}
	if err := a.Run(); err != nil {
		fatal(err)
	}
}

func openBackend(backend string, width, height int) (platform.Window, error) {
	switch backend {
	case "x11":
		return x11.Open("MethoTTY", width, height)
	case "wayland":
		return wayland.Open("MethoTTY", width, height+32)
	case "auto":
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			if win, err := wayland.Open("MethoTTY", width, height+32); err == nil {
				return win, nil
			}
		}
		return x11.Open("MethoTTY", width, height)
	default:
		return nil, fmt.Errorf("unknown backend %q", backend)
	}
}

func buildVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		if info.Main.Version != "" && info.Main.Version != "(devel)" {
			return info.Main.Version
		}
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				return setting.Value
			}
		}
	}
	return "(devel)"
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "methotty:", err)
	os.Exit(1)
}
