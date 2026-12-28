package app

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"methotty/config"
	"methotty/platform"
	"methotty/platform/fonts"
	"methotty/render"
	"methotty/shortcut"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// Rows of the main settings page.
const (
	settingsFamily = iota
	settingsSize
	settingsTheme
	settingsOpacity
	settingsBackground
	settingsLigatures
	settingsRestore
	settingsHistory
	settingsProfiles
	settingsSSH
	settingsMouse
	settingsShift
	settingsLinks
	settingsShortcuts
	settingsPanes
	settingsSave
	settingsHelp
	settingsClose
	settingsRows
)

// Settings pages.
const (
	pageMain = iota
	pageShortcuts
	pageLinks
	pageProfiles
	pageSSH
	pagePanes
)

// Rows of the links page.
const (
	linksOpen = iota
	linksUnderline
	linksURLs
	linksHyperlinks
	linksPaths
	linksRelative
	linksPreview
	linksFileCommand
	linksURLCommand
	linksSave
	linksBack
	linksRows
)

// Rows of the panes page.
const (
	panesSplitVertical = iota
	panesSplitHorizontal
	panesClosePane
	panesFocusNext
	panesFocusPrev
	panesBack
	panesRows
)

var (
	linkOpenModes      = []string{config.LinkOpenCtrlClick, config.LinkOpenClick, config.LinkOpenOff}
	linkUnderlineModes = []string{config.LinkUnderlineHover, config.LinkUnderlineCtrl, config.LinkUnderlineNever}
)

func linkModeLabel(mode string) string {
	switch mode {
	case config.LinkOpenCtrlClick:
		return "Ctrl+click"
	case config.LinkOpenClick:
		return "Click"
	case config.LinkUnderlineHover:
		return "On hover"
	case config.LinkUnderlineCtrl:
		return "On hover with Ctrl"
	case config.LinkUnderlineNever:
		return "Never"
	}
	return "Off"
}

// cycle returns the entry after (or before) current in modes.
func cycle(modes []string, current string, direction int) string {
	i := max(0, slices.Index(modes, current))
	return modes[(i+direction+len(modes))%len(modes)]
}

func commandLabel(command string) string {
	if command == "" {
		return "xdg-open"
	}
	return command
}

func paneRows() []settingsRow {
	return []settingsRow{
		{label: "Split side by side"},
		{label: "Split stacked"},
		{label: "Close this pane"},
		{label: "Focus next pane"},
		{label: "Focus previous pane"},
		{label: "Back (Esc)"},
	}
}

// Rows of the shortcut page after one row per action.
const (
	shortcutsSave = shortcut.Count + iota
	shortcutsBack
	shortcutsRows
)

const (
	settingsRowHeight = 24
	settingsHeader    = 29
	settingsFooter    = 30
)

var settingsFamilies = append([]string{""}, fonts.Families()...)
var settingsThemes = config.ThemeNames()

type settingsMenu struct {
	launcher  launcherState
	open      bool
	page      int
	row       int
	scroll    int
	status    string
	capturing bool // waiting for the new key combination of the selected action
}

type settingsRow struct {
	label, value string
	adjustable   bool // changed with ←/→ or the < > buttons
}

func (a *App) settingsButtonRect() image.Rectangle {
	w, top := a.frame.Bounds().Dx(), a.decorationHeight()
	return image.Rect(max(0, w-72), top, w, top+tabBarHeight)
}

func (a *App) toggleSettings() {
	if a.settings.open {
		a.settings.open = false
	} else {
		a.settings = settingsMenu{open: true}
		a.helpOpen = false
		a.dragSplit = nil
	}
	a.redraw()
}

func drawUIText(dst *image.RGBA, text string, x, baseline, width int) {
	face := basicfont.Face7x13
	cells := width / face.Advance
	if cells <= 0 {
		return
	}
	if utf8.RuneCountInString(text) > cells {
		runes := []rune(text)
		if cells > 3 {
			text = string(runes[:cells-3]) + "..."
		} else {
			text = string(runes[:cells])
		}
	}
	d := font.Drawer{Dst: dst, Src: image.NewUniform(color.RGBA{226, 231, 239, 255}), Face: face, Dot: fixed.P(x, baseline)}
	d.DrawString(text)
}

