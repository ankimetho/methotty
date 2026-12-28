package app

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"methotty/platform"
	"methotty/render"
)

// URL action menu: opened by Ctrl+Shift+click on a link.
// Offers Open, Copy URL, Open in editor, Download and Cancel.

type urlMenu struct {
	open    bool
	target  linkTarget // the link under the pointer when the menu opened
	pointer image.Point
	row     int // selected row
}

const (
	urlMenuOpen = iota
	urlMenuCopy
	urlMenuEditor
	urlMenuDownload
	urlMenuCancel
	urlMenuRows
)

var urlMenuLabels = []string{
	"Open",
	"Copy URL",
	"Open in editor",
	"Download",
	"Cancel",
}

const (
	urlMenuRowHeight = 20
	urlMenuHeader    = 24
	urlMenuFooter    = 16
	urlMenuWidth     = 220
)

func (a *App) openURLMenu(p *pane, pos render.Position, pointer image.Point) {
	link, ok := p.linkAt(pos, a.config.Links)
	if !ok {
		return
	}
	a.urlMenu = urlMenu{open: true, target: link, pointer: pointer, row: 0}
	a.settings.open = false
	a.helpOpen = false
	a.closeSearch()
	a.redraw()
}

func (a *App) closeURLMenu() {
	a.urlMenu.open = false
	a.redraw()
}

// urlMenuVisibleRows returns how many rows fit in the current window.
func (a *App) urlMenuVisibleRows(n int) int {
	bounds := a.frame.Bounds()
	avail := bounds.Max.Y - urlMenuHeader - urlMenuFooter
	return max(1, min(n, avail/urlMenuRowHeight))
}

func (a *App) urlMenuLayout() (panel image.Rectangle, rows []image.Rectangle) {
	bounds := a.frame.Bounds()
	n := urlMenuRows
	visible := a.urlMenuVisibleRows(n)
	w := urlMenuWidth
	// Position near the pointer, flipped to stay inside the window.
	x := a.urlMenu.pointer.X + 8
	y := a.urlMenu.pointer.Y + 8
	if x+w > bounds.Max.X {
		x = a.urlMenu.pointer.X - 8 - w
	}
	if y+urlMenuHeader+visible*urlMenuRowHeight+urlMenuFooter > bounds.Max.Y {
		y = a.urlMenu.pointer.Y - 8 - (urlMenuHeader + visible*urlMenuRowHeight + urlMenuFooter)
	}
	x = max(0, min(x, bounds.Max.X-w))
	y = max(a.decorationHeight()+tabBarHeight, min(y, bounds.Max.Y-urlMenuHeader-urlMenuFooter))
	panel = image.Rect(x, y, x+w, y+urlMenuHeader+visible*urlMenuRowHeight+urlMenuFooter).Intersect(bounds)
	rows = make([]image.Rectangle, n)
	for i := 0; i < n; i++ {
		top := y + urlMenuHeader + i*urlMenuRowHeight
		rows[i] = image.Rect(x, top, x+w, top+urlMenuRowHeight).Intersect(panel)
	}
	return panel, rows
}

func (a *App) drawURLMenu() {
	if !a.urlMenu.open {
		return
	}
	panel, rows := a.urlMenuLayout()
	if panel.Empty() {
		return
	}
	fill := func(rect image.Rectangle, c color.RGBA) {
		draw.Draw(a.frame, rect, image.NewUniform(c), image.Point{}, draw.Src)
	}
	fill(panel, color.RGBA{35, 41, 51, 255})
	draw.Draw(a.frame, panel.Inset(1), image.NewUniform(color.RGBA{70, 81, 94, 255}), image.Point{}, draw.Src)

	link := a.urlMenu.target
	title := link.url
	if link.isPath() {
		title = strings.Join(link.candidates, " ")
	}
	if len(title) > 60 {
		title = title[:57] + "..."
	}
	drawUIText(a.frame, title, panel.Min.X+10, panel.Min.Y+17, panel.Dx()-20)

	for i := 0; i < urlMenuRows; i++ {
		rect := rows[i]
		if rect.Dy() < 13 {
			continue
		}
		if i == a.urlMenu.row {
			fill(rect, color.RGBA{94, 130, 181, 255})
			draw.Draw(a.frame, rect.Inset(1), image.NewUniform(color.RGBA{130, 160, 210, 255}), image.Point{}, draw.Src)
		}
		baseline := rect.Min.Y + (rect.Dy()+7)/2
		drawUIText(a.frame, urlMenuLabels[i], rect.Min.X+10, baseline, rect.Dx()-20)
	}
}

