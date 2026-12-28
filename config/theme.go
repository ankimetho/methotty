package config

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
)

// Theme keeps the base name separate from INI overrides, so changing the
// preset (or reading it after the colors) doesn't discard custom colors.
// The zero value uses MethoTTY's original colors.
type Theme struct {
	Name              string
	fg, bg, selection color.RGBA
	palette           [16]color.RGBA
}

type themePreset struct {
	name              string
	fg, bg, selection uint32
	palette           [16]uint32
}

var themePresets = [...]themePreset{
	{"default", 0xd8dee9, 0x181c24, 0x44556e, [16]uint32{
		0x282c34, 0xcd5555, 0x69be78, 0xdcb45a, 0x5a8cdc, 0xb478c8, 0x50bec8, 0xd2d6dc,
		0x646c78, 0xeb6e6e, 0x82d78c, 0xf0cd6e, 0x73a5f0, 0xcd91e1, 0x64d7e1, 0xf5f5f5,
	}},
	{"dracula", 0xf8f8f2, 0x282a36, 0x44475a, [16]uint32{
		0x21222c, 0xff5555, 0x50fa7b, 0xf1fa8c, 0xbd93f9, 0xff79c6, 0x8be9fd, 0xf8f8f2,
		0x6272a4, 0xff6e6e, 0x69ff94, 0xffffa5, 0xd6acff, 0xff92df, 0xa4ffff, 0xffffff,
	}},
	{"nord", 0xd8dee9, 0x2e3440, 0x434c5e, [16]uint32{
		0x3b4252, 0xbf616a, 0xa3be8c, 0xebcb8b, 0x81a1c1, 0xb48ead, 0x88c0d0, 0xe5e9f0,
		0x4c566a, 0xbf616a, 0xa3be8c, 0xebcb8b, 0x81a1c1, 0xb48ead, 0x8fbcbb, 0xeceff4,
	}},
	{"gruvbox", 0xebdbb2, 0x282828, 0x504945, [16]uint32{
		0x282828, 0xcc241d, 0x98971a, 0xd79921, 0x458588, 0xb16286, 0x689d6a, 0xa89984,
		0x928374, 0xfb4934, 0xb8bb26, 0xfabd2f, 0x83a598, 0xd3869b, 0x8ec07c, 0xebdbb2,
	}},
	{"solarized", 0x839496, 0x002b36, 0x073642, [16]uint32{
		0x073642, 0xdc322f, 0x859900, 0xb58900, 0x268bd2, 0xd33682, 0x2aa198, 0xeee8d5,
		0x002b36, 0xcb4b16, 0x586e75, 0x657b83, 0x839496, 0x6c71c4, 0x93a1a1, 0xfdf6e3,
	}},
	{"catppuccin", 0xcdd6f4, 0x1e1e2e, 0x45475a, [16]uint32{
		0x45475a, 0xf38ba8, 0xa6e3a1, 0xf9e2af, 0x89b4fa, 0xf5c2e7, 0x94e2d5, 0xbac2de,
		0x585b70, 0xf38ba8, 0xa6e3a1, 0xf9e2af, 0x89b4fa, 0xf5c2e7, 0x94e2d5, 0xa6adc8,
	}},
}

// ThemeNames returns the built-in presets in menu order.
func ThemeNames() []string {
	names := make([]string, len(themePresets))
	for i := range themePresets {
		names[i] = themePresets[i].name
	}
	return names
}

func lookupTheme(name string) *themePreset {
	for i := range themePresets {
		if strings.EqualFold(name, themePresets[i].name) {
			return &themePresets[i]
		}
	}
	return nil
}

func (t Theme) preset() *themePreset {
	if p := lookupTheme(t.Name); p != nil {
		return p
	}
	return &themePresets[0]
}

func opaqueRGB(rgb uint32) color.RGBA {
	return color.RGBA{uint8(rgb >> 16), uint8(rgb >> 8), uint8(rgb), 255}
}

func themeColor(override color.RGBA, base uint32) color.RGBA {
	if override.A != 0 {
		return override
	}
	return opaqueRGB(base)
}

func (t Theme) Foreground() color.RGBA { return themeColor(t.fg, t.preset().fg) }
func (t Theme) Background() color.RGBA { return themeColor(t.bg, t.preset().bg) }
func (t Theme) Selection() color.RGBA  { return themeColor(t.selection, t.preset().selection) }

// Palette returns the normal and bright ANSI colors, in index order.
func (t Theme) Palette() [16]color.RGBA {
	p := t.preset()
	for i, base := range p.palette {
		t.palette[i] = themeColor(t.palette[i], base)
	}
	return t.palette
}

func (t *Theme) setName(value string) error {
	p := lookupTheme(value)
	if p == nil {
		return fmt.Errorf("unknown theme %q", value)
	}
	t.Name = p.name
	return nil
}

func (t *Theme) setColor(key, value string) error {
	_, name, _ := strings.Cut(key, ".")
	var dst *color.RGBA
	switch name {
	case "fg", "foreground":
		dst = &t.fg
	case "bg", "background":
		dst = &t.bg
	case "selection":
		dst = &t.selection
	default:
		index, ok := strings.CutPrefix(name, "color")
		if !ok {
			index, ok = strings.CutPrefix(name, "ansi")
		}
		i, err := strconv.Atoi(index)
		if !ok || err != nil || i < 0 || i >= len(t.palette) || index != strconv.Itoa(i) {
			return fmt.Errorf("unknown setting %q", key)
		}
		dst = &t.palette[i]
	}
	hex, ok := strings.CutPrefix(value, "#")
	rgb, err := strconv.ParseUint(hex, 16, 24)
	if !ok || len(hex) != 6 || err != nil {
		return fmt.Errorf("%s must be a #RRGGBB color", key)
	}
	*dst = opaqueRGB(uint32(rgb))
	return nil
}
