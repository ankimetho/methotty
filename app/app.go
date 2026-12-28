// Package app connects terminal panes, renderers, tabs, windows and PTYs.
package app

import (
	"fmt"
	"image"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"methotty/config"
	"methotty/platform"
	"methotty/platform/fonts"
	"methotty/pty"
	"methotty/render"
	"methotty/shortcut"
	"methotty/vt"
)

const tabBarHeight = 28
const windowTitleHeight = 32

type clientWindow interface {
	ClientDecorations() bool
	StartMove()
	StartResize(edge int)
	ToggleMaximize()
	Minimize()
}

func (a *App) decorationHeight() int {
	if w, ok := a.window.(clientWindow); ok && w.ClientDecorations() {
		return windowTitleHeight
	}
	return 0
}

type Config struct {
	Profile         string
	Opacity         float64
	BackgroundOnly  bool
	SaveHistory     bool
	Ligatures       bool
	BasePath        string
	Restore         bool
	ExplicitCommand bool
	Theme           config.Theme
	Overrides       map[string]bool // explicitly supplied command-line options
	Mouse           config.Mouse
	Links           config.Links
	Shortcuts       shortcut.Map
	Shell           string
	Args            []string
	Dir             string
	Env             []string
	Scrollback      int
	Font            fonts.Config
	ConfigPath      string
}

type pane struct {
	connectionTitle string // Local SSH label; never persist it as a custom tab name.
	closed          bool
	id              int
	term            *vt.Terminal
	session         *pty.Session
	renderer        *render.Renderer
	rect            image.Rectangle
	selection       render.Selection
	selecting       bool
	selAnchor       render.Position
	selCursor       render.Position
	selUnit         selectUnit
	selRect         bool
	clicks          int
	lastClick       time.Time
	lastClickPos    render.Position
	mouseButton     uint8 // button held while the application reports the mouse
	hover           render.Selection
}

type node struct {
	pane     *pane
	vertical bool
	ratio    float64
	first    *node
	second   *node
	rect     image.Rectangle
}

type tab struct {
	name      string
	maximized bool
	command   bool // opened via the control socket; not saved in the session
	root      *node
	active    *pane
}

type ptyEvent struct {
	imageReady bool
	pane       *pane
	data       []byte
	done       bool
}

// Clipboard replies are asynchronous and carry no request identifier. Keep
// one outstanding target so a late search paste never becomes shell input.
type pasteTarget struct {
	paneID         int
	search, rename bool
}

func (a *App) pasteTarget() pasteTarget {
	return pasteTarget{a.active().id, a.search.open, a.tabInput.edit != nil}
}

func (a *App) requestPaste(primary bool) {
	if a.pendingPaste != nil || a.active() == nil {
		return
	}
	target := a.pasteTarget()
	a.pendingPaste = &target
	a.window.RequestPaste(primary)
}

type App struct {
	pendingPaste    *pasteTarget
	window          platform.Window
	fonts           *fonts.FontSet
	fontConfig      fonts.Config
	defaultSize     float64
	fontScale       float64
	config          Config
	frame           *image.RGBA
	partialPane     *pane // active pane when the last frame allowed incremental updates
	tabs            []*tab
	activeTab       int
	tabTitleChanged bool
	nextPaneID      int
	ptyEvents       chan ptyEvent
	stop            chan struct{}
	focused         bool
	cursorOn        bool
	lastBlink       time.Time
	settings        settingsMenu
	search          searchState
	tabInput        tabInput
	helpOpen        bool
	dragSplit       *node
	dragSplitBox    image.Rectangle
	mouseGrab       *pane // pane receiving a drag that started inside it
	hoverPane       *pane // pane with an underlined link
	hoverPos        render.Position
	hoverMods       platform.Modifiers
	pathResults     chan pathResult
	pathPending     map[string]bool
	pathCache       map[string]pathEntry
	preview         previewState
	urlMenu         urlMenu     // URL action menu (Ctrl+Shift+click on a link)
	pointer         image.Point // last pointer position in the window
	control         *controlServer
}

