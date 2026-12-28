package app

import (
	"log/slog"
	"slices"
)

func (a *App) currentTitle() string {
	if len(a.tabs) == 0 {
		return "MethoTTY"
	}
	if p := a.active(); p != nil {
		if name := a.tabs[a.activeTab].name; name != "" {
			return name
		}
		return p.title()
	}
	return "MethoTTY"
}

func (p *pane) title() string {
	if p.connectionTitle != "" {
		return p.connectionTitle
	}
	return p.term.Title()
}

func (a *App) newTab() {
	p, err := a.newPane(80, 24)
	if err != nil {
		slog.Warn("cannot open tab", "error", err)
		return
	}
	a.addTab(p)
}

func (a *App) addTab(p *pane) {
	a.tabs = append(a.tabs, &tab{root: &node{pane: p}, active: p})
	a.activeTab = len(a.tabs) - 1
	a.layout()
	a.window.SetTitle(a.currentTitle())
	a.redraw()
}

// removeTab keeps focus on the same tab when a background shell exits.
func (a *App) removeTab(index int) {
	tb := a.tabs[index]
	if a.tabInput.edit == tb || a.tabInput.drag == tb || a.tabInput.last == tb {
		a.tabInput = tabInput{}
	}
	a.tabs = slices.Delete(a.tabs, index, index+1)
	if index < a.activeTab {
		a.activeTab--
	} else if a.activeTab >= len(a.tabs) {
		a.activeTab = max(0, len(a.tabs)-1)
	}
}

func (a *App) closeTab(index int) {
	if len(a.tabs) == 0 {
		return
	}
	tb := a.tabs[index]
	var ps []*pane
	leaves(tb.root, &ps)
	for _, p := range ps {
		a.releasePane(p)
	}
	a.removeTab(index)
	if len(a.tabs) == 0 {
		return
	}
	a.layout()
	a.window.SetTitle(a.currentTitle())
	a.redraw()
}

func (a *App) switchTab(delta int) {
	if len(a.tabs) < 2 {
		return
	}
	a.activeTab = (a.activeTab + delta + len(a.tabs)) % len(a.tabs)
	a.layout()
	a.window.SetTitle(a.currentTitle())
	a.redraw()
}
