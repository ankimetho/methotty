package app

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"methotty/platform"
)

// Keep the split tree intact: only layout, drawing and hit testing use this view.
func (a *App) visibleRoot() *node {
	tb := a.tabs[a.activeTab]
	if tb.maximized {
		return &node{pane: tb.active}
	}
	return tb.root
}

func (a *App) toggleMaximized() {
	tb := a.tabs[a.activeTab]
	if tb.root.pane != nil {
		return
	}
	tb.maximized = !tb.maximized
	a.dragSplit = nil
	a.layout()
	a.redraw()
}

// Use identities, not indices: a shell may exit in the middle of a gesture.
type tabInput struct {
	last, drag, edit *tab
	when             time.Time
	x                int
	text             string
	replace          bool
}

func (a *App) tabWidth() int {
	return min(160, max(1, a.settingsButtonRect().Min.X/max(1, len(a.tabs))))
}

func (a *App) pressTab(index, x int) {
	tb := a.tabs[index]
	now := time.Now()
	a.activeTab = index
	if a.tabInput.last == tb && now.Sub(a.tabInput.when) < multiClickTime && abs(x-a.tabInput.x) < 6 {
		a.tabInput = tabInput{edit: tb, text: tb.name, replace: true}
	} else {
		a.tabInput = tabInput{last: tb, drag: tb, when: now, x: x}
	}
	a.layout()
	a.window.SetTitle(a.currentTitle())
	a.redraw()
}

func (a *App) dragTab(ev platform.Event) bool {
	in := &a.tabInput
	if in.drag == nil {
		return false
	}
	if ev.Action == platform.MouseRelease || ev.Action == platform.MousePress {
		in.drag = nil
		return ev.Action == platform.MouseRelease
	}
	if abs(ev.X-in.x) < 5 && in.last != nil {
		return true
	}
	in.last = nil
	from := slices.Index(a.tabs, in.drag)
	to := max(0, min(len(a.tabs)-1, ev.X/a.tabWidth()))
	if from >= 0 && from != to {
		current := a.tabs[a.activeTab]
		a.tabs = slices.Insert(slices.Delete(a.tabs, from, from+1), to, in.drag)
		a.activeTab = slices.Index(a.tabs, current)
		a.redraw()
	}
	return true
}

func (a *App) renameKey(ev platform.Event) {
	in := &a.tabInput
	switch ev.Key {
	case platform.KeyEscape:
		a.finishRename(false)
	case platform.KeyEnter:
		a.finishRename(true)
	case platform.KeyBackspace:
		if in.replace {
			in.text = ""
		} else {
			_, n := utf8.DecodeLastRuneInString(in.text)
			in.text = in.text[:len(in.text)-n]
		}
		in.replace = false
		a.redraw()
	default:
		if ev.Mods&platform.ModCtrl != 0 && unicode.ToLower(keyRune(ev)) == 'v' {
			a.requestPaste(false)
		} else if ev.Text != "" && ev.Mods&(platform.ModCtrl|platform.ModSuper|platform.ModAlt) == 0 {
			a.appendTabName(ev.Text)
		}
	}
}

func (a *App) appendTabName(s string) {
	in := &a.tabInput
	if in.replace {
		in.text = ""
		in.replace = false
	}
	name := []rune(in.text)
	for _, r := range s {
		if len(name) >= 64 {
			break
		}
		if unicode.IsPrint(r) {
			name = append(name, r)
		}
	}
	in.text = string(name)
	a.redraw()
}

func (a *App) finishRename(save bool) {
	if save {
		a.tabInput.edit.name = strings.TrimSpace(a.tabInput.text)
		a.window.SetTitle(a.currentTitle())
	}
	a.tabInput = tabInput{}
	a.redraw()
}