func New(window platform.Window, fs *fonts.FontSet, cfg Config) (*App, error) {
	cfg.Font.Size = fs.Size()
	fontScale := 1.0
	if scaler, ok := window.(interface{ Scale() int }); ok {
		fontScale = float64(max(1, scaler.Scale()))
	}
	if fontScale > 1 {
		scaledCfg := cfg.Font
		scaledCfg.Size *= fontScale
		scaled, err := fonts.Load(scaledCfg)
		if err != nil {
			return nil, err
		}
		fs.Close()
		fs = scaled
	}
	if cfg.Scrollback < 0 {
		cfg.Scrollback = 10000
	}
	if cfg.Mouse.Buttons == "" {
		cfg.Mouse = config.Defaults().Mouse
	}
	if cfg.Links.Open == "" {
		cfg.Links = config.Defaults().Links
	}
	if cfg.Shortcuts.IsZero() {
		cfg.Shortcuts = shortcut.Defaults()
	}
	a := &App{
		window: window, fonts: fs, fontConfig: cfg.Font, defaultSize: cfg.Font.Size, fontScale: fontScale,
		config: cfg, ptyEvents: make(chan ptyEvent, 128), stop: make(chan struct{}), pathResults: make(chan pathResult, 16),
		focused: true, cursorOn: true, lastBlink: time.Now(),
	}
	width, height := window.Size()
	a.frame = image.NewRGBA(image.Rect(0, 0, width, height))
	a.applyOpacity(cfg.Opacity)
	if c, err := startControl(a.stop); err != nil {
		slog.Warn("control socket disabled", "error", err)
	} else {
		a.control = c
	}
	if err := a.startTabs(); err != nil {
		a.control.close()
		close(a.stop)
		if fontScale > 1 {
			fs.Close()
		}
		return nil, err
	}
	a.layout()
	window.SetTitle(a.currentTitle())
	return a, nil
}

func (a *App) active() *pane {
	if a.activeTab < 0 || a.activeTab >= len(a.tabs) {
		return nil
	}
	return a.tabs[a.activeTab].active
}

func (a *App) newPane(cols, rows int) (*pane, error) {
	dir := a.config.Dir
	if current := a.active(); dir == "" && current != nil {
		// Follow the local foreground process, not an OSC 7 path from a remote host.
		if cwd, ok := current.session.ForegroundDir(); ok && !strings.HasSuffix(cwd, " (deleted)") {
			dir = cwd
		}
	}
	return a.startPane(cols, rows, dir)
}

func (a *App) startPane(cols, rows int, dir string) (*pane, error) {
	return a.startCommandPane(cols, rows, dir, a.config.Shell, a.config.Args)
}

func (a *App) startCommandPane(cols, rows int, dir, shell string, args []string) (*pane, error) {
	env := a.config.Env
	if env == nil {
		env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	}
	// Never pass on the socket of an outer MethoTTY; children talk to this one.
	env = slices.DeleteFunc(slices.Clone(env), func(e string) bool { return strings.HasPrefix(e, controlEnv+"=") })
	if a.control != nil {
		env = append(env, controlEnv+"="+a.control.path)
	}
	session, err := pty.Start(pty.Config{
		Shell: shell, Args: args, Env: env, Dir: dir, Cols: cols, Rows: rows,
	})
	if err != nil {
		return nil, err
	}
	a.nextPaneID++
	p := &pane{id: a.nextPaneID, term: vt.NewTerminal(cols, rows, a.config.Scrollback), session: session}
	p.renderer = render.New(a.fonts)
	a.configureRenderer(p.renderer)
	p.term.OnImageReady = func() {
		select {
		case a.ptyEvents <- ptyEvent{pane: p, imageReady: true}:
		case <-a.stop:
		}
	}
	p.term.OnReply = p.send
	p.term.OnTitle = func(title string) {
		a.partialPane = nil // the tab bar needs repainting
		if a.active() == p {
			a.window.SetTitle(a.currentTitle())
		} else {
			// Background tabs can change their titles without visible PTY output.
			a.tabTitleChanged = true
		}
	}
	p.term.OnClipboard = a.window.SetClipboard
	go a.watchPTY(p)
	return p, nil
}

