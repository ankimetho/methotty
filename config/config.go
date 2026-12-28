// Package config reads MethoTTY's small INI-style configuration file.
package config

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"methotty/shortcut"
)

// Mouse button layouts, named as in PuTTY.
const (
	// MouseCompromise: middle extends the selection, right pastes.
	MouseCompromise = "compromise"
	// MouseXterm: right extends the selection, middle pastes.
	MouseXterm = "xterm"
)

// Mouse holds the mouse behaviour.
type Mouse struct {
	Buttons string
	// ShiftOverride lets Shift+mouse select text even when an application
	// has enabled mouse reporting.
	ShiftOverride bool
}

// How links are opened.
const (
	LinkOpenCtrlClick = "ctrl-click"
	LinkOpenClick     = "click" // a click without dragging
	LinkOpenOff       = "off"
)

// When links are underlined.
const (
	LinkUnderlineHover = "hover"
	LinkUnderlineCtrl  = "ctrl" // while hovering with Ctrl held
	LinkUnderlineNever = "never"
)

// Links holds the link settings.
type Links struct {
	Open       string
	Underline  string
	URLs       bool // http, https, ftp, file, mailto, www.
	Hyperlinks bool // OSC 8 links written by programs
	Paths      bool // absolute and ~/ paths
	Relative   bool // paths relative to the shell's directory
	// ImagePreview shows a popup when the pointer rests on an image file.
	ImagePreview bool
	// FileCommand and URLCommand replace xdg-open. Placeholders: {path},
	// {line}, {col} and {url}. Without a placeholder the target is appended.
	FileCommand string
	URLCommand  string
}

// Config contains startup settings. Command-line flags override these values.
type Config struct {
	Opacity        float64
	BackgroundOnly bool
	SaveHistory    bool
	Ligatures      bool
	Restore        bool
	Theme          Theme
	Mouse          Mouse
	Links          Links
	Shortcuts      shortcut.Map
	FontSize       float64
	FontPath       string
	FontFamily     string
	Scrollback     int
	Dir            string
	Shell          string
	Columns        int
	Rows           int
}

func Defaults() Config {
	return Config{
		Opacity: 1,
		Theme:   Theme{Name: "default"},
		Mouse:   Mouse{Buttons: MouseCompromise, ShiftOverride: true},
		Links: Links{
			Open: LinkOpenCtrlClick, Underline: LinkUnderlineHover,
			URLs: true, Hyperlinks: true, Paths: true, Relative: true, ImagePreview: true,
		},
		Shortcuts: shortcut.Defaults(),
		FontSize:  15, Scrollback: 10000, Columns: 80, Rows: 24,
	}
}

func DefaultPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(AppDir(dir), "config.ini")
}

// AppDir returns MethoTTY's directory below base. Installations from before
// the rename keep using base/gterm until base/methotty exists.
func AppDir(base string) string {
	dir := filepath.Join(base, "methotty")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		return dir
	}
	old := filepath.Join(base, "gterm")
	if info, err := os.Stat(old); err == nil && info.IsDir() {
		return old
	}
	return dir
}

