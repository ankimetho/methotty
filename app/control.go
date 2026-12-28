package app

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// Control socket: programs running inside MethoTTY (found via $METHOTTY_SOCKET)
// can open a named tab running a command, or focus that tab if it exists.
// One JSON request per connection, one JSON reply line.
//
//	{"version":1,"action":"open-tab","name":"projekt · claude","dir":"/abs","command":["claude"],"reuse":true}
//	{"ok":true,"existing":false}
//
// The socket lives in a 0700 directory under $XDG_RUNTIME_DIR, is 0600 and
// only accepts peers with MethoTTY's own uid. Requests are validated on the
// connection goroutine and executed on the event loop.

const (
	controlEnv        = "METHOTTY_SOCKET"
	maxControlRequest = 64 << 10
	maxControlArgs    = 64
	maxControlArg     = 4096
	maxControlTabs    = 64
	controlTimeout    = 5 * time.Second
	controlBacklog    = 8 // requests queued for the event loop
)

type controlRequest struct {
	Version int      `json:"version"`
	Action  string   `json:"action"`
	Name    string   `json:"name"`
	Dir     string   `json:"dir"`
	Command []string `json:"command"`
	Reuse   bool     `json:"reuse"`
}

type controlReply struct {
	OK       bool   `json:"ok"`
	Existing bool   `json:"existing,omitempty"`
	Error    string `json:"error,omitempty"`
}

type controlJob struct {
	req   controlRequest
	reply chan controlReply // buffered (1); the loop never blocks on it
}

type controlServer struct {
	listener *net.UnixListener
	path     string
	jobs     chan controlJob
}

// startControl listens on $XDG_RUNTIME_DIR/methotty/<pid>.sock. Without a
// runtime directory MethoTTY runs without the socket.
func startControl(stop <-chan struct{}) (*controlServer, error) {
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" || !filepath.IsAbs(base) {
		return nil, errors.New("XDG_RUNTIME_DIR not set")
	}
	dir := filepath.Join(base, "methotty")
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	// The directory may predate us: insist on our own 0700 directory.
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || int(st.Uid) != os.Getuid() || info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s: not a private directory", dir)
	}
	path := filepath.Join(dir, strconv.Itoa(os.Getpid())+".sock")
	_ = os.Remove(path) // stale socket of a crashed process with a reused pid
	old := syscall.Umask(0o177)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	syscall.Umask(old)
	if err != nil {
		return nil, err
	}
	l.SetUnlinkOnClose(true)
	c := &controlServer{listener: l, path: path, jobs: make(chan controlJob, controlBacklog)}
	go c.accept(stop)
	return c, nil
}

func (c *controlServer) close() {
	if c != nil {
		c.listener.Close()
	}
}

func (c *controlServer) accept(stop <-chan struct{}) {
	for {
		conn, err := c.listener.AcceptUnix()
		if err != nil {
			return // closed
		}
		go c.serve(conn, stop)
	}
}

func (c *controlServer) serve(conn *net.UnixConn, stop <-chan struct{}) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(controlTimeout))
	reply := func(r controlReply) {
		data, _ := json.Marshal(r)
		_, _ = conn.Write(append(data, '\n'))
	}
	if uid, err := peerUID(conn); err != nil || uid != os.Getuid() {
		slog.Warn("control: rejected peer", "error", err)
		return
	}
	line, err := bufio.NewReader(&limitedReader{conn, maxControlRequest}).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		reply(controlReply{Error: "no request"})
		return
	}
	var req controlRequest
	if err := json.Unmarshal(line, &req); err != nil {
		reply(controlReply{Error: "invalid JSON"})
		return
	}
	if err := req.validate(); err != nil {
		reply(controlReply{Error: err.Error()})
		return
	}
	job := controlJob{req: req, reply: make(chan controlReply, 1)}
	select {
	case c.jobs <- job:
	case <-stop:
		return
	default:
		reply(controlReply{Error: "busy"})
		return
	}
	select {
	case r := <-job.reply:
		reply(r)
	case <-stop:
	case <-time.After(controlTimeout):
	}
}

func peerUID(conn *net.UnixConn) (int, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return -1, err
	}
	var cred *syscall.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return -1, err
	}
	if credErr != nil {
		return -1, credErr
	}
	return int(cred.Uid), nil
}

// limitedReader fails instead of silently truncating an oversized request.
type limitedReader struct {
	r interface{ Read([]byte) (int, error) }
	n int
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, errors.New("request too large")
	}
	if len(p) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= n
	return n, err
}

func (r controlRequest) validate() error {
	switch {
	case r.Version != 1:
		return errors.New("unsupported version")
	case r.Action != "open-tab":
		return errors.New("unknown action")
	case r.Name == "" || utf8.RuneCountInString(r.Name) > 64 || !utf8.ValidString(r.Name) || strings.IndexFunc(r.Name, unicode.IsControl) >= 0:
		return errors.New("name must be 1-64 printable characters")
	case len(r.Command) == 0 || len(r.Command) > maxControlArgs || r.Command[0] == "":
		return errors.New("command missing or too long")
	case r.Dir != "" && (!filepath.IsAbs(r.Dir) || strings.ContainsRune(r.Dir, 0)):
		return errors.New("dir must be absolute")
	}
	for _, arg := range r.Command {
		if len(arg) > maxControlArg || strings.ContainsRune(arg, 0) || !utf8.ValidString(arg) {
			return errors.New("invalid command argument")
		}
	}
	if r.Dir != "" {
		if info, err := os.Stat(r.Dir); err != nil || !info.IsDir() {
			return errors.New("dir does not exist")
		}
	}
	return nil
}

// handleControl runs on the event loop.
func (a *App) handleControl(job controlJob) {
	job.reply <- a.openControlTab(job.req)
}

func (a *App) openControlTab(req controlRequest) controlReply {
	if req.Reuse {
		for i, tb := range a.tabs {
			if tb.name == req.Name {
				a.activeTab = i
				a.layout()
				a.window.SetTitle(a.currentTitle())
				a.redraw()
				return controlReply{OK: true, Existing: true}
			}
		}
	}
	if len(a.tabs) >= maxControlTabs {
		return controlReply{Error: "too many tabs"}
	}
	p, err := a.startCommandPane(80, 24, req.Dir, req.Command[0], req.Command[1:])
	if err != nil {
		slog.Warn("control: cannot start command", "error", err)
		return controlReply{Error: "cannot start command: " + err.Error()}
	}
	a.addTab(p)
	tb := a.tabs[len(a.tabs)-1]
	tb.name = req.Name
	tb.command = true
	a.window.SetTitle(a.currentTitle())
	return controlReply{OK: true}
}