func (p *pane) send(data []byte) {
	if err := p.session.Enqueue(data); err != nil {
		slog.Warn("PTY input rejected", "pane", p.id, "bytes", len(data), "error", err)
	}
}

func (a *App) watchPTY(p *pane) {
	for {
		select {
		case data, ok := <-p.session.Output():
			if !ok {
				select {
				case a.ptyEvents <- ptyEvent{pane: p, done: true}:
				case <-a.stop:
				}
				return
			}
			select {
			case a.ptyEvents <- ptyEvent{pane: p, data: data}:
			case <-a.stop:
				return
			}
		case <-a.stop:
			return
		}
	}
}

func leaves(n *node, out *[]*pane) {
	if n == nil {
		return
	}
	if n.pane != nil {
		*out = append(*out, n.pane)
		return
	}
	leaves(n.first, out)
	leaves(n.second, out)
}

func (a *App) layoutNode(n *node, rect image.Rectangle) {
	if n == nil {
		return
	}
	n.rect = rect
	if n.pane != nil {
		p := n.pane
		if p.rect != rect {
			p.rect = rect
			cols, rows := p.renderer.Resize(rect.Dx(), rect.Dy())
			m := p.renderer.Metrics()
			p.term.SetCellSize(m.CellW, m.CellH)
			if cols != p.term.Cols() || rows != p.term.Rows() {
				p.term.Resize(cols, rows)
				if a.search.open {
					a.searchOutput(p)
				}
			}
			// Also on font changes: programs read the pixel size to fit images.
			if p.session != nil {
				_ = p.session.Resize(cols, rows, cols*m.CellW, rows*m.CellH)
			}
			p.selection.Valid = false
		}
		return
	}
	ratio := n.ratio
	if ratio < 0.15 {
		ratio = 0.15
	}
	if ratio > 0.85 {
		ratio = 0.85
	}
	if n.vertical {
		cut := rect.Min.X + int(float64(rect.Dx())*ratio)
		a.layoutNode(n.first, image.Rect(rect.Min.X, rect.Min.Y, cut, rect.Max.Y))
		a.layoutNode(n.second, image.Rect(cut, rect.Min.Y, rect.Max.X, rect.Max.Y))
	} else {
		cut := rect.Min.Y + int(float64(rect.Dy())*ratio)
		a.layoutNode(n.first, image.Rect(rect.Min.X, rect.Min.Y, rect.Max.X, cut))
		a.layoutNode(n.second, image.Rect(rect.Min.X, cut, rect.Max.X, rect.Max.Y))
	}
}

func (a *App) layout() {
	if len(a.tabs) == 0 {
		return
	}
	bounds := a.frame.Bounds()
	content := image.Rect(bounds.Min.X, bounds.Min.Y+a.decorationHeight()+tabBarHeight, bounds.Max.X, bounds.Max.Y)
	a.layoutNode(a.visibleRoot(), content)
}

func (a *App) containsPane(p *pane) bool {
	if len(a.tabs) == 0 {
		return false
	}
	var ps []*pane
	leaves(a.visibleRoot(), &ps)
	for _, candidate := range ps {
		if candidate == p {
			return true
		}
	}
	return false
}

func closePaneResources(p *pane) {
	p.closed = true
	if p.session != nil {
		_ = p.session.Close()
	}
}

func (a *App) releasePane(p *pane) {
	if a.active() == p {
		a.search = searchState{}
	}
	if a.hoverPane == p {
		a.hoverPane = nil
		a.setPreview("")
	}
	if a.mouseGrab == p {
		a.mouseGrab = nil
	}
	a.dragSplit = nil
	a.partialPane = nil
	closePaneResources(p)
}

func (a *App) closeAll() {
	for _, tb := range a.tabs {
		var ps []*pane
		leaves(tb.root, &ps)
		for _, p := range ps {
			closePaneResources(p)
		}
	}
	a.tabs = nil
}

