package app

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"log/slog"

	"methotty/config"
	"methotty/platform/fonts"
	"methotty/shortcut"
)

func (a *App) drawTitleBar() {
	h := a.decorationHeight()
	if h == 0 {
		return
	}
	w := a.frame.Bounds().Dx()
	draw.Draw(a.frame, image.Rect(0, 0, w, h), image.NewUniform(color.RGBA{30, 35, 44, 255}), image.Point{}, draw.Src)
	a.drawBarText("MethoTTY", 12, 22, w-150)
	a.drawBarText("—", w-126, 22, 32)
	a.drawBarText("□", w-82, 22, 32)
	a.drawBarText("×", w-38, 22, 32)
}

func (a *App) drawTabBar() {
	bounds := a.frame.Bounds()
	top := a.decorationHeight()
	bar := image.Rect(0, top, bounds.Dx(), top+tabBarHeight)
	draw.Draw(a.frame, bar, image.NewUniform(color.RGBA{30, 35, 44, 255}), image.Point{}, draw.Src)
	if in := &a.tabInput; in.edit != nil {
		drawUIText(a.frame, "Rename:", 8, top+18, 56)
		text := []rune(in.text + "|")
		cells := max(1, (bounds.Dx()-80)/a.fonts.Metrics().CellW)
		if in.replace {
			draw.Draw(a.frame, image.Rect(68, top+2, min(bounds.Dx(), 72+len(text)*a.fonts.Metrics().CellW), top+26), image.NewUniform(color.RGBA{56, 86, 128, 255}), image.Point{}, draw.Src)
		}
		a.drawBarText(string(text[max(0, len(text)-cells):]), 72, top+20, bounds.Dx()-76)
		return
	}
	button := a.settingsButtonRect()
	width := a.tabWidth()
	for i, tb := range a.tabs {
		x0 := i * width
		x1 := min(x0+width-2, button.Min.X)
		if x0 >= x1 {
			break
		}
		bg := color.RGBA{43, 50, 61, 255}
		if i == a.activeTab {
			bg = color.RGBA{24, 28, 36, 255}
		}
		draw.Draw(a.frame, image.Rect(x0, top, x1, top+tabBarHeight), image.NewUniform(bg), image.Point{}, draw.Src)
		title := "shell"
		if tb.active != nil && tb.active.title() != "" {
			title = tb.active.title()
		}
		if tb.name != "" {
			title = tb.name
		}
		if tb.maximized {
			title = "[+] " + title
		}
		a.drawBarText(fmt.Sprintf("%d  %s", i+1, title), x0+8, top+20, x1-x0-38)
		if x1-x0 >= 24 {
			a.drawBarText("×", x1-20, top+20, 14)
		}
	}
	if !button.Empty() {
		draw.Draw(a.frame, button, image.NewUniform(color.RGBA{43, 50, 61, 255}), image.Point{}, draw.Src)
		drawUIText(a.frame, "Settings", button.Min.X+8, top+18, button.Dx()-16)
	}
}

func (a *App) drawBarText(text string, x, baseline, maxWidth int) {
	m := a.fonts.Metrics()
	pen := color.RGBA{216, 222, 233, 255}
	start := x
	for _, r := range text {
		if x-start+m.CellW > maxWidth {
			return
		}
		face, ok := a.fonts.FaceFor(r, fonts.Regular)
		if !ok {
			continue
		}
		g, ok := face.Glyph(r)
		if ok && g.Mask != nil {
			p := image.Pt(x+g.BearingX, baseline+g.BearingY)
			dst := image.Rectangle{Min: p, Max: p.Add(g.Mask.Bounds().Size())}
			draw.DrawMask(a.frame, dst, image.NewUniform(pen), image.Point{}, g.Mask, image.Point{}, draw.Over)
		}
		x += m.CellW
	}
}

func (a *App) redraw() { a.draw() }
func (a *App) draw()   { a.drawFrame(false) }

// Only PTY updates and cursor blinks can reuse the previous composition.
// Input, layout, focus and expose events always request a complete frame.
func (a *App) drawChanges() { a.drawFrame(true) }

