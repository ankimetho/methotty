package app

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"methotty/config"
	"methotty/platform"
	"methotty/render"
)

// Links are underlined under the pointer and opened by click or Ctrl+click,
// depending on the [links] settings. Recognized, in this order:
//
//   - OSC 8 hyperlinks written by programs such as "ls --hyperlink=auto"
//   - URLs in the text: http, https, ftp, file, mailto and www.
//   - absolute and ~/ paths, and paths relative to the shell's directory,
//     optionally followed by :line or :line:col as in compiler output
//
// A path is only a link if the file exists. Relative paths are resolved
// against the directory the shell reported with OSC 7 for that output
// line, then against the foreground process's current directory. Output
// from another host (OSC 7 with a foreign host name) has no path links.
// The existence check runs in the background so a slow network mount
// cannot freeze the window.
//
// Only the schemes in openSchemes are opened, so text from a remote host
// cannot launch arbitrary URL handlers.

var (
	urlPattern  = regexp.MustCompile(`(?i)(?:\b(?:https?|ftp|file)://|\bmailto:|\bwww\.)[^\s<>"'` + "`" + `]+`)
	pathPattern = regexp.MustCompile(`(?:^|[\s'"(\[=,])((?:~/|\.\.?/|/)?[\w.+@%~-][\w./+@%~-]*)(?::(\d+))?(?::(\d+))?`)
	openSchemes = map[string]bool{"http": true, "https": true, "ftp": true, "file": true, "mailto": true}
)

const pathCacheTTL = 10 * time.Second

// linkTarget is a link under the pointer: the cells it covers and what to
// open. For paths, candidates lists the absolute paths to try in order.
type linkTarget struct {
	span       render.Selection
	url        string
	candidates []string
	line, col  int
}

func (l linkTarget) isPath() bool { return len(l.candidates) > 0 }

type pathResult struct {
	key      string
	checked  map[string]bool // candidate -> exists
	open     *linkTarget     // open the first existing candidate, if set
	existing string
}

type pathEntry struct {
	exists bool
	at     time.Time
}

// logicalLine joins a line with its soft-wrapped neighbours. It returns the
// text and the cell position of every rune.
func (p *pane) logicalLine(line int) (string, []render.Position) {
	first, last := line, line
	for first > 0 {
		if _, wrapped := p.term.LineAt(first - 1); !wrapped {
			break
		}
		first--
	}
	for last+1 < p.term.LineCount() {
		if _, wrapped := p.term.LineAt(last); !wrapped {
			break
		}
		last++
	}
	var b strings.Builder
	var pos []render.Position
	for l := first; l <= last; l++ {
		cells, _ := p.term.LineAt(l)
		for col, c := range cells {
			if c.IsWideCont() {
				continue
			}
			r := c.Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
			pos = append(pos, render.Position{Line: l, Col: col})
		}
	}
	return b.String(), pos
}

func localHost(host string) bool {
	if host == "" || host == "localhost" {
		return true
	}
	name, err := os.Hostname()
	return err == nil && strings.EqualFold(host, name)
}