func (a *App) closePane(p *pane) {
	for i, tb := range a.tabs {
		var ps []*pane
		leaves(tb.root, &ps)
		found := false
		for _, candidate := range ps {
			found = found || candidate == p
		}
		if !found {
			continue
		}
		a.releasePane(p)
		if len(ps) == 1 {
			a.removeTab(i)
			if len(a.tabs) == 0 {
				return
			}
		} else {
			tb.root = removeLeaf(tb.root, p)
			if tb.active == p || tb.root.pane != nil {
				tb.maximized = false
			}
			if tb.active == p {
				ps = ps[:0]
				leaves(tb.root, &ps)
				tb.active = ps[0]
			}
		}
		a.layout()
		a.window.SetTitle(a.currentTitle())
		a.redraw()
		return
	}
}

func replaceLeaf(n *node, p *pane, replacement *node) *node {
	if n == nil {
		return nil
	}
	if n.pane == p {
		return replacement
	}
	if n.pane != nil {
		return n
	}
	n.first = replaceLeaf(n.first, p, replacement)
	n.second = replaceLeaf(n.second, p, replacement)
	return n
}

func removeLeaf(n *node, p *pane) *node {
	if n == nil || n.pane == p {
		return nil
	}
	if n.pane != nil {
		return n
	}
	first := removeLeaf(n.first, p)
	if first == nil {
		return n.second
	}
	second := removeLeaf(n.second, p)
	if second == nil {
		return n.first
	}
	n.first, n.second = first, second
	return n
}

func (a *App) split(vertical bool) {
	tb := a.tabs[a.activeTab]
	old := tb.active
	p, err := a.newPane(80, 24)
	if err != nil {
		slog.Warn("cannot open split", "error", err)
		return
	}
	tb.maximized = false
	tb.root = replaceLeaf(tb.root, old, &node{vertical: vertical, ratio: 0.5, first: &node{pane: old}, second: &node{pane: p}})
	tb.active = p
	a.layout()
	a.redraw()
}

func (a *App) focusPane(delta int) {
	tb := a.tabs[a.activeTab]
	var ps []*pane
	leaves(tb.root, &ps)
	for i, p := range ps {
		if p == tb.active {
			tb.active = ps[(i+delta+len(ps))%len(ps)]
			a.layout()
			a.window.SetTitle(a.currentTitle())
			a.redraw()
			return
		}
	}
}

// Collapse adjacent geometry/repaint notifications without reordering input.
// Limit each batch so continuous resizing cannot starve the other event sources.
func (a *App) handleWindowEvent(ev platform.Event, events <-chan platform.Event) bool {
	if ev.Type != platform.EventResize && ev.Type != platform.EventExpose {
		return a.handleEvent(ev)
	}
	for range 63 {
		select {
		case next, ok := <-events:
			if !ok {
				return true
			}
			switch next.Type {
			case platform.EventResize:
				ev = next
			case platform.EventExpose:
				// A resize already redraws the entire frame.
			default:
				return a.handleGeometry(ev) || a.handleEvent(next)
			}
		default:
			return a.handleGeometry(ev)
		}
	}
	return a.handleGeometry(ev)
}

func (a *App) handleGeometry(ev platform.Event) bool {
	// Treat queued resize events as wakeups: they can be older than the
	// resize already observed by the periodic Size check.
	width, height := a.window.Size()
	if width > 0 && height > 0 && (ev.Type == platform.EventResize || a.frame == nil ||
		a.frame.Bounds().Size() != image.Pt(width, height)) {
		ev = platform.Event{Type: platform.EventResize, Width: width, Height: height}
	}
	return a.handleEvent(ev)
}