func uiTextWidth(text string) int { return utf8.RuneCountInString(text) * basicfont.Face7x13.Advance }

func themeLabel(name string) string {
	if name == "" {
		return "Default"
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

func mouseLabel(buttons string) string {
	if buttons == config.MouseXterm {
		return "xterm (middle pastes)"
	}
	return "PuTTY (right pastes)"
}

func onOff(v bool) string {
	if v {
		return "On"
	}
	return "Off"
}

func bindingsLabel(list []shortcut.Binding) string {
	if len(list) == 0 {
		return "-"
	}
	s := ""
	for i, b := range list {
		if i > 0 {
			s += ", "
		}
		s += b.Label()
	}
	return s
}

func (a *App) settingsRowsFor() []settingsRow {
	if a.settings.page == pageProfiles || a.settings.page == pageSSH {
		return a.launchRows()
	}
	if a.settings.page == pageLinks {
		l := a.config.Links
		return []settingsRow{
			{label: "Open links", value: linkModeLabel(l.Open), adjustable: true},
			{label: "Underline", value: linkModeLabel(l.Underline), adjustable: true},
			{label: "Web and mail URLs", value: onOff(l.URLs), adjustable: true},
			{label: "Program hyperlinks (OSC 8)", value: onOff(l.Hyperlinks), adjustable: true},
			{label: "Absolute and ~/ paths", value: onOff(l.Paths), adjustable: true},
			{label: "Relative paths", value: onOff(l.Relative), adjustable: true},
			{label: "Image preview on hover", value: onOff(l.ImagePreview), adjustable: true},
			{label: "File command", value: commandLabel(l.FileCommand)},
			{label: "URL command", value: commandLabel(l.URLCommand)},
			{label: "Save as default"},
			{label: "Back (Esc)"},
		}
	}
	if a.settings.page == pageShortcuts {
		rows := make([]settingsRow, 0, shortcutsRows)
		for i := range shortcut.Count {
			act := shortcut.Action(i)
			value := bindingsLabel(a.config.Shortcuts[act])
			if a.settings.capturing && a.settings.row == i {
				value = "press keys..."
			}
			rows = append(rows, settingsRow{label: act.Label(), value: value})
		}
		return append(rows, settingsRow{label: "Save as default"}, settingsRow{label: "Back (Esc)"})
	}
	if a.settings.page == pagePanes {
		return paneRows()
	}
	family := a.fontConfig.Family
	if a.fontConfig.Primary != "" {
		family = "Custom file"
	} else if family == "" {
		family = "System default"
	}
	restore := onOff(a.config.Restore)
	if a.config.ExplicitCommand {
		restore = "Off (command)"
	}
	return []settingsRow{
		{label: "Font", value: family, adjustable: true},
		{label: "Size", value: fmt.Sprintf("%g px", a.fontConfig.Size), adjustable: true},
		{label: "Theme", value: themeLabel(a.config.Theme.Name), adjustable: true},
		{label: "Window opacity", value: fmt.Sprintf("%.0f%%", a.config.Opacity*100), adjustable: true},
		{label: "Transparent background only", value: onOff(a.config.BackgroundOnly), adjustable: true},
		{label: "Ligatures / text shaping", value: onOff(a.config.Ligatures), adjustable: true},
		{label: "Restore layout on start", value: restore, adjustable: !a.config.ExplicitCommand},
		{label: "Save scrollback as plain text", value: onOff(a.config.SaveHistory), adjustable: true},
		{label: "Profiles...", value: ">"},
		{label: "SSH connections...", value: ">"},
		{label: "Mouse", value: mouseLabel(a.config.Mouse.Buttons), adjustable: true},
		{label: "Shift overrides app mouse", value: onOff(a.config.Mouse.ShiftOverride), adjustable: true},
		{label: "Links...", value: ">"},
		{label: "Keyboard shortcuts...", value: ">"},
		{label: "Panes...", value: ">"},
		{label: "Save as default"},
		{label: "Shortcut overview"},
		{label: "Close (Esc)"},
	}
}

type settingsLayout struct {
	panel image.Rectangle
	rows  []image.Rectangle // one per row; empty when scrolled out of view
}

func (a *App) settingsVisibleRows(n int) int {
	if a.frame == nil {
		return n
	}
	bounds := a.frame.Bounds()
	avail := bounds.Max.Y - a.settingsButtonRect().Max.Y - settingsHeader - settingsFooter
	return max(1, min(n, avail/settingsRowHeight))
}

func (a *App) settingsLayout() settingsLayout {
	bounds := a.frame.Bounds()
	n := len(a.settingsRowsFor())
	visible := a.settingsVisibleRows(n)
	a.settings.scroll = max(0, min(a.settings.scroll, n-visible))
	width := min(440, bounds.Dx())
	x, y := bounds.Max.X-width, a.settingsButtonRect().Max.Y
	l := settingsLayout{
		panel: image.Rect(x, y, x+width, y+settingsHeader+visible*settingsRowHeight+settingsFooter).Intersect(bounds),
		rows:  make([]image.Rectangle, n),
	}
	for i := a.settings.scroll; i < a.settings.scroll+visible; i++ {
		top := y + settingsHeader + (i-a.settings.scroll)*settingsRowHeight
		l.rows[i] = image.Rect(x, top, x+width, top+settingsRowHeight).Intersect(l.panel)
	}
	return l
}

// selectSettingsRow moves the cursor and scrolls it into view.
func (a *App) selectSettingsRow(row int) {
	n := len(a.settingsRowsFor())
	a.settings.row = (row + n) % n
	visible := a.settingsVisibleRows(n)
	if a.settings.row < a.settings.scroll {
		a.settings.scroll = a.settings.row
	} else if a.settings.row >= a.settings.scroll+visible {
		a.settings.scroll = a.settings.row - visible + 1
	}
}

func (a *App) drawSettings() {
	l := a.settingsLayout()
	if l.panel.Empty() {
		return
	}
	x, w := l.panel.Min.X, l.panel.Dx()
	fill := func(rect image.Rectangle, c color.RGBA) {
		draw.Draw(a.frame, rect, image.NewUniform(c), image.Point{}, draw.Src)
	}
	fill(l.panel, color.RGBA{35, 41, 51, 255})
	rows := a.settingsRowsFor()
	title := "Settings"
	if a.config.Profile != "" {
		title += " - " + a.config.Profile
	}
	switch a.settings.page {
	case pageShortcuts:
		title = "Settings > Keyboard shortcuts"
	case pageLinks:
		title = "Settings > Links"
	case pagePanes:
		title = "Settings > Panes"
	case pageProfiles:
		title = "Profiles - open in new window"
	case pageSSH:
		title = "SSH - open in new tab"
	}
	drawUIText(a.frame, title, x+10, l.panel.Min.Y+19, w-20)
	if visible := a.settingsVisibleRows(len(rows)); visible < len(rows) {
		more := fmt.Sprintf("%d-%d/%d", a.settings.scroll+1, a.settings.scroll+visible, len(rows))
		drawUIText(a.frame, more, l.panel.Max.X-10-uiTextWidth(more), l.panel.Min.Y+19, uiTextWidth(more)+1)
	}
	for i, rect := range l.rows {
		if rect.Dy() < 13 {
			continue
		}
		if i == a.settings.row {
			fill(rect, color.RGBA{58, 77, 103, 255})
		}
		row := rows[i]
		baseline := rect.Min.Y + (rect.Dy()+7)/2
		left, right := x+10, rect.Max.X-10
		if row.adjustable {
			drawUIText(a.frame, "<", x+10, baseline, 14)
			drawUIText(a.frame, ">", rect.Max.X-17, baseline, 14)
			left, right = x+30, rect.Max.X-30
		}
		valueWidth := 0
		if row.value != "" {
			valueWidth = min(uiTextWidth(row.value), (right-left)*3/5)
			drawUIText(a.frame, row.value, right-valueWidth, baseline, valueWidth+1)
		}
		drawUIText(a.frame, row.label, left, baseline, right-left-valueWidth-10)
	}
	status := a.settings.status
	if status == "" {
		status = "Arrows / Tab: move, Left/Right: change"
		if a.settings.page == pageShortcuts {
			status = "Enter: record  Del: default  Backspace: remove"
		}
	}
	drawUIText(a.frame, status, x+10, l.panel.Max.Y-11, w-20)
}

func (a *App) changeLinkSetting(direction int) {
	l := &a.config.Links
	switch a.settings.row {
	case linksOpen:
		l.Open = cycle(linkOpenModes, l.Open, direction)
	case linksUnderline:
		l.Underline = cycle(linkUnderlineModes, l.Underline, direction)
	case linksURLs:
		l.URLs = !l.URLs
	case linksHyperlinks:
		l.Hyperlinks = !l.Hyperlinks
	case linksPaths:
		l.Paths = !l.Paths
	case linksRelative:
		l.Relative = !l.Relative
	case linksPreview:
		l.ImagePreview = !l.ImagePreview
		a.setPreview("")
	default:
		return
	}
	if a.hoverPane != nil {
		a.hoverPane.hover = render.Selection{}
	}
	a.settings.status = ""
	a.redraw()
}

func (a *App) changeSetting(direction int) {
	if a.settings.page == pageLinks {
		a.changeLinkSetting(direction)
		return
	}
	if a.settings.page == pagePanes || a.settings.page == pageShortcuts || a.settings.page != pageMain {
		return
	}
	cfg := a.fontConfig
	switch a.settings.row {
	case settingsTheme:
		theme := a.config.Theme
		theme.Name = cycle(settingsThemes, theme.Name, direction)
		a.applyTheme(theme)
		a.settings.status = ""
		a.redraw()
		return
	case settingsBackground:
		a.config.BackgroundOnly = !a.config.BackgroundOnly
		a.applyOpacity(a.config.Opacity)
		a.applyTheme(a.config.Theme)
		a.redraw()
		return
	case settingsHistory:
		a.config.SaveHistory = !a.config.SaveHistory
		a.settings.status = "Requires Restore layout. History may contain secrets!"
		a.redraw()
		return
	case settingsLigatures:
		a.config.Ligatures = !a.config.Ligatures
		a.applyTheme(a.config.Theme)
		a.redraw()
		return
	case settingsOpacity:
		if a.config.Overrides["opacity"] {
			a.settings.status = "Set by -opacity"
		} else {
			a.applyOpacity(max(20, min(100, math.Round(a.config.Opacity*100)+5*float64(direction))) / 100)
			if a.config.BackgroundOnly {
				a.applyTheme(a.config.Theme)
			}
			a.settings.status = ""
		}
		a.redraw()
		return
	case settingsRestore:
		if a.config.ExplicitCommand || a.config.Overrides["restore"] {
			a.settings.status = "Controlled by command line"
		} else {
			a.config.Restore = !a.config.Restore
			a.settings.status = "Save as default to keep this setting."
		}
		a.redraw()
		return
	case settingsMouse:
		if a.config.Mouse.Buttons == config.MouseXterm {
			a.config.Mouse.Buttons = config.MouseCompromise
		} else {
			a.config.Mouse.Buttons = config.MouseXterm
		}
		a.settings.status = ""
		a.redraw()
		return
	case settingsShift:
		a.config.Mouse.ShiftOverride = !a.config.Mouse.ShiftOverride
		a.settings.status = ""
		a.redraw()
		return
	case settingsFamily:
		index := slices.Index(settingsFamilies, cfg.Family)
		if cfg.Primary != "" || index < 0 {
			index = -1
			if direction < 0 {
				index = 0
			}
		}
		cfg.Family = settingsFamilies[(index+direction+len(settingsFamilies))%len(settingsFamilies)]
		cfg.Primary = ""
	case settingsSize:
		cfg.Size = max(6, min(72, cfg.Size+float64(direction)))
	default:
		return
	}
	a.settings.status = ""
	if err := a.applyFont(cfg); err != nil {
		a.settings.status = "Font change failed: " + err.Error()
	}
	a.redraw()
}

func (a *App) saveSettings() {
	cfg := a.fontConfig
	opacity := a.config.Opacity
	if a.config.Overrides["opacity"] {
		opacity = 0
	}
	var restore *bool
	if !a.config.ExplicitCommand && !a.config.Overrides["restore"] {
		restore = &a.config.Restore
	}
	err := config.SavePreferences(a.config.ConfigPath, config.Preferences{
		Restore: restore, Opacity: opacity, BackgroundOnly: &a.config.BackgroundOnly, SaveHistory: &a.config.SaveHistory, Ligatures: &a.config.Ligatures,
		FontSize: cfg.Size, FontFamily: cfg.Family, FontPath: cfg.Primary,
		Theme: a.config.Theme, Mouse: a.config.Mouse, Links: a.config.Links, Shortcuts: a.config.Shortcuts,
	})
	if err != nil {
		a.settings.status = "Save failed: " + err.Error()
		return
	}
	a.defaultSize = cfg.Size
	a.settings.status = "Preferences saved."
}

func (a *App) openSettingsPage(page, row int) {
	a.settings.page, a.settings.scroll, a.settings.status, a.settings.capturing = page, 0, "", false
	a.selectSettingsRow(row)
}

func (a *App) activateSetting() {
	if a.settings.page == pageProfiles || a.settings.page == pageSSH {
		a.activateLaunch()
		a.redraw()
		return
	}
	if a.settings.page == pageLinks {
		switch a.settings.row {
		case linksFileCommand, linksURLCommand:
			a.settings.status = "Set file-command / url-command in [links] of the INI."
		case linksSave:
			a.saveSettings()
		case linksBack:
			a.openSettingsPage(pageMain, settingsLinks)
		default:
			a.changeLinkSetting(1)
			return
		}
		a.redraw()
		return
	}
	if a.settings.page == pageShortcuts {
		switch row := a.settings.row; {
		case row < shortcut.Count:
			a.settings.capturing = true
			a.settings.status = "Press the new shortcut. Esc cancels."
		case row == shortcutsSave:
			a.saveSettings()
		case row == shortcutsBack:
			a.openSettingsPage(pageMain, settingsShortcuts)
		}
		a.redraw()
		return
	}
	if a.settings.page == pagePanes {
		switch a.settings.row {
		case panesSplitVertical:
			a.split(true)
			a.settings.open = false
		case panesSplitHorizontal:
			a.split(false)
			a.settings.open = false
		case panesClosePane:
			if p := a.active(); p != nil {
				a.closePane(p)
			}
			a.settings.open = false
		case panesFocusNext:
			a.focusPane(1)
			a.settings.open = false
		case panesFocusPrev:
			a.focusPane(-1)
			a.settings.open = false
		case panesBack:
			a.openSettingsPage(pageMain, settingsPanes)
		}
		a.redraw()
		return
	}
	switch a.settings.row {
	case settingsProfiles:
		a.openLauncher(pageProfiles)
	case settingsSSH:
		a.openLauncher(pageSSH)
	case settingsFamily, settingsSize, settingsTheme, settingsOpacity, settingsRestore, settingsMouse, settingsShift, settingsBackground, settingsLigatures, settingsHistory:
		a.changeSetting(1)
		return
	case settingsLinks:
		a.openSettingsPage(pageLinks, 0)
	case settingsShortcuts:
		a.openSettingsPage(pageShortcuts, 0)
	case settingsPanes:
		a.openSettingsPage(pagePanes, 0)
	case settingsSave:
		a.saveSettings()
	case settingsHelp:
		a.settings.open = false
		a.helpOpen = true
	case settingsClose:
		a.settings.open = false
	}
	a.redraw()
}

// captureShortcut assigns the recorded combination to the selected action.
// A combination used by another action moves to this one.
func (a *App) captureShortcut(ev platform.Event) {
	if ev.Key == platform.KeyEscape && ev.Mods == 0 {
		a.settings.capturing = false
		a.settings.status = ""
		return
	}
	b, ok := shortcut.FromEvent(ev)
	if !ok {
		return // modifier alone; keep waiting
	}
	if !b.Usable() {
		a.settings.status = b.Label() + " needs Ctrl, Alt or Super. Try again."
		return
	}
	act := shortcut.Action(a.settings.row)
	a.settings.capturing = false
	a.settings.status = b.Label() + " set. Save to keep it."
	if owner, used := a.config.Shortcuts.Owner(b); used && owner != act {
		a.settings.status = b.Label() + " moved from " + owner.Label() + "."
	}
	a.config.Shortcuts.Remove(b)
	a.config.Shortcuts[act] = []shortcut.Binding{b}
}

func (a *App) handleSettingsKey(ev platform.Event) {
	if a.settings.launcher.editing {
		a.launchKey(ev)
		a.redraw()
		return
	}
	if a.settings.capturing {
		a.captureShortcut(ev)
		a.redraw()
		return
	}
	shortcutRow := a.settings.page == pageShortcuts && a.settings.row < shortcut.Count
	switch ev.Key {
	case platform.KeyEscape:
		switch a.settings.page {
		case pageSSH, pageProfiles:
			a.leaveLauncher()
			a.redraw()
			return
		case pageShortcuts:
			a.openSettingsPage(pageMain, settingsShortcuts)
			a.redraw()
			return
		case pageLinks:
			a.openSettingsPage(pageMain, settingsLinks)
			a.redraw()
			return
		}
		a.toggleSettings()
	case platform.KeyLeft:
		a.changeSetting(-1)
	case platform.KeyRight:
		a.changeSetting(1)
	case platform.KeyEnter:
		a.activateSetting()
	case platform.KeyDelete:
		if shortcutRow {
			act := shortcut.Action(a.settings.row)
			for _, b := range shortcut.Default(act) {
				a.config.Shortcuts.Remove(b)
			}
			a.config.Shortcuts[act] = shortcut.Default(act)
			a.settings.status = act.Label() + ": default restored."
			a.redraw()
		}
	case platform.KeyBackspace:
		if shortcutRow {
			act := shortcut.Action(a.settings.row)
			a.config.Shortcuts[act] = []shortcut.Binding{}
			a.settings.status = act.Label() + ": no shortcut."
			a.redraw()
		}
	case platform.KeyPageDown, platform.KeyPageUp:
		step := a.settingsVisibleRows(len(a.settingsRowsFor()))
		if ev.Key == platform.KeyPageUp {
			step = -step
		}
		a.selectSettingsRow(max(0, min(a.settings.row+step, len(a.settingsRowsFor())-1)))
		a.redraw()
	case platform.KeyDown, platform.KeyUp, platform.KeyTab:
		delta := 1
		if ev.Key == platform.KeyUp || ev.Key == platform.KeyTab && ev.Mods&platform.ModShift != 0 {
			delta = -1
		}
		a.settings.status = ""
		a.selectSettingsRow(a.settings.row + delta)
		a.redraw()
	}
}

func (a *App) handleSettingsMouse(ev platform.Event) {
	if ev.Action != platform.MousePress {
		return
	}
	if ev.Button == 4 || ev.Button == 5 {
		if ev.Button == 4 {
			a.settings.scroll--
		} else {
			a.settings.scroll++
		}
		a.redraw()
		return
	}
	if ev.Button != 1 {
		return
	}
	a.settings.capturing = false
	a.settings.launcher.editing = false
	l := a.settingsLayout()
	pos := image.Pt(ev.X, ev.Y)
	if !pos.In(l.panel) {
		a.toggleSettings()
		return
	}
	rows := a.settingsRowsFor()
	for i, rect := range l.rows {
		if !pos.In(rect) {
			continue
		}
		a.settings.row = i
		a.settings.status = ""
		if rows[i].adjustable {
			if pos.X < rect.Min.X+30 {
				a.changeSetting(-1)
			} else if pos.X >= rect.Max.X-30 {
				a.changeSetting(1)
			} else {
				a.redraw()
			}
		} else {
			a.activateSetting()
		}
		return
	}
}