// pathCandidates returns where a path found on a line may live, or nil if
// paths on that line must not be opened.
func (p *pane) pathCandidates(text string, line int, cfg config.Links) []string {
	host, dir, reported := p.term.DirAt(line)
	if reported && !localHost(host) {
		return nil
	}
	switch {
	case strings.HasPrefix(text, "~/"):
		if !cfg.Paths {
			return nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		return []string{filepath.Join(home, text[2:])}
	case strings.HasPrefix(text, "/"):
		if !cfg.Paths || len(text) < 2 {
			return nil
		}
		return []string{filepath.Clean(text)}
	}
	// Relative: a bare word is only a candidate with a directory part or an
	// extension, so ordinary words are not checked against the disk.
	if !cfg.Relative || !strings.ContainsAny(text, "/.") || strings.Trim(text, ".") == "" {
		return nil
	}
	var dirs []string
	if reported {
		dirs = append(dirs, dir)
	}
	if p.session != nil {
		if cwd, ok := p.session.ForegroundDir(); ok && !slices.Contains(dirs, cwd) {
			dirs = append(dirs, cwd)
		}
	}
	out := make([]string, 0, len(dirs))
	for _, d := range dirs {
		out = append(out, filepath.Join(d, text))
	}
	return out
}

func (p *pane) linkAt(at render.Position, cfg config.Links) (linkTarget, bool) {
	cells, _ := p.term.LineAt(at.Line)
	if at.Col < 0 || at.Col >= len(cells) {
		return linkTarget{}, false
	}
	if id := cells[at.Col].Link; id != 0 && cfg.Hyperlinks {
		start, end := at.Col, at.Col+1
		for start > 0 && cells[start-1].Link == id {
			start--
		}
		for end < len(cells) && cells[end].Link == id {
			end++
		}
		return linkTarget{
			span: render.Selection{Start: render.Position{Line: at.Line, Col: start}, End: render.Position{Line: at.Line, Col: end}, Valid: true},
			url:  p.term.LinkURL(id),
		}, true
	}
	if !cfg.URLs && !cfg.Paths && !cfg.Relative {
		return linkTarget{}, false
	}
	text, pos := p.logicalLine(at.Line)
	k := slices.Index(pos, at)
	if k < 0 && cells[at.Col].IsWideCont() {
		k = slices.Index(pos, render.Position{Line: at.Line, Col: at.Col - 1})
	}
	if k < 0 {
		return linkTarget{}, false
	}
	// Byte offset of the rune under the pointer.
	offset := 0
	for range k {
		_, n := utf8.DecodeRuneInString(text[offset:])
		offset += n
	}
	span := func(from, to int) render.Selection {
		first := utf8.RuneCountInString(text[:from])
		last := first + utf8.RuneCountInString(text[from:to]) - 1
		end := pos[last]
		end.Col++
		if c, _ := p.term.LineAt(end.Line); end.Col < len(c) && c[end.Col].IsWideCont() {
			end.Col++
		}
		return render.Selection{Start: pos[first], End: end, Valid: true}
	}
	for _, m := range urlPattern.FindAllStringIndex(text, -1) {
		from, to := m[0], trimLinkEnd(text, m[0], m[1])
		if offset < from || offset >= to {
			continue
		}
		if !cfg.URLs {
			return linkTarget{}, false
		}
		u := text[from:to]
		if strings.HasPrefix(strings.ToLower(u), "www.") {
			u = "https://" + u
		}
		return linkTarget{span: span(from, to), url: u}, true
	}
	for _, m := range pathPattern.FindAllStringSubmatchIndex(text, -1) {
		from, to := m[2], trimLinkEnd(text, m[2], m[3])
		end := to
		var line, col int
		if m[4] >= 0 && to == m[3] {
			line, _ = strconv.Atoi(text[m[4]:m[5]])
			end = m[5]
			if m[6] >= 0 {
				col, _ = strconv.Atoi(text[m[6]:m[7]])
				end = m[7]
			}
		}
		if offset < from || offset >= end {
			continue
		}
		candidates := p.pathCandidates(text[from:to], pos[0].Line, cfg)
		if len(candidates) == 0 {
			return linkTarget{}, false
		}
		return linkTarget{span: span(from, end), candidates: candidates, line: line, col: col}, true
	}
	return linkTarget{}, false
}

// trimLinkEnd drops punctuation that usually ends a sentence rather than a
// link. A closing parenthesis stays if the link contains an opening one.
func trimLinkEnd(text string, from, to int) int {
	for to > from {
		c := text[to-1]
		if strings.IndexByte(".,;:!?'\"", c) >= 0 ||
			c == ')' && !strings.Contains(text[from:to-1], "(") ||
			c == ']' && !strings.Contains(text[from:to-1], "[") {
			to--
			continue
		}
		break
	}
	return to
}

// safeURL returns the URL to open, or "" if it must not be opened.
func safeURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || !openSchemes[strings.ToLower(u.Scheme)] {
		return ""
	}
	if strings.EqualFold(u.Scheme, "file") {
		// OSC 8 file links carry the host name; foreign hosts are not local
		// files, and xdg-open expects no host for local ones.
		if !localHost(u.Host) {
			return ""
		}
		u.Host = ""
	}
	return u.String()
}

// localFile returns the path of a file:// URL on this host, or "".
func localFile(raw string) string {
	target := safeURL(raw)
	if !strings.HasPrefix(target, "file:") {
		return ""
	}
	u, err := url.Parse(target)
	if err != nil {
		return ""
	}
	return u.Path
}

// splitCommand splits a command line at blanks, honouring '…' and "…"
// quotes. No shell is involved, so substituted values cannot inject
// commands.
func splitCommand(s string) []string {
	var args []string
	var cur strings.Builder
	quote, inArg := rune(0), false
	for _, r := range s {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '\'' || r == '"':
			quote, inArg = r, true
		case r == ' ' || r == '\t':
			if inArg {
				args = append(args, cur.String())
				cur.Reset()
				inArg = false
			}
		default:
			cur.WriteRune(r)
			inArg = true
		}
	}
	if inArg {
		args = append(args, cur.String())
	}
	return args
}

// expandCommand fills in placeholders, or appends target if there are none.
func expandCommand(template string, values map[string]string, target string) []string {
	args := splitCommand(template)
	used := false
	for i, arg := range args {
		for key, value := range values {
			if strings.Contains(arg, "{"+key+"}") {
				arg = strings.ReplaceAll(arg, "{"+key+"}", value)
				used = true
			}
		}
		args[i] = arg
	}
	if !used {
		args = append(args, target)
	}
	return args
}