// Load reads path. A missing file is not an error and returns defaults.
func Load(path string) (Config, error) {
	cfg := Defaults()
	if path == "" {
		return cfg, nil
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	defer f.Close()
	section := ""
	scanner := bufio.NewScanner(f)
	for lineNo := 1; scanner.Scan(); lineNo++ {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return cfg, fmt.Errorf("%s:%d: expected key = value", path, lineNo)
		}
		value = unquote(strings.TrimSpace(value))
		if err := set(&cfg, settingKey(section, key), value); err != nil {
			return cfg, fmt.Errorf("%s:%d: %w", path, lineNo, err)
		}
	}
	if err := scanner.Err(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func settingKey(section, key string) string {
	key = strings.ToLower(strings.TrimSpace(key))
	if section != "" {
		return section + "." + key
	}
	return key
}

// ValidOpacity prevents a configuration mistake from hiding the entire window.
func ValidOpacity(v float64) bool { return v >= 0.2 && v <= 1 }

func validFontSize(size float64) bool {
	return !math.IsNaN(size) && size >= 6 && size <= 72
}

func set(cfg *Config, key, value string) error {
	var err error
	if name, ok := strings.CutPrefix(key, "shortcuts."); ok {
		action, ok := shortcut.Lookup(name)
		if !ok {
			return fmt.Errorf("unknown shortcut %q", name)
		}
		if value == "" {
			cfg.Shortcuts[action] = shortcut.Default(action)
			return nil
		}
		list, err := shortcut.ParseList(value)
		if err != nil {
			return err
		}
		for _, b := range list {
			if !b.Usable() {
				return fmt.Errorf("shortcut %s: %s needs Ctrl, Alt or Super", name, b)
			}
		}
		cfg.Shortcuts[action] = list
		return nil
	}
	switch key {
	case "session.save-history":
		cfg.SaveHistory, err = strconv.ParseBool(value)
	case "font.ligatures":
		cfg.Ligatures, err = strconv.ParseBool(value)
	case "window.background-only":
		cfg.BackgroundOnly, err = strconv.ParseBool(value)
	case "session.restore":
		cfg.Restore, err = strconv.ParseBool(value)
	case "window.opacity":
		cfg.Opacity, err = strconv.ParseFloat(value, 64)
		if err == nil && !ValidOpacity(cfg.Opacity) {
			return fmt.Errorf("window.opacity must be between 0.2 and 1")
		}
	case "theme.name", "theme":
		return cfg.Theme.setName(value)
	case "mouse.buttons":
		value = strings.ToLower(value)
		if value != MouseCompromise && value != MouseXterm {
			return fmt.Errorf("mouse.buttons must be %q or %q", MouseCompromise, MouseXterm)
		}
		cfg.Mouse.Buttons = value
	case "mouse.shift-override":
		cfg.Mouse.ShiftOverride, err = strconv.ParseBool(value)
	case "mouse.links":
		// Older single switch; [links] open supersedes it.
		var on bool
		if on, err = strconv.ParseBool(value); err == nil && !on {
			cfg.Links.Open = LinkOpenOff
		}
	case "links.open":
		value = strings.ToLower(value)
		if value != LinkOpenCtrlClick && value != LinkOpenClick && value != LinkOpenOff {
			return fmt.Errorf("links.open must be %q, %q or %q", LinkOpenCtrlClick, LinkOpenClick, LinkOpenOff)
		}
		cfg.Links.Open = value
	case "links.underline":
		value = strings.ToLower(value)
		if value != LinkUnderlineHover && value != LinkUnderlineCtrl && value != LinkUnderlineNever {
			return fmt.Errorf("links.underline must be %q, %q or %q", LinkUnderlineHover, LinkUnderlineCtrl, LinkUnderlineNever)
		}
		cfg.Links.Underline = value
	case "links.urls":
		cfg.Links.URLs, err = strconv.ParseBool(value)
	case "links.hyperlinks":
		cfg.Links.Hyperlinks, err = strconv.ParseBool(value)
	case "links.paths":
		cfg.Links.Paths, err = strconv.ParseBool(value)
	case "links.relative-paths":
		cfg.Links.Relative, err = strconv.ParseBool(value)
	case "links.image-preview":
		cfg.Links.ImagePreview, err = strconv.ParseBool(value)
	case "links.file-command":
		cfg.Links.FileCommand = value
	case "links.url-command":
		cfg.Links.URLCommand = value
	case "browser.local-profile", "browser.compact":
		// Settings of the removed browser integration; ignored so that
		// existing configuration files keep loading.
	case "font.size", "font-size":
		cfg.FontSize, err = strconv.ParseFloat(value, 64)
		if err == nil && !validFontSize(cfg.FontSize) {
			return fmt.Errorf("font.size must be between 6 and 72")
		}
	case "font.path", "font":
		cfg.FontPath = value
	case "font.family", "font-family":
		cfg.FontFamily = value
	case "terminal.scrollback", "scrollback":
		cfg.Scrollback, err = strconv.Atoi(value)
		if err == nil && cfg.Scrollback < 0 {
			return fmt.Errorf("scrollback must be >= 0")
		}
	case "terminal.columns", "columns":
		cfg.Columns, err = strconv.Atoi(value)
		if err == nil && cfg.Columns < 1 {
			return fmt.Errorf("columns must be positive")
		}
	case "terminal.rows", "rows":
		cfg.Rows, err = strconv.Atoi(value)
		if err == nil && cfg.Rows < 1 {
			return fmt.Errorf("rows must be positive")
		}
	case "shell.directory", "dir", "directory":
		cfg.Dir = value
	case "shell.program", "shell":
		cfg.Shell = value
	default:
		if strings.HasPrefix(key, "theme.") || strings.HasPrefix(key, "colors.") {
			return cfg.Theme.setColor(key, value)
		}
		return fmt.Errorf("unknown setting %q", key)
	}
	if err != nil {
		return fmt.Errorf("invalid value for %s: %w", key, err)
	}
	return nil
}

func unquote(value string) string {
	if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'')) {
		return value[1 : len(value)-1]
	}
	return value
}
