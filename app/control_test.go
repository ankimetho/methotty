package app

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestControlRequestValidate(t *testing.T) {
	dir := t.TempDir()
	ok := controlRequest{Version: 1, Action: "open-tab", Name: "projekt · claude", Dir: dir, Command: []string{"claude", "chat"}}
	if err := ok.validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*controlRequest){
		"version":      func(r *controlRequest) { r.Version = 2 },
		"action":       func(r *controlRequest) { r.Action = "close-tab" },
		"empty name":   func(r *controlRequest) { r.Name = "" },
		"long name":    func(r *controlRequest) { r.Name = strings.Repeat("x", 65) },
		"control char": func(r *controlRequest) { r.Name = "a\x1bb" },
		"no command":   func(r *controlRequest) { r.Command = nil },
		"empty exe":    func(r *controlRequest) { r.Command = []string{""} },
		"NUL argument": func(r *controlRequest) { r.Command = []string{"sh", "a\x00b"} },
		"relative dir": func(r *controlRequest) { r.Dir = "tmp" },
		"missing dir":  func(r *controlRequest) { r.Dir = filepath.Join(dir, "missing") },
		"many args":    func(r *controlRequest) { r.Command = make([]string, maxControlArgs+1); r.Command[0] = "x" },
	} {
		r := ok
		r.Command = append([]string(nil), ok.Command...)
		change(&r)
		if err := r.validate(); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func controlCall(t *testing.T, path, request string) controlReply {
	t.Helper()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte(request + "\n")); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		t.Fatalf("no reply: %v", err)
	}
	var r controlReply
	if err := json.Unmarshal(line, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestControlSocket(t *testing.T) {
	runtime := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	stop := make(chan struct{})
	defer close(stop)
	c, err := startControl(stop)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	for path, want := range map[string]os.FileMode{filepath.Join(runtime, "methotty"): 0o700, c.path: 0o600} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("%s: mode %v, want %v (%v)", path, info.Mode().Perm(), want, err)
		}
	}
	// Play the event loop.
	go func() {
		for job := range c.jobs {
			job.reply <- controlReply{OK: true, Existing: job.req.Name == "da"}
		}
	}()
	r := controlCall(t, c.path, `{"version":1,"action":"open-tab","name":"da","command":["sh"],"reuse":true}`)
	if !r.OK || !r.Existing {
		t.Fatalf("reply = %+v", r)
	}
	if r := controlCall(t, c.path, `{"version":1`); r.OK || r.Error != "invalid JSON" {
		t.Fatalf("broken JSON: %+v", r)
	}
	if r := controlCall(t, c.path, `{"version":1,"action":"open-tab","name":"x","command":[]}`); r.OK || r.Error == "" {
		t.Fatalf("invalid request: %+v", r)
	}
	big := `{"version":1,"action":"open-tab","name":"x","command":["` + strings.Repeat("a", maxControlRequest) + `"]}`
	if r := controlCall(t, c.path, big); r.OK {
		t.Fatalf("oversized request accepted: %+v", r)
	}
	close(c.jobs)
}

func TestControlRejectsSharedDirectory(t *testing.T) {
	runtime := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	if err := os.Mkdir(filepath.Join(runtime, "methotty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if c, err := startControl(make(chan struct{})); err == nil {
		c.close()
		t.Fatal("expected an error for a group/world readable directory")
	}
}

func TestOpenControlTab(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	a, _ := drawingApp(t)
	a.config = Config{Restore: true, Scrollback: 100, Shell: "/bin/sh", Dir: t.TempDir()}
	a.stop = make(chan struct{})
	a.ptyEvents = make(chan ptyEvent, 128)
	defer close(a.stop)
	defer a.closeAll()
	a.tabs[0].name = "Shell"

	dir := t.TempDir()
	req := controlRequest{Version: 1, Action: "open-tab", Name: "projekt · pi", Dir: dir, Command: []string{"/bin/sh", "-c", "sleep 5"}, Reuse: true}
	if r := a.openControlTab(req); !r.OK || r.Existing {
		t.Fatalf("first open: %+v", r)
	}
	if len(a.tabs) != 2 || a.activeTab != 1 || a.tabs[1].name != "projekt · pi" || !a.tabs[1].command {
		t.Fatalf("tabs = %d, active = %d", len(a.tabs), a.activeTab)
	}
	a.activeTab = 0
	if r := a.openControlTab(req); !r.OK || !r.Existing || len(a.tabs) != 2 || a.activeTab != 1 {
		t.Fatalf("reuse: %+v, tabs = %d, active = %d", r, len(a.tabs), a.activeTab)
	}
	req.Reuse = false
	if r := a.openControlTab(req); !r.OK || r.Existing || len(a.tabs) != 3 {
		t.Fatalf("without reuse: %+v, tabs = %d", r, len(a.tabs))
	}
	if r := a.openControlTab(controlRequest{Version: 1, Action: "open-tab", Name: "x", Command: []string{"/does/not/exist"}}); r.OK {
		t.Fatal("missing program accepted")
	}

	// Command tabs are not restored; the active index follows the saved tabs.
	s := a.snapshot()
	if len(s.Tabs) != 1 || s.Tabs[0].Name != "Shell" || s.Active != 0 {
		t.Fatalf("snapshot = %+v", s)
	}
	a.tabs = a.tabs[1:2]
	a.activeTab = 0
	if s := a.snapshot(); len(s.Tabs) != 1 || s.Tabs[0].Name != "" || s.validate() != nil {
		t.Fatalf("only command tabs: %+v", s)
	}
}