func (a *App) handleURLMenuKey(ev platform.Event) bool {
	if !a.urlMenu.open {
		return false
	}
	switch ev.Key {
	case platform.KeyEscape:
		a.closeURLMenu()
		return true
	case platform.KeyUp:
		a.urlMenu.row = (a.urlMenu.row - 1 + urlMenuRows) % urlMenuRows
		a.redraw()
		return true
	case platform.KeyDown:
		a.urlMenu.row = (a.urlMenu.row + 1) % urlMenuRows
		a.redraw()
		return true
	case platform.KeyEnter:
		a.activateURLMenuRow()
		return true
	}
	return false
}

func (a *App) handleURLMenuMouse(ev platform.Event) bool {
	if !a.urlMenu.open {
		return false
	}
	if ev.Action != platform.MousePress && ev.Action != platform.MouseRelease {
		return false
	}
	_, rows := a.urlMenuLayout()
	pt := image.Pt(ev.X, ev.Y)
	for i, rect := range rows {
		if pt.In(rect) {
			if ev.Action == platform.MousePress {
				a.urlMenu.row = i
				a.redraw()
			} else if i == a.urlMenu.row {
				a.activateURLMenuRow()
			}
			return true
		}
	}
	if ev.Action == platform.MousePress {
		// Click outside closes the menu.
		a.closeURLMenu()
		return true
	}
	return true
}

func (a *App) activateURLMenuRow() {
	link := a.urlMenu.target
	switch a.urlMenu.row {
	case urlMenuOpen:
		if !link.isPath() {
			a.openURL(link.url)
		} else {
			existing, known := a.knownPath(link.candidates)
			switch {
			case known && existing == "":
				// not a file
			case known:
				a.openPath(existing, link.line, link.col)
			default:
				a.checkPaths(link.candidates, &link)
			}
		}
		a.closeURLMenu()
	case urlMenuCopy:
		text := link.url
		if link.isPath() {
			if existing, known := a.knownPath(link.candidates); known && existing != "" {
				text = existing
			} else if len(link.candidates) > 0 {
				text = link.candidates[0]
			}
		}
		a.window.SetClipboard(text, false)
		a.window.SetClipboard(text, true)
		a.closeURLMenu()
	case urlMenuEditor:
		if link.isPath() {
			existing, known := a.knownPath(link.candidates)
			if known && existing != "" {
				a.openPath(existing, link.line, link.col)
			} else if len(link.candidates) > 0 {
				a.checkPaths(link.candidates, &link)
			}
		} else {
			// For URLs, try to open as a file path (file://).
			if path := localFile(link.url); path != "" {
				a.openPath(path, 0, 0)
			}
		}
		a.closeURLMenu()
	case urlMenuDownload:
		if !link.isPath() {
			a.downloadURL(link.url)
		} else {
			existing, known := a.knownPath(link.candidates)
			if known && existing != "" {
				a.downloadFile(existing)
			} else if len(link.candidates) > 0 {
				a.downloadFile(link.candidates[0])
			}
		}
		a.closeURLMenu()
	case urlMenuCancel:
		a.closeURLMenu()
	}
	a.redraw()
}

func (a *App) downloadURL(raw string) {
	target := safeURL(raw)
	if target == "" {
		return
	}
	if strings.HasPrefix(target, "file:") {
		if u, err := url.Parse(target); err == nil {
			a.downloadFile(u.Path)
		}
		return
	}
	// For http/https URLs, attempt a best-effort download to the pane's cwd.
	dir := a.foregroundDir()
	command := fmt.Sprintf("curl -L -s -O %s", shellQuote(target))
	_ = startCommand(expandCommand(command, map[string]string{"url": target, "dir": dir}, target))
}

func (a *App) downloadFile(path string) {
	dir := filepath.Dir(path)
	_ = startCommand([]string{"xdg-open", dir})
}

func (a *App) foregroundDir() string {
	if p := a.active(); p != nil && p.session != nil {
		if cwd, ok := p.session.ForegroundDir(); ok {
			return cwd
		}
	}
	return ""
}

func shellQuote(s string) string {
	return strconv.Quote(s)
}