func (a *App) handleEvent(ev platform.Event) bool {
	switch ev.Type {
	case platform.EventClose:
		return true
	case platform.EventResize:
		if ev.Width <= 0 || ev.Height <= 0 {
			return false
		}
		bounds := image.Rect(0, 0, ev.Width, ev.Height)
		if a.frame == nil || a.frame.Bounds() != bounds {
			a.frame = render.ResizeFrame(a.frame, ev.Width, ev.Height)
		}
		a.layout()
		a.redraw()
	case platform.EventExpose:
		a.redraw()
	case platform.EventFocus:
		a.focused = ev.Focused
		if !ev.Focused {
			a.tabInput.drag = nil
		}
		a.cursorOn = true
		if p := a.active(); p != nil && p.term != nil {
			if data := p.term.EncodeFocus(ev.Focused); len(data) != 0 {
				p.send(data)
			}
		}
		a.redraw()
	case platform.EventPaste:
		target := a.pendingPaste
		a.pendingPaste = nil
		if target == nil || a.active() == nil || *target != a.pasteTarget() || len(ev.Data) == 0 {
			return false
		}
		if a.search.open {
			a.searchPaste(string(ev.Data))
		} else if a.tabInput.edit != nil {
			a.appendTabName(string(ev.Data))
		} else if p := a.active(); p != nil {
			p.send(p.term.PreparePaste(ev.Data))
		}
	case platform.EventKey:
		if ev.Pressed {
			a.handleKey(ev)
		}
	case platform.EventMouse:
		a.handleMouse(ev)
	}
	return false
}

func (a *App) writeKey(data string) {
	if p := a.active(); p != nil && data != "" {
		p.send([]byte(data))
	}
}

func modifierParam(m platform.Modifiers) int {
	n := 1
	if m&platform.ModShift != 0 {
		n++
	}
	if m&platform.ModAlt != 0 {
		n += 2
	}
	if m&platform.ModCtrl != 0 {
		n += 4
	}
	return n
}

func modifiedKey(final byte, mods platform.Modifiers, appMode bool) string {
	prefix := "\x1b["
	if appMode {
		prefix = "\x1bO"
	}
	if mods == 0 {
		return prefix + string(final)
	}
	return fmt.Sprintf("\x1b[1;%d%c", modifierParam(mods), final)
}

func keyRune(ev platform.Event) rune {
	r := ev.Rune
	if ev.Mods&platform.ModCtrl != 0 && r >= 1 && r <= 26 {
		r = 'a' + r - 1
	}
	return r
}

