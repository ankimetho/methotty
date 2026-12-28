package app

import (
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"methotty/platform"
	"methotty/render"
)

func (a *App) Run() error {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	defer close(a.stop)
	defer func() { a.fonts.Close() }()
	defer a.window.Close()
	defer a.closeAll()
	defer a.saveSession() // read local working directories before closing PTYs
	// Leave through the deferred cleanup on signals too; otherwise shells
	// would be orphaned.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	updates := watchConfig(a.config.ConfigPath, a.stop)
	defer a.control.close()
	var controlJobs chan controlJob // nil without a socket: never ready
	if a.control != nil {
		controlJobs = a.control.jobs
	}
	for {
		select {
		case <-signals:
			return nil
		case cfg := <-updates:
			if err := a.reload(cfg); err != nil {
				slog.Warn("config reload failed", "error", err)
			} else {
				slog.Debug("configuration reloaded", "path", a.config.ConfigPath)
			}
		case r := <-a.pathResults:
			a.handlePathResult(r)
		case r := <-a.preview.results:
			a.handlePreviewResult(r)
		case job := <-controlJobs:
			a.handleControl(job)
		case ev := <-a.ptyEvents:
			// Coalesce queued output into one repaint: a full-window upload per
			// chunk makes floods needlessly expensive for MethoTTY and the X server.
			redraw := false
			var searched *pane
			for n := 0; ; n++ {
				if ev.done {
					a.closePane(ev.pane)
					if len(a.tabs) == 0 {
						return nil
					}
				} else if !ev.pane.closed {
					p := ev.pane
					dropped := p.term.DroppedLines()
					if ev.imageReady {
						p.term.ApplyPendingImages()
					} else {
						p.term.Write(ev.data)
					}
					p.hover = render.Selection{}
					if p == a.hoverPane && a.setPreview("") {
						redraw = true
					}
					p.shiftSelection(int(p.term.DroppedLines() - dropped))
					if a.containsPane(p) {
						if p == a.active() {
							a.cursorOn = true
							if a.search.open {
								searched = p
							}
						}
						redraw = true
					}
				}
				more := false
				if n < 32 {
					select {
					case ev = <-a.ptyEvents:
						more = true
					default:
					}
				}
				if !more {
					break
				}
			}
			if searched != nil && a.search.open {
				a.searchOutput(searched)
			}
			if redraw || a.tabTitleChanged {
				a.tabTitleChanged = false
				a.drawChanges()
			}
		case ev, ok := <-a.window.Events():
			if !ok || a.handleWindowEvent(ev, a.window.Events()) || len(a.tabs) == 0 {
				return nil
			}
		case now := <-ticker.C:
			a.previewTick(now)
			if width, height := a.window.Size(); a.frame != nil && width > 0 && height > 0 && (a.frame.Bounds().Dx() != width || a.frame.Bounds().Dy() != height) {
				a.handleEvent(platform.Event{Type: platform.EventResize, Width: width, Height: height})
			}
			if p := a.active(); p != nil && p.term != nil && p.term.CursorBlink() && a.focused && now.Sub(a.lastBlink) >= 500*time.Millisecond {
				a.lastBlink = now
				a.cursorOn = !a.cursorOn
				_, _, visible, _ := p.term.Cursor()
				if visible {
					a.drawChanges()
				}
			}
		}
	}
}
