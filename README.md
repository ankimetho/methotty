<div align="center">

<img src="packaging/methotty.svg" width="96" alt="MethoTTY logo">

# MethoTTY

**A small, native terminal emulator for Linux, written in Go.**

Wayland and X11 · tabs and splits · inline images · PuTTY-style mouse

<img src="docs/screenshot.png" width="800" alt="MethoTTY with three panes: colors and an image on the left, a file list and Go code on the right">

</div>

## Features

- **Tabs and splits** with draggable dividers and a restorable layout
- **PuTTY-style mouse:** selecting copies, right click pastes. xterm style is optional.
- **Clickable links:** URLs, OSC 8 hyperlinks and file paths, including `main.go:12:5`
- **Image preview** when you hover over a file name
- **Inline images:** Sixel, iTerm2 images and a subset of the Kitty graphics protocol
- **Scrollback search**, with regular expressions if you like
- **Six color themes:** default, Dracula, Nord, Gruvbox, Solarized Dark, Catppuccin Mocha
- **Bundled fonts** and optional ligatures
- **Profiles, transparency and SSH connections** right from the settings menu
- **Scriptable** through a private Unix socket

## Quick start

You need Linux with Wayland or X11, Go 1.26.8 or newer and a C compiler.

```sh
# Debian / Ubuntu
sudo apt install build-essential pkg-config libx11-dev libwayland-dev libxkbcommon-dev

git clone https://github.com/ankimetho/methotty.git
cd methotty
make
./methotty
```

To install it:

```sh
make install                # into ~/.local, with menu entry and icon
make deb VERSION=0.2.0      # or as a Debian package in dist/ (needs dpkg-dev)
```

## Key shortcuts

| Shortcut | Action |
| --- | --- |
| `Ctrl+Shift+T` | new tab |
| `Ctrl+Shift+E` / `O` | split side by side / top and bottom |
| `Ctrl+Alt+Arrows` | switch pane |
| `Ctrl+Shift+Z` | maximize pane |
| `Ctrl+Shift+F` | search scrollback |
| `Ctrl+Shift+C` / `V` | copy / paste |
| `Ctrl+Plus` / `Minus` | larger / smaller font |
| `Ctrl+Shift+S` | settings |
| `F1` | show all shortcuts |

You can remap every shortcut in the menu.

## Configuration

Settings live in `~/.config/methotty/config.ini`. Changes to the file apply immediately. Use [`config.example.ini`](config.example.ini) as a template.

```ini
[font]
family = Fira Code
size = 17
ligatures = true

[theme]
name = catppuccin
```

## Documentation

These documents are currently in German.

- [**Manual**](docs/HANDBUCH.md): all options, mouse, links, images, sessions, control socket and known limits
- [Text rendering](render/SHAPING.md): ligatures and text shaping

## Contributing

```sh
make test     # tests
make check    # gofmt, go vet, race detector, coverage
make bench    # benchmarks
```

Bug reports and ideas are welcome as [issues](https://github.com/ankimetho/methotty/issues).

---

MethoTTY is released under the [MIT License](LICENSE). It was formerly called gterm. The bundled fonts are licensed under the SIL Open Font License; the license texts are in [`platform/fonts/assets/`](platform/fonts/assets/).