// startCommand runs a program in its own session so it neither blocks the
// terminal nor receives its signals.
var startCommand = func(args []string) error {
	if len(args) == 0 {
		return nil
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (a *App) openURL(raw string) {
	target := safeURL(raw)
	if target == "" {
		return
	}
	if strings.HasPrefix(target, "file:") {
		if u, err := url.Parse(target); err == nil {
			a.openPath(u.Path, 0, 0)
			return
		}
	}
	command := a.config.Links.URLCommand
	if command == "" {
		command = "xdg-open"
	}
	_ = startCommand(expandCommand(command, map[string]string{"url": target}, target))
}

func (a *App) openPath(path string, line, col int) {
	command := a.config.Links.FileCommand
	if command == "" {
		_ = startCommand([]string{"xdg-open", path})
		return
	}
	values := map[string]string{
		"path": path,
		"line": strconv.Itoa(max(1, line)),
		"col":  strconv.Itoa(max(1, col)),
		"url":  (&url.URL{Scheme: "file", Path: path}).String(),
	}
	_ = startCommand(expandCommand(command, values, path))
}

// knownPath returns the first existing candidate and whether all
// candidates up to it are known to the cache.
func (a *App) knownPath(candidates []string) (existing string, known bool) {
	now := time.Now()
	for _, c := range candidates {
		e, ok := a.pathCache[c]
		if !ok || now.Sub(e.at) > pathCacheTTL {
			return "", false
		}
		if e.exists {
			return c, true
		}
	}
	return "", true
}

// checkPaths stats candidates in the background. The result arrives in
// the main loop through handlePathResult.
func (a *App) checkPaths(candidates []string, open *linkTarget) {
	if a.pathResults == nil {
		a.pathResults = make(chan pathResult, 16)
	}
	if a.pathPending == nil {
		a.pathPending = make(map[string]bool)
	}
	key := strings.Join(candidates, "\x00")
	if open == nil && a.pathPending[key] {
		return
	}
	a.pathPending[key] = true
	results, stop := a.pathResults, a.stop
	go func() {
		r := pathResult{key: key, checked: make(map[string]bool), open: open}
		for _, c := range candidates {
			_, err := os.Stat(c)
			r.checked[c] = err == nil
			if err == nil {
				r.existing = c
				break
			}
		}
		select {
		case results <- r:
		case <-stop:
		}
	}()
}

func (a *App) handlePathResult(r pathResult) {
	if a.pathCache == nil || len(a.pathCache) > 4096 {
		a.pathCache = make(map[string]pathEntry)
	}
	now := time.Now()
	for c, exists := range r.checked {
		a.pathCache[c] = pathEntry{exists: exists, at: now}
	}
	delete(a.pathPending, r.key)
	if r.open != nil && r.existing != "" {
		a.openPath(r.existing, r.open.line, r.open.col)
	}
	if p := a.hoverPane; p != nil && a.containsPane(p) && a.updateHover(p, a.hoverPos, a.hoverMods, true) {
		a.redraw()
	}
}

// openLinkAt opens the link at pos and reports whether there was one.
func (a *App) openLinkAt(p *pane, pos render.Position) bool {
	link, ok := p.linkAt(pos, a.config.Links)
	if !ok {
		return false
	}
	if !link.isPath() {
		a.openURL(link.url)
		return true
	}
	existing, known := a.knownPath(link.candidates)
	switch {
	case known && existing == "":
		return false // not a file: let the click select text
	case known:
		a.openPath(existing, link.line, link.col)
	default:
		a.checkPaths(link.candidates, &link)
	}
	return true
}

// updateHover underlines the link under the pointer and returns whether the
// display changed.
func (a *App) updateHover(p *pane, pos render.Position, mods platform.Modifiers, inside bool) bool {
	a.hoverPos, a.hoverMods = pos, mods
	var hover render.Selection
	cfg := a.config.Links
	underline := cfg.Open != config.LinkOpenOff && cfg.Underline != config.LinkUnderlineNever &&
		(cfg.Underline != config.LinkUnderlineCtrl || mods&platform.ModCtrl != 0)
	previewPath := ""
	if inside && (underline || cfg.ImagePreview) {
		if link, ok := p.linkAt(pos, cfg); ok {
			valid, file := false, ""
			if !link.isPath() {
				valid, file = true, localFile(link.url)
			} else if existing, known := a.knownPath(link.candidates); !known {
				a.checkPaths(link.candidates, nil)
			} else if existing != "" {
				valid, file = true, existing
			}
			if valid && underline {
				hover = link.span
			}
			if cfg.ImagePreview && file != "" && isImageFile(file) {
				previewPath = file
			}
		}
	}
	changed := a.setPreview(previewPath)
	if a.hoverPane != nil && a.hoverPane != p {
		changed = changed || a.hoverPane.hover.Valid
		a.hoverPane.hover = render.Selection{}
	}
	a.hoverPane = p
	if hover != p.hover {
		p.hover = hover
		changed = true
	}
	return changed
}
