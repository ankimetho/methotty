package app

import (
	"log/slog"
	"os"
	"time"

	"methotty/config"
	"methotty/render"
)

// Watch the path, not an open descriptor: editors often replace files by rename.
// Two matching observations debounce in-place saves. Check again after parsing
// so that a concurrent replacement or deletion cannot commit an obsolete read.
type configWatch struct {
	path    string
	seen    os.FileInfo
	pending bool
}

func sameFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (w *configWatch) poll() (config.Config, bool, error) {
	var zero config.Config
	info, err := os.Stat(w.path)
	if err != nil || !info.Mode().IsRegular() {
		w.seen = nil
		w.pending = false
		if os.IsNotExist(err) {
			err = nil
		}
		return zero, false, err
	}
	if !sameFile(w.seen, info) {
		w.seen, w.pending = info, true
		return zero, false, nil
	}
	if !w.pending {
		return zero, false, nil
	}
	cfg, err := config.Load(w.path)
	after, _ := os.Stat(w.path)
	if !sameFile(info, after) {
		return zero, false, nil
	}
	w.pending = false
	return cfg, err == nil, err
}

func watchConfig(path string, stop <-chan struct{}) <-chan config.Config {
	if path == "" {
		return nil
	}
	initial, _ := os.Stat(path)
	w := configWatch{path: path, seen: initial}
	updates := make(chan config.Config)
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		lastError := ""
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				cfg, changed, err := w.poll()
				if err != nil {
					if err.Error() != lastError {
						slog.Warn("config reload failed", "error", err)
					}
					lastError = err.Error()
					continue
				}
				lastError = ""
				if changed {
					select {
					case updates <- cfg:
					case <-stop:
						return
					}
				}
			}
		}
	}()
	return updates
}

func (a *App) applyOpacity(opacity float64) {
	if !config.ValidOpacity(opacity) {
		opacity = 1
	}
	a.config.Opacity = opacity
	if w, ok := a.window.(interface{ SetBackgroundOpacity(bool) }); ok {
		w.SetBackgroundOpacity(a.config.BackgroundOnly)
	}
	if w, ok := a.window.(interface{ SetOpacity(float64) }); ok {
		w.SetOpacity(opacity)
	}
}

func (a *App) configureRenderer(r *render.Renderer) {
	r.SetTheme(a.config.Theme)
	r.SetLigatures(a.config.Ligatures)
	if a.config.BackgroundOnly && config.ValidOpacity(a.config.Opacity) {
		r.SetBackgroundAlpha(uint8(a.config.Opacity*255 + .5))
	}
}

func (a *App) applyTheme(theme config.Theme) {
	a.config.Theme = theme
	a.partialPane = nil
	for _, tb := range a.tabs {
		var panes []*pane
		leaves(tb.root, &panes)
		for _, p := range panes {
			a.configureRenderer(p.renderer)
		}
	}
}

// Run on the event loop. Loading fonts is the only fallible step; do it
// before committing settings or trimming history in any pane.
func (a *App) reload(cfg config.Config) error {
	fixed := a.config.Overrides
	font := a.config.Font
	if !fixed["font-size"] {
		font.Size = cfg.FontSize
	}
	if !fixed["font-family"] {
		font.Family = cfg.FontFamily
	}
	if !fixed["font"] {
		font.Primary = cfg.FontPath
	}
	if err := a.applyFont(font); err != nil {
		return err
	}
	a.config.Font, a.defaultSize = font, font.Size
	if !fixed["dir"] {
		a.config.Dir = cfg.Dir
	}
	if !fixed["shell"] {
		a.config.Shell = cfg.Shell
	}
	a.config.Shortcuts, a.config.Mouse, a.config.Links = cfg.Shortcuts, cfg.Mouse, cfg.Links
	if !fixed["restore"] {
		a.config.Restore = cfg.Restore
	}
	a.config.SaveHistory, a.config.BackgroundOnly, a.config.Ligatures = cfg.SaveHistory, cfg.BackgroundOnly, cfg.Ligatures
	opacity := cfg.Opacity
	if fixed["opacity"] {
		opacity = a.config.Opacity
	}
	a.applyOpacity(opacity)
	a.applyTheme(cfg.Theme)
	if !fixed["scrollback"] && a.config.Scrollback != cfg.Scrollback {
		a.config.Scrollback = cfg.Scrollback
		for _, tb := range a.tabs {
			var panes []*pane
			leaves(tb.root, &panes)
			for _, p := range panes {
				before := p.term.DroppedLines()
				p.term.SetScrollbackLimit(cfg.Scrollback)
				p.shiftSelection(int(p.term.DroppedLines() - before))
				if a.search.open {
					a.searchOutput(p)
				}
			}
		}
	}
	if a.hoverPane != nil {
		a.hoverPane.hover = render.Selection{}
		a.hoverPane = nil
	}
	a.setPreview("")
	if a.settings.open {
		a.settings.status = "Configuration reloaded"
	}
	a.redraw()
	return nil
}
