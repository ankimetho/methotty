package app

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"methotty/config"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The state file is data only. Optional scrollback is plain display text,
// never input to a shell or the terminal parser.
type sessionLayout struct {
	Version int        `json:"version"`
	Active  int        `json:"active"`
	Tabs    []savedTab `json:"tabs"`
}
type savedTab struct {
	Name      string     `json:"name,omitempty"`
	Active    int        `json:"active"` // leaf index in display order
	Maximized bool       `json:"maximized,omitempty"`
	Root      *savedNode `json:"root"`
}
type savedNode struct {
	Dir      string     `json:"dir,omitempty"`
	History  string     `json:"history,omitempty"`
	Vertical bool       `json:"vertical,omitempty"`
	Ratio    float64    `json:"ratio,omitempty"`
	First    *savedNode `json:"first,omitempty"`
	Second   *savedNode `json:"second,omitempty"`
}

const maxSessionPanes = 32
const maxSessionBytes = 1 << 20
const maxHistoryBytes = 768 << 10 // shared across panes, before JSON escaping

func (c Config) sessionPath() (string, error) {
	if !c.Restore || c.ExplicitCommand || len(c.Args) != 0 {
		return "", nil
	}
	state := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(state) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		state = filepath.Join(home, ".local", "state")
	}
	path, err := filepath.Abs(c.ConfigPath)
	if err != nil {
		return "", err
	}
	id := sha256.Sum256([]byte(path))
	return filepath.Join(config.AppDir(state), fmt.Sprintf("session-%x.json", id[:12])), nil
}

func (a *App) snapshot() sessionLayout {
	s := sessionLayout{Version: 1}
	remaining := maxHistoryBytes
	for i, tb := range a.tabs {
		// Tabs from the control socket run a specific program; restoring
		// them as plain shells under the same name would mislead the caller.
		if tb.command {
			continue
		}
		if i <= a.activeTab {
			s.Active = len(s.Tabs)
		}
		tab := savedTab{Name: tb.name, Maximized: tb.maximized}
		index := 0
		var save func(*node) *savedNode
		save = func(n *node) *savedNode {
			if n.pane == nil {
				return &savedNode{Vertical: n.vertical, Ratio: n.ratio, First: save(n.first), Second: save(n.second)}
			}
			if n.pane == tb.active {
				tab.Active = index
			}
			index++
			leaf := &savedNode{}
			if a.config.Restore && a.config.SaveHistory && remaining > 0 {
				leaf.History = n.pane.term.ExportHistory(remaining)
				remaining -= len(leaf.History)
			}
			if n.pane.session != nil {
				if dir, ok := n.pane.session.ForegroundDir(); ok && filepath.IsAbs(dir) && utf8.ValidString(dir) && !strings.HasSuffix(dir, " (deleted)") {
					leaf.Dir = dir
				}
			}
			return leaf
		}
		tab.Root = save(tb.root)
		s.Tabs = append(s.Tabs, tab)
	}
	if len(s.Tabs) == 0 {
		s.Tabs = []savedTab{{Root: &savedNode{}}}
	}
	return s
}

// Validate the entire tree before starting any process. A corrupt state file
// must not start unbounded numbers of shells or produce a half-built tab.
func (s sessionLayout) validate() error {
	if s.Version != 1 || s.Active < 0 || s.Active >= len(s.Tabs) || len(s.Tabs) > maxSessionPanes {
		return errors.New("invalid session version, tab count or active tab")
	}
	total := 0
	var check func(*savedNode, int) bool
	check = func(n *savedNode, depth int) bool {
		if n == nil || depth > maxSessionPanes {
			return false
		}
		if n.First == nil && n.Second == nil {
			total++
			return total <= maxSessionPanes && n.Ratio == 0 && !n.Vertical && (n.Dir == "" || filepath.IsAbs(n.Dir) && !strings.ContainsRune(n.Dir, 0))
		}
		return n.Dir == "" && n.Ratio >= 0.15 && n.Ratio <= 0.85 && check(n.First, depth+1) && check(n.Second, depth+1)
	}
	for _, tb := range s.Tabs {
		before := total
		if !check(tb.Root, 1) || tb.Active < 0 || tb.Active >= total-before || tb.Maximized && total-before == 1 || utf8.RuneCountInString(tb.Name) > 64 || strings.IndexFunc(tb.Name, unicode.IsControl) >= 0 {
			return fmt.Errorf("invalid session layout (maximum %d panes)", maxSessionPanes)
		}
	}
	return nil
}