func (a *App) drawFrame(incremental bool) {
	active := a.active()
	if active == nil {
		return
	}
	root := a.visibleRoot()
	var ps []*pane
	leaves(root, &ps)
	// Overlays can disappear between frames. Require both the old and new
	// composition to be plain text before reusing any pixels.
	_, preview := a.shownPreview()
	plain := !preview && !a.settings.open && !a.helpOpen && !a.search.open && a.tabInput.edit == nil
	for _, p := range ps {
		if p.selection.Valid || p.hover.Valid || len(p.term.Images()) > 0 {
			plain = false
			break
		}
	}
	partial := incremental && plain && a.partialPane == active
	a.partialPane = nil
	if !partial {
		draw.Draw(a.frame, a.frame.Bounds(), image.NewUniform(a.config.Theme.Background()), image.Point{}, draw.Src)
		a.drawTitleBar()
		a.drawTabBar()
	} else if _, y, visible, _ := active.term.Cursor(); visible {
		// Blink changes are not part of the VT screen state.
		active.term.DirtyRows()[y] = true
	}
	var damage image.Rectangle
	for _, p := range ps {
		if !partial {
			p.term.FullRedraw()
		}
		p.renderer.Hover = p.hover
		rows := p.renderer.Draw(p.term, p.selection, a.focused && p == active, a.cursorOn)
		for _, rect := range rows {
			rect = rect.Intersect(p.renderer.Frame().Bounds())
			dst := rect.Add(p.rect.Min)
			draw.Draw(a.frame, dst, p.renderer.Frame(), rect.Min, draw.Src)
			damage = damage.Union(dst)
		}
	}
	a.drawDividers(root)
	if !partial {
		a.drawPreview()
		if a.search.open {
			a.drawSearch()
		}
		if a.settings.open {
			a.drawSettings()
		}
		if a.urlMenu.open {
			a.drawURLMenu()
		}
		if a.helpOpen {
			a.drawHelp()
		}
		damage = a.frame.Bounds()
	}
	if !damage.Empty() {
		if err := a.window.Present(a.frame, []image.Rectangle{damage}); err != nil {
			slog.Warn("present frame", "error", err)
			return
		}
	}
	if plain {
		a.partialPane = active
	}
}

func (a *App) drawHelp() {
	var left []string
	for i := range shortcut.Count {
		act := shortcut.Action(i)
		left = append(left, fmt.Sprintf("%-18s %s", act.Label(), bindingsLabel(a.config.Shortcuts[act])))
	}
	extend, paste := "Middle click", "Right click"
	if a.config.Mouse.Buttons == config.MouseXterm {
		extend, paste = "Right click", "Middle click"
	}
	right := []string{
		"Left drag           Select and copy",
		"Double/triple click Select word / line",
		"Alt+left drag       Select rectangle",
		fmt.Sprintf("%-19s Extend selection", extend),
		fmt.Sprintf("%-19s Paste", paste),
	}
	if a.config.Mouse.ShiftOverride {
		right = append(right, "Shift+mouse         Bypass app mouse mode")
	}
	switch a.config.Links.Open {
	case config.LinkOpenCtrlClick:
		right = append(right, "Ctrl+click          Open link or file")
	case config.LinkOpenClick:
		right = append(right, "Click / Ctrl+click  Open link or file")
	}
	right = append(right,
		"Mouse wheel         Scroll history",
		"Tab title ×         Close tab",
		"Double-click tab    Rename tab",
		"Drag tab            Reorder tabs",
		"Right-click tab bar Open settings",
		"Esc / click         Close overview",
		"",
		"Change shortcuts and mouse in Settings.",
	)
	w, rowH := 720, min(23, max(14, (a.frame.Bounds().Dy()-66)/max(len(left), len(right))))
	h := rowH*max(len(left), len(right)) + 50
	x := (a.frame.Bounds().Dx() - w) / 2
	y := (a.frame.Bounds().Dy() - h) / 2
	if x < 8 {
		x = 8
		w = a.frame.Bounds().Dx() - 16
	}
	if y < 8 {
		y = 8
	}
	rect := image.Rect(x, y, x+w, y+h)
	draw.Draw(a.frame, rect, image.NewUniform(color.RGBA{35, 41, 51, 255}), image.Point{}, draw.Src)
	drawUIText(a.frame, "MethoTTY shortcuts", x+20, y+28, w-40)
	for i, line := range left {
		drawUIText(a.frame, line, x+16, y+55+i*rowH, w/2-24)
	}
	for i, line := range right {
		drawUIText(a.frame, line, x+w/2+8, y+55+i*rowH, w/2-24)
	}
}

func (a *App) drawDividers(n *node) {
	if n == nil || n.pane != nil {
		return
	}
	pen := image.NewUniform(color.RGBA{70, 81, 94, 255})
	if n.vertical {
		x := n.second.rect.Min.X
		draw.Draw(a.frame, image.Rect(x-1, n.rect.Min.Y, x+2, n.rect.Max.Y), pen, image.Point{}, draw.Src)
	} else {
		y := n.second.rect.Min.Y
		draw.Draw(a.frame, image.Rect(n.rect.Min.X, y-1, n.rect.Max.X, y+2), pen, image.Point{}, draw.Src)
	}
	a.drawDividers(n.first)
	a.drawDividers(n.second)
}
