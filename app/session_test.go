package app

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"methotty/vt"
)

func TestSessionRoundTrip(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	a, _ := drawingApp(t)
	a.config = Config{Restore: true, ConfigPath: "profiles/work.ini", Shell: "/bin/sh", Dir: t.TempDir(), Env: []string{"PATH=/bin:/usr/bin", "TERM=xterm-256color"}}
	a.stop = make(chan struct{})
	a.ptyEvents = make(chan ptyEvent, 128)
	defer close(a.stop)
	path, err := a.config.sessionPath()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	want := sessionLayout{Version: 1, Active: 1, Tabs: []savedTab{
		{Root: &savedNode{Dir: a.config.Dir}},
		{Name: "Büro", Active: 1, Maximized: true, Root: &savedNode{Vertical: true, Ratio: .35, First: &savedNode{Dir: a.config.Dir}, Second: &savedNode{Dir: dir}}},
	}}
	if err := writeSession(path, want); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("bad state file permissions: %v, %v", info, err)
	}
	a.tabs = nil
	if err := a.startTabs(); err != nil {
		t.Fatal(err)
	}
	defer a.closeAll()
	if len(a.tabs) != 2 || a.active() != a.tabs[1].root.second.pane || !a.tabs[1].maximized {
		t.Fatal("layout or focus lost")
	}
	a.saveSession()
	got, err := readSession(path)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip: %+v, %v", got, err)
	}
	if err := writeSession(path, sessionLayout{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("last closed tab reappears")
	}
}

func TestSessionHistory(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	a, _ := drawingApp(t)
	a.config = Config{Restore: true, Scrollback: 100, Shell: "/bin/sh", Dir: t.TempDir()}
	a.stop = make(chan struct{})
	a.ptyEvents = make(chan ptyEvent, 128)
	defer close(a.stop)
	path, err := a.config.sessionPath()
	if err != nil {
		t.Fatal(err)
	}
	a.active().term = vt.NewTerminal(20, 1, 100)
	a.active().term.Write([]byte("remember\r\nprivate"))
	if a.snapshot().Tabs[0].Root.History != "" {
		t.Fatal("history saved without opt-in")
	}
	a.config.SaveHistory = true
	a.config.Restore = false
	if a.snapshot().Tabs[0].Root.History != "" {
		t.Fatal("history saved without restore")
	}
	a.config.Restore = true
	a.saveSession()
	a.tabs = nil
	for _, enabled := range []bool{false, true} {
		a.config.SaveHistory = enabled
		if err := a.startTabs(); err != nil {
			t.Fatal(err)
		}
		got := a.active().term.ExportHistory(100)
		a.closeAll()
		if enabled && got != "remember\n" || !enabled && got != "" {
			t.Fatalf("enabled=%v, restored %q", enabled, got)
		}
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("history permissions: %v, %v", info, err)
	}
}

func TestCorruptSessionHistory(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	a, _ := drawingApp(t)
	a.config = Config{Restore: true, SaveHistory: true, Scrollback: 100, Shell: "/bin/sh"}
	a.stop = make(chan struct{})
	a.ptyEvents = make(chan ptyEvent, 128)
	defer close(a.stop)
	path, err := a.config.sessionPath()
	if err != nil {
		t.Fatal(err)
	}
	s := sessionLayout{Version: 1, Tabs: []savedTab{
		{Name: "bad", Root: &savedNode{History: "\x1b]0;unexpected\a\n"}},
		{Name: "good", Root: &savedNode{History: "still here\n"}},
	}}
	if err := writeSession(path, s); err != nil {
		t.Fatal(err)
	}
	a.tabs = nil
	if err := a.startTabs(); err != nil {
		t.Fatal(err)
	}
	defer a.closeAll()
	if len(a.tabs) != 2 || a.active().term.ScrollbackLen() != 0 || a.active().term.Title() != "MethoTTY" || a.tabs[1].active.term.ExportHistory(100) != "still here\n" {
		t.Fatal("bad history affected the layout, title or another pane")
	}
}

func TestSessionHistoryBudget(t *testing.T) {
	a := &App{config: Config{Restore: true, SaveHistory: true}}
	for range 2 {
		p := &pane{term: vt.NewTerminal(512, 1, 1000)}
		p.term.Write([]byte(strings.Repeat(strings.Repeat("<", 512)+"\r\n", 1000)))
		a.tabs = append(a.tabs, &tab{root: &node{pane: p}, active: p})
	}
	s := a.snapshot()
	if total := len(s.Tabs[0].Root.History) + len(s.Tabs[1].Root.History); total > maxHistoryBytes || total < maxHistoryBytes-513 {
		t.Fatalf("shared history bytes = %d", total)
	}
	// HTML escaping expands '<' sixfold. Layout must survive the fallback.
	path := filepath.Join(t.TempDir(), "session.json")
	if err := writeSession(path, s); err != nil {
		t.Fatal(err)
	}
	got, err := readSession(path)
	if err != nil || len(got.Tabs) != 2 || got.Tabs[0].Root.History != "" {
		t.Fatalf("layout fallback: %v, %d tabs", err, len(got.Tabs))
	}
}

func TestSessionIsolation(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	c := Config{ConfigPath: "a.ini", Restore: true}
	p, _ := c.sessionPath()
	c.ConfigPath = "b.ini"
	q, _ := c.sessionPath()
	if p == q || !filepath.IsAbs(p) {
		t.Fatal("shared session path")
	}
	for _, cfg := range []Config{{}, {Restore: true, ExplicitCommand: true}, {Restore: true, Args: []string{"-c", "date"}}} {
		if path, err := cfg.sessionPath(); path != "" || err != nil {
			t.Fatalf("unexpected session %q: %v", path, err)
		}
	}
}

func TestInvalidSession(t *testing.T) {
	leaf := &savedNode{}
	for _, tb := range []savedTab{{}, {Root: leaf, Active: 1}, {Root: leaf, Maximized: true}, {Root: &savedNode{Dir: "relative"}}, {Root: &savedNode{Ratio: .5, First: leaf}}, {Root: &savedNode{Ratio: 1, First: leaf, Second: leaf}}, {Root: leaf, Name: "\n"}} {
		s := sessionLayout{Version: 1, Tabs: []savedTab{tb}}
		if s.validate() == nil {
			t.Errorf("accepted %+v", tb)
		}
	}
	s := sessionLayout{Version: 1}
	for range maxSessionPanes + 1 {
		s.Tabs = append(s.Tabs, savedTab{Root: leaf})
	}
	if s.validate() == nil {
		t.Fatal("too many shells")
	}
}
