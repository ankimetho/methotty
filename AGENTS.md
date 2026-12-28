# AGENTS.md

MethoTTY: a native Linux terminal emulator in Go (module name `methotty`). `README.md` is in English; the other docs and commit messages are in German. Match that language for user-facing docs and commits.

## Commands

```sh
make build            # go build -o methotty ./cmd/methotty (binary is gitignored)
make test             # go test ./...
make check            # CI gate: gofmt -l (fails on unformatted), go vet, go test -race -cover
make bench            # benchmarks in ./vt and ./app only
make check-package    # staged install + .deb test (needs dpkg-dev, desktop-file-utils, libxml2-utils)
make deb VERSION=0.1.0
./methotty -backend x11|wayland|auto [--debug] [--log-file path] [-config path]
```

- cgo is required: X11 / Wayland / xkbcommon dev headers (`libx11-dev libwayland-dev libxkbcommon-dev pkg-config`) plus a C compiler. Wayland protocol C/H files in `platform/wayland` are generated artifacts committed to the repo; `wl.c`/`wl.h` are the hand-written glue.
- CI (`.github/workflows`) runs `make check build`, `make check-package`, and a headless smoke test: `xvfb-run -a ./methotty -backend x11 -- /bin/sh -c ...`. Use that to test a GUI start without a display.
- Run single package tests with e.g. `go test ./vt -run TestName`.

## Architecture

Layered; dependencies point downward and `vt` knows nothing about rendering or windows.

- `vt/`: VT/ANSI parser (`parser.go`, `params.go`, `utf8.go`), screen/cell model, scrollback with reflow, Sixel (`sixel.go`), kitty graphics (`kitty*.go`), iTerm2 inline images, async image decoding (`image_async.go`), mouse/paste encoding. `Terminal.Write` consumes PTY bytes.
- `pty/`: PTY spawning and per-pane input queue (bounded: 256 jobs, 16 MiB + 64 KiB; excess input is rejected, size logged but never content).
- `render/`: draws a `vt` screen to an `*image.RGBA` with dirty-rect tracking. Glyph tile cache, optional HarfBuzz ligature shaping via pure-Go `go-text/typesetting` (see `render/SHAPING.md`), contrast handling, inline images.
- `platform/`: `Window` interface (`window.go`) and `Event` types. Backends in `platform/x11` and `platform/wayland` (cgo); `platform/fonts` discovers/loads system fonts plus bundled assets.
- `config/`: INI config, profiles, themes, saving. `config.example.ini` is the documented template; keep it and `docs/HANDBUCH.md` in sync when adding options.
- `shortcut/`: remappable key bindings.
- `app/`: ties everything together: tabs/splits (`tabs.go`), sessions (`session.go`), search, links (`links.go`, Ctrl+click open), image preview popup (`preview.go`), settings menu (`settings.go`), mouse (`mouse.go`, PuTTY-style), config hot reload (`reload.go`).
- `cmd/methotty/main.go`: flag parsing; explicit CLI flags override the config file.

### Control flow

`App.Run` (`app/eventloop.go`) is a single `select` loop: OS signals, config-watcher updates, async path/preview results, PTY events (`a.ptyEvents`), 50 ms ticker and window events. All app/UI state is mutated on this loop; background goroutines must deliver results via channels (like `pathResults`, `preview.results`) rather than touching state. PTY output is coalesced into one repaint per loop pass. Shutdown goes through deferred cleanup (saveSession must run before closing PTYs so working directories can still be read).

## Conventions and gotchas

- Standard `gofmt`; `make check` fails on unformatted files. Logging uses `log/slog`.
- Tests sit next to the code (`*_test.go`); `app` tests exercise the App without a real window. Add tests with behavior changes, including `vt` limits (`limit_test.go`) when touching memory bounds.
- Memory/size bounds are a deliberate theme (image storage limits, input queue, scrollback, tile caches); new buffers should have explicit caps.
- Renderer caches clear at their limits; changing settings like ligatures forces a full repaint on next Draw.
- Wide/combining chars: VT supports two combining slots per cell; no grapheme-cluster support (`vt/width*.go`).
- `contrib/gpu-bench` is a standalone experiment (`frame_test.go.txt` is intentionally not compiled); `contrib/methotty-osc7.bash` is a shell snippet reporting cwd via OSC 7.
- New tabs/splits inherit the foreground process's cwd, falling back to OSC 7; explicit `-dir` / `[shell] directory` wins.
- `dist/*.deb` and the `methotty` binary are build outputs; do not commit new ones (deb is ignored via `.gitignore`).