func readSession(path string) (sessionLayout, error) {
	var s sessionLayout
	f, err := os.Open(path)
	if err != nil {
		return s, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSessionBytes+1))
	if err != nil {
		return s, err
	}
	if len(data) > maxSessionBytes {
		return s, errors.New("session file too large")
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, err
	}
	return s, s.validate()
}

func (n *savedNode) withoutHistory() *savedNode {
	if n == nil {
		return nil
	}
	copy := *n
	copy.History = ""
	copy.First, copy.Second = n.First.withoutHistory(), n.Second.withoutHistory()
	return &copy
}

func writeSession(path string, s sessionLayout) error {
	if len(s.Tabs) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := s.validate(); err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if len(data) > maxSessionBytes {
		// JSON escaping can expand even a bounded snapshot. Prefer a usable
		// layout to writing a file the next startup would reject.
		s.Tabs = slices.Clone(s.Tabs)
		for i, tab := range s.Tabs {
			s.Tabs[i].Root = tab.Root.withoutHistory()
		}
		data, err = json.Marshal(s)
		if err != nil {
			return err
		}
		if len(data) > maxSessionBytes {
			return errors.New("session layout too large")
		}
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".session-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func (a *App) saveSession() {
	path, err := a.config.sessionPath()
	if err == nil && path != "" {
		err = writeSession(path, a.snapshot())
	}
	if err != nil {
		slog.Warn("cannot save session", "error", err)
	}
}

func (a *App) startTabs() error {
	path, err := a.config.sessionPath()
	var s sessionLayout
	if err == nil && path != "" {
		s, err = readSession(path)
	}
	if err != nil && !os.IsNotExist(err) {
		slog.Warn("cannot restore session, starting fresh", "error", err)
	}
	if err != nil || len(s.Tabs) == 0 {
		s = sessionLayout{Version: 1, Tabs: []savedTab{{Root: &savedNode{}}}}
	}
	var started []*pane
	remaining := maxHistoryBytes
	history := make(map[*pane]string)
	var build func(*savedNode) (*node, error)
	build = func(n *savedNode) (*node, error) {
		if n.First == nil {
			dir := a.config.Dir
			if n.Dir != "" && !a.config.Overrides["dir"] {
				if info, err := os.Stat(n.Dir); err == nil && info.IsDir() {
					dir = n.Dir
				}
			}
			p, err := a.startPane(80, 24, dir)
			if err != nil && dir != a.config.Dir {
				p, err = a.startPane(80, 24, a.config.Dir)
			}
			if err != nil {
				return nil, err
			}
			if a.config.SaveHistory && n.History != "" && len(n.History) <= remaining {
				history[p] = n.History
				remaining -= len(n.History)
			}
			started = append(started, p)
			return &node{pane: p}, nil
		}
		left, err := build(n.First)
		if err != nil {
			return nil, err
		}
		right, err := build(n.Second)
		if err != nil {
			return nil, err
		}
		return &node{vertical: n.Vertical, ratio: n.Ratio, first: left, second: right}, nil
	}
	for _, saved := range s.Tabs {
		base := len(started)
		root, err := build(saved.Root)
		if err != nil {
			for _, p := range started {
				closePaneResources(p)
			}
			return err
		}
		a.tabs = append(a.tabs, &tab{name: saved.Name, root: root, active: started[base+saved.Active], maximized: saved.Maximized})
	}
	a.activeTab = s.Active
	if len(history) != 0 {
		// Size visible panes first: initial width reflow could otherwise pull
		// restored rows onto a fresh shell's screen.
		if a.frame != nil {
			a.layout()
		}
		for p, text := range history {
			p.term.RestoreHistory(text)
		}
	}
	return nil
}