func (a *App) handleKey(ev platform.Event) {
	r := unicode.ToLower(keyRune(ev))
	if a.setPreview("") {
		a.redraw()
	}
	if a.tabInput.edit != nil {
		a.renameKey(ev)
		return
	}
	if a.search.open {
		a.handleSearchKey(ev)
		return
	}
	if a.settings.open && a.settings.capturing {
		a.handleSettingsKey(ev)
		return
	}
	key, isKey := shortcut.FromEvent(ev)
	action, bound := shortcut.Action(0), false
	if isKey {
		action, bound = a.config.Shortcuts.Find(key)
	}
	if bound && action == shortcut.Settings {
		a.toggleSettings()
		return
	}
	if bound && action == shortcut.Help {
		a.helpOpen = !a.helpOpen
		a.settings.open = false
		a.redraw()
		return
	}
	if a.helpOpen {
		if ev.Key == platform.KeyEscape {
			a.helpOpen = false
			a.redraw()
		}
		return
	}
	if a.settings.open {
		a.handleSettingsKey(ev)
		return
	}
	if a.urlMenu.open {
		if a.handleURLMenuKey(ev) {
			return
		}
	}
	if bound {
		a.runAction(action)
		return
	}
	p := a.active()
	if p == nil {
		return
	}
	var data string
	switch ev.Key {
	case platform.KeyEnter:
		data = "\r"
	case platform.KeyBackspace:
		data = "\x7f"
	case platform.KeyTab:
		if ev.Mods&platform.ModShift != 0 {
			data = "\x1b[Z"
		} else {
			data = "\t"
		}
	case platform.KeyEscape:
		data = "\x1b"
	case platform.KeyUp:
		data = modifiedKey('A', ev.Mods, p.term.CursorKeysApp())
	case platform.KeyDown:
		data = modifiedKey('B', ev.Mods, p.term.CursorKeysApp())
	case platform.KeyRight:
		data = modifiedKey('C', ev.Mods, p.term.CursorKeysApp())
	case platform.KeyLeft:
		data = modifiedKey('D', ev.Mods, p.term.CursorKeysApp())
	case platform.KeyHome:
		data = modifiedKey('H', ev.Mods, false)
	case platform.KeyEnd:
		data = modifiedKey('F', ev.Mods, false)
	case platform.KeyPageUp:
		data = "\x1b[5~"
	case platform.KeyPageDown:
		data = "\x1b[6~"
	case platform.KeyInsert:
		data = "\x1b[2~"
	case platform.KeyDelete:
		data = "\x1b[3~"
	case platform.KeyF1:
		data = "\x1bOP"
	case platform.KeyF2:
		data = "\x1bOQ"
	case platform.KeyF3:
		data = "\x1bOR"
	case platform.KeyF4:
		data = "\x1bOS"
	case platform.KeyF5:
		data = "\x1b[15~"
	case platform.KeyF6:
		data = "\x1b[17~"
	case platform.KeyF7:
		data = "\x1b[18~"
	case platform.KeyF8:
		data = "\x1b[19~"
	case platform.KeyF9:
		data = "\x1b[20~"
	case platform.KeyF10:
		data = "\x1b[21~"
	case platform.KeyF11:
		data = "\x1b[23~"
	case platform.KeyF12:
		data = "\x1b[24~"
	default:
		if ev.Mods&platform.ModCtrl != 0 && r != 0 {
			if r >= 'a' && r <= 'z' {
				data = string(rune(r - 'a' + 1))
			} else {
				switch r {
				case ' ':
					data = "\x00"
				case '[':
					data = "\x1b"
				case '\\':
					data = "\x1c"
				case ']':
					data = "\x1d"
				case '^':
					data = "\x1e"
				case '_':
					data = "\x1f"
				case '?':
					data = "\x7f"
				}
			}
		} else if ev.Text != "" && ev.Mods&platform.ModSuper == 0 {
			data = ev.Text
		}
	}
	if ev.Mods&platform.ModAlt != 0 && data != "" && !strings.HasPrefix(data, "\x1b") {
		data = "\x1b" + data
	}
	a.writeKey(data)
}

func (a *App) runAction(action shortcut.Action) {
	p := a.active()
	switch action {
	case shortcut.Copy:
		if p != nil {
			if text, ok := a.selectionText(p); ok {
				a.window.SetClipboard(text, false)
			}
		}
	case shortcut.Paste:
		a.requestPaste(false)
	case shortcut.Search:
		a.openSearch()
	case shortcut.MaximizePane:
		a.toggleMaximized()
	case shortcut.NewTab:
		a.newTab()
	case shortcut.ClosePane:
		if p != nil {
			a.closePane(p)
		}
	case shortcut.CloseTab:
		a.closeTab(a.activeTab)
	case shortcut.NextTab:
		a.switchTab(1)
	case shortcut.PrevTab:
		a.switchTab(-1)
	case shortcut.SplitVertical:
		a.split(true)
	case shortcut.SplitHorizontal:
		a.split(false)
	case shortcut.FocusPrev:
		a.focusPane(-1)
	case shortcut.FocusNext:
		a.focusPane(1)
	case shortcut.FontLarger:
		a.zoom(a.fontConfig.Size + 1)
	case shortcut.FontSmaller:
		a.zoom(a.fontConfig.Size - 1)
	case shortcut.FontReset:
		a.zoom(a.defaultSize)
	case shortcut.PageUp:
		if p != nil {
			p.term.ScrollLines(p.term.Rows() - 1)
			a.draw()
		}
	case shortcut.PageDown:
		if p != nil {
			p.term.ScrollLines(-(p.term.Rows() - 1))
			a.draw()
		}
	}
}

