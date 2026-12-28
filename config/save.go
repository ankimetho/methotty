package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"methotty/shortcut"
)

// Preferences are the settings that the in-app menu can change.
type Preferences struct {
	Opacity                                float64
	BackgroundOnly, SaveHistory, Ligatures *bool
	Restore                                *bool // nil leaves the session setting untouched
	FontSize                               float64
	FontFamily                             string
	FontPath                               string
	Theme                                  Theme
	Mouse                                  Mouse
	Links                                  Links
	Shortcuts                              shortcut.Map
}

// SaveFont updates only the font settings, preserving other settings and
// comments. It replaces the file atomically so readers never see partial data.
func SaveFont(path string, size float64, family, primary string) error {
	return save(path, size, family, primary, nil)
}

// SavePreferences writes menu settings in one atomic replacement. Shortcuts
// that match the defaults are not added; existing entries for them are
// emptied, which means "default".
func SavePreferences(path string, p Preferences) error {
	if p.Opacity != 0 && !ValidOpacity(p.Opacity) {
		return fmt.Errorf("invalid opacity")
	}
	if p.Theme.Name != "" {
		if err := p.Theme.setName(p.Theme.Name); err != nil {
			return err
		}
	}
	return save(path, p.FontSize, p.FontFamily, p.FontPath, &p)
}

func save(path string, size float64, family, primary string, prefs *Preferences) error {
	if path == "" {
		return fmt.Errorf("no configuration file configured")
	}
	if !validFontSize(size) || strings.ContainsAny(family+primary, "\r\n") {
		return fmt.Errorf("invalid font settings")
	}
	// Replace a symlink's target rather than unlinking the symlink itself.
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		path, err = filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
	}
	mode := os.FileMode(0o600)
	var data []byte
	info, err := os.Stat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", path)
		}
		mode = info.Mode().Perm()
		data, err = os.ReadFile(path)
		if err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".methotty-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	out := updateFont(string(data), size, family, primary)
	if prefs != nil {
		for _, opt := range []struct {
			section, key string
			value        *bool
		}{
			{"window", "background-only", prefs.BackgroundOnly},
			{"font", "ligatures", prefs.Ligatures},
			{"session", "save-history", prefs.SaveHistory},
		} {
			if opt.value != nil {
				out = updateSection(out, opt.section, []entry{{opt.key, "", strconv.FormatBool(*opt.value), -1}})
			}
		}
		if prefs.Opacity != 0 {
			out = updateSection(out, "window", []entry{{"opacity", "", strconv.FormatFloat(prefs.Opacity, 'f', -1, 64), -1}})
		}
		if prefs.Restore != nil {
			out = updateSection(out, "session", []entry{{"restore", "", strconv.FormatBool(*prefs.Restore), -1}})
		}
		// Color overrides are edited in the file only, not by the preset selector.
		if prefs.Theme.Name != "" {
			out = updateSection(out, "theme", []entry{{"name", "theme", prefs.Theme.Name, -1}})
		}
		out = updateSection(out, "mouse", []entry{
			{"buttons", "", prefs.Mouse.Buttons, -1},
			{"shift-override", "", strconv.FormatBool(prefs.Mouse.ShiftOverride), -1},
		})
		// The commands are edited in the file only and left untouched.
		out = updateSection(out, "links", []entry{
			{"open", "", prefs.Links.Open, -1},
			{"underline", "", prefs.Links.Underline, -1},
			{"urls", "", strconv.FormatBool(prefs.Links.URLs), -1},
			{"hyperlinks", "", strconv.FormatBool(prefs.Links.Hyperlinks), -1},
			{"paths", "", strconv.FormatBool(prefs.Links.Paths), -1},
			{"relative-paths", "", strconv.FormatBool(prefs.Links.Relative), -1},
			{"image-preview", "", strconv.FormatBool(prefs.Links.ImagePreview), -1},
		})
		var keys []entry
		for i := range shortcut.Count {
			a := shortcut.Action(i)
			value := ""
			if !prefs.Shortcuts.IsDefault(a) {
				value = shortcut.FormatList(prefs.Shortcuts[a])
			}
			keys = append(keys, entry{a.Name(), "", value, -1})
		}
		out = updateSection(out, "shortcuts", keys)
	}
	if _, err := f.WriteString(out); err != nil {
		return err
	}
	if err := f.Chmod(mode); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

type entry struct {
	key, alias, value string
	last              int
}

func updateFont(data string, size float64, family, primary string) string {
	return updateSection(data, "font", []entry{
		{"size", "font-size", strconv.FormatFloat(size, 'f', -1, 64), -1},
		{"family", "font-family", quoteFontValue(family), -1},
		{"path", "font", quoteFontValue(primary), -1},
	})
}

func updateSection(data, name string, settings []entry) string {
	eol := "\n"
	if strings.Contains(data, "\r\n") {
		eol = "\r\n"
	}
	lines := strings.SplitAfter(data, "\n")
	section := ""
	sectionEnd := -1 // last non-blank line of the (last) matching section
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			if section == name {
				sectionEnd = i
			}
			continue
		}
		if section == name {
			sectionEnd = i
		}
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if key, _, ok := strings.Cut(line, "="); ok {
			key = settingKey(section, key)
			for j := range settings {
				s := &settings[j]
				if key == name+"."+s.key || s.alias != "" && key == s.alias {
					s.last = i // The loader uses the last occurrence of a key.
				}
			}
		}
	}
	var missing strings.Builder
	for _, s := range settings {
		if s.last < 0 {
			if s.value != "" {
				missing.WriteString(s.key + " = " + s.value + eol)
			}
			continue
		}
		line := lines[s.last]
		key, value, _ := strings.Cut(strings.TrimRight(line, "\r\n"), "=")
		ending := line[len(key)+1+len(value):]
		lead := value[:len(value)-len(strings.TrimLeft(value, " \t"))]
		value = value[len(lead):]
		trail := value[len(strings.TrimRight(value, " \t")):]
		lines[s.last] = key + "=" + lead + s.value + trail + ending
	}
	if missing.Len() != 0 && sectionEnd >= 0 {
		if !strings.HasSuffix(lines[sectionEnd], "\n") {
			lines[sectionEnd] += eol
		}
		lines[sectionEnd] += missing.String()
		missing.Reset()
	}
	out := strings.Join(lines, "")
	if missing.Len() != 0 {
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += eol
		}
		if out != "" {
			out += eol
		}
		out += "[" + name + "]" + eol + missing.String()
	}
	return out
}

func quoteFontValue(value string) string {
	if value != strings.TrimSpace(value) || value != unquote(value) {
		return `"` + value + `"`
	}
	return value
}