// applyFont keeps configuration sizes in logical pixels, independent of the
// Wayland buffer scale. Callers redraw after updating any menu state.
func (a *App) applyFont(cfg fonts.Config) error {
	if cfg.Size == a.fontConfig.Size && cfg.Family == a.fontConfig.Family && cfg.Primary == a.fontConfig.Primary {
		return nil
	}
	scaled := cfg
	scaled.Size *= max(1, a.fontScale)
	fs, err := fonts.Load(scaled)
	if err != nil {
		return err
	}
	old := a.fonts
	a.fonts = fs
	a.fontConfig = cfg
	for _, tb := range a.tabs {
		var ps []*pane
		leaves(tb.root, &ps)
		for _, p := range ps {
			p.renderer = render.New(fs)
			a.configureRenderer(p.renderer)
			p.rect = image.Rectangle{}
		}
	}
	old.Close()
	a.layout()
	return nil
}

func (a *App) zoom(size float64) {
	cfg := a.fontConfig
	cfg.Size = max(6, min(size, 72))
	if cfg.Size != a.fontConfig.Size && a.applyFont(cfg) == nil {
		a.redraw()
	}
}

func (a *App) mousePosition(p *pane, x, y int) render.Position {
	m := a.fonts.Metrics()
	col := (x - 4) / m.CellW
	row := (y - 4) / m.CellH
	if col < 0 {
		col = 0
	}
	if col >= p.term.Cols() {
		col = p.term.Cols() - 1
	}
	if row < 0 {
		row = 0
	}
	if row >= p.term.Rows() {
		row = p.term.Rows() - 1
	}
	return render.Position{Line: p.term.VisibleLineIndex(row), Col: col}
}

func mouseMods(m platform.Modifiers) uint8 {
	var out uint8
	if m&platform.ModShift != 0 {
		out |= 1
	}
	if m&platform.ModAlt != 0 {
		out |= 2
	}
	if m&platform.ModCtrl != 0 {
		out |= 4
	}
	return out
}

func dividerAt(n *node, rect image.Rectangle, x, y int) *node {
	if n == nil || n.pane != nil {
		return nil
	}
	ratio := n.ratio
	if ratio < 0.1 || ratio > 0.9 {
		ratio = 0.5
	}
	if n.vertical {
		center := rect.Min.X + int(float64(rect.Dx())*ratio)
		if x >= center-4 && x <= center+4 && y >= rect.Min.Y && y < rect.Max.Y {
			return n
		}
	} else {
		center := rect.Min.Y + int(float64(rect.Dy())*ratio)
		if y >= center-4 && y <= center+4 && x >= rect.Min.X && x < rect.Max.X {
			return n
		}
	}
	if hit := dividerAt(n.first, n.first.rect, x, y); hit != nil {
		return hit
	}
	return dividerAt(n.second, n.second.rect, x, y)
}

func (a *App) windowResizeEdge(x, y int) int {
	const margin = 7
	w, h := a.frame.Bounds().Dx(), a.frame.Bounds().Dy()
	left, right, top, bottom := x < margin, x >= w-margin, y < margin, y >= h-margin
	switch {
	case top && left:
		return 5
	case bottom && left:
		return 6
	case top && right:
		return 9
	case bottom && right:
		return 10
	case top:
		return 1
	case bottom:
		return 2
	case left:
		return 4
	case right:
		return 8
	default:
		return 0
	}
}

func (a *App) handleTitleBarMouse(ev platform.Event) {
	w := a.window.(clientWindow)
	if ev.Action != platform.MousePress || ev.Button != 1 {
		return
	}
	width := a.frame.Bounds().Dx()
	switch {
	case ev.X >= width-44:
		a.window.Close()
	case ev.X >= width-88:
		w.ToggleMaximize()
	case ev.X >= width-132:
		w.Minimize()
	default:
		w.StartMove()
	}
}

func (a *App) handleMouse(ev platform.Event) {
	a.pointer = image.Pt(ev.X, ev.Y)
	if w, ok := a.window.(clientWindow); ok && w.ClientDecorations() && ev.Action == platform.MousePress && ev.Button == 1 {
		if edge := a.windowResizeEdge(ev.X, ev.Y); edge != 0 {
			w.StartResize(edge)
			return
		}
	}
	if len(a.tabs) == 0 || a.activeTab < 0 || a.activeTab >= len(a.tabs) {
		return
	}
	if a.tabInput.edit != nil {
		if ev.Action == platform.MousePress {
			a.finishRename(false)
		}
		return
	}
	if a.dragTab(ev) {
		return
	}
	if a.search.open {
		if ev.Action != platform.MousePress {
			return
		}
		a.closeSearch()
		return // The search bar covers tab controls, including the close button.
	}
	if a.helpOpen {
		if ev.Action == platform.MousePress {
			a.helpOpen = false
			a.redraw()
		}
		return
	}
	if a.settings.open {
		a.handleSettingsMouse(ev)
		return
	}
	if a.urlMenu.open {
		if a.handleURLMenuMouse(ev) {
			return
		}
	}
	if a.dragSplit != nil {
		switch ev.Action {
		case platform.MouseMotion:
			var ratio float64
			if a.dragSplit.vertical {
				ratio = float64(ev.X-a.dragSplitBox.Min.X) / float64(a.dragSplitBox.Dx())
			} else {
				ratio = float64(ev.Y-a.dragSplitBox.Min.Y) / float64(a.dragSplitBox.Dy())
			}
			if ratio < 0.15 {
				ratio = 0.15
			}
			if ratio > 0.85 {
				ratio = 0.85
			}
			a.dragSplit.ratio = ratio
			a.layout()
			a.redraw()
		case platform.MouseRelease:
			a.dragSplit = nil
		}
		return
	}
	if p := a.mouseGrab; p != nil && a.containsPane(p) {
		if ev.Action == platform.MouseRelease {
			a.mouseGrab = nil
		}
		a.handleTerminalMouse(p, a.paneLocal(p, ev))
		return
	}
	a.mouseGrab = nil
	if top := a.decorationHeight(); ev.Y < top {
		a.handleTitleBarMouse(ev)
		return
	}
	if ev.Y < a.decorationHeight()+tabBarHeight {
		button := a.settingsButtonRect()
		if ev.Action == platform.MousePress && (ev.Button == 3 || ev.Button == 1 && image.Pt(ev.X, ev.Y).In(button)) {
			a.toggleSettings()
			return
		}
		if ev.Action == platform.MousePress && ev.Button == 1 && ev.X >= 0 && ev.X < button.Min.X {
			width := a.tabWidth()
			index := ev.X / width
			x0 := index * width
			x1 := min(x0+width-2, button.Min.X)
			if index < len(a.tabs) && ev.X < x1 {
				if x1-x0 >= 24 && ev.X >= x1-22 {
					a.closeTab(index)
					return
				}
				a.pressTab(index, ev.X)
			}
		}
		return
	}
	if ev.Action == platform.MousePress && ev.Button == 1 {
		root := a.visibleRoot()
		if n := dividerAt(root, root.rect, ev.X, ev.Y); n != nil {
			a.dragSplit = n
			a.dragSplitBox = n.rect
			return
		}
	}
	p := a.paneAt(ev.X, ev.Y)
	if p == nil {
		changed := a.setPreview("")
		if a.hoverPane != nil && a.hoverPane.hover.Valid {
			a.hoverPane.hover = render.Selection{}
			changed = true
		}
		if changed {
			a.redraw()
		}
		return
	}
	if a.active() != p {
		a.tabs[a.activeTab].active = p
		a.window.SetTitle(a.currentTitle())
		a.redraw()
	}
	if ev.Action == platform.MousePress && ev.Button >= 1 && ev.Button <= 3 {
		a.mouseGrab = p
	}
	a.handleTerminalMouse(p, a.paneLocal(p, ev))
}

func (a *App) paneLocal(p *pane, ev platform.Event) platform.Event {
	ev.X -= p.rect.Min.X
	ev.Y -= p.rect.Min.Y
	return ev
}

func (a *App) paneAt(x, y int) *pane {
	if len(a.tabs) == 0 {
		return nil
	}
	var ps []*pane
	leaves(a.visibleRoot(), &ps)
	for _, p := range ps {
		if image.Pt(x, y).In(p.rect) {
			return p
		}
	}
	return nil
}
