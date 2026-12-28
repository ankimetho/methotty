// Package pty implements PTY allocation and child-process lifecycle directly
// on top of POSIX/Linux ioctls.
package pty

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type Config struct {
	Shell string
	Args  []string
	Env   []string
	Dir   string
	Cols  int
	Rows  int
}

const (
	maxInputCount = 256
	// Allow a full 16 MiB clipboard paste plus framing and keystrokes.
	maxInputBytes = 16<<20 + 64<<10
)

var (
	ErrInputQueueFull = errors.New("pty: input queue full")
	ErrInputTooLarge  = errors.New("pty: input exceeds queue byte limit")
)

type inputRequest struct {
	data   []byte
	result chan writeResult // nil for asynchronous input
}

type writeResult struct {
	n   int
	err error
}

type Session struct {
	ptmx *os.File
	cmd  *exec.Cmd

	out    chan []byte
	done   chan struct{}
	closed chan struct{}

	closeOnce sync.Once
	mu        sync.Mutex
	exitErr   error

	// Protected by mu. The head stays charged until its write completes.
	inputChanged *sync.Cond
	input        []inputRequest
	inputBytes   int
	inputErr     error
	writerDone   chan struct{}
}

func openPTY() (*os.File, *os.File, error) {
	// NewFile must see O_NONBLOCK to register the master with Go's poller.
	// Otherwise Close cannot interrupt a Linux PTY write stalled in the kernel.
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open /dev/ptmx: %w", err)
	}
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		_ = unix.Close(fd)
		return nil, nil, fmt.Errorf("TIOCSPTLCK: %w", err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		_ = unix.Close(fd)
		return nil, nil, fmt.Errorf("TIOCGPTN: %w", err)
	}
	slavePath := fmt.Sprintf("/dev/pts/%d", n)
	sfd, err := unix.Open(slavePath, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		_ = unix.Close(fd)
		return nil, nil, fmt.Errorf("open %s: %w", slavePath, err)
	}
	return os.NewFile(uintptr(fd), "/dev/ptmx"), os.NewFile(uintptr(sfd), slavePath), nil
}

func Start(cfg Config) (*Session, error) {
	if cfg.Cols < 1 {
		cfg.Cols = 80
	}
	if cfg.Rows < 1 {
		cfg.Rows = 24
	}
	if cfg.Shell == "" {
		cfg.Shell = os.Getenv("SHELL")
		if cfg.Shell == "" {
			cfg.Shell = "/bin/sh"
		}
	}
	master, slave, err := openPTY()
	if err != nil {
		return nil, err
	}
	if err := setWinsize(master, cfg.Cols, cfg.Rows, 0, 0); err != nil {
		_ = master.Close()
		_ = slave.Close()
		return nil, fmt.Errorf("TIOCSWINSZ: %w", err)
	}
	cmd := exec.Command(cfg.Shell, cfg.Args...)
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.Env = cfg.Env
	if cfg.Dir != "" {
		cmd.Dir = cfg.Dir
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		_ = master.Close()
		_ = slave.Close()
		return nil, fmt.Errorf("start %s: %w", cfg.Shell, err)
	}
	_ = slave.Close()
	s := &Session{
		ptmx:       master,
		cmd:        cmd,
		out:        make(chan []byte, 32),
		done:       make(chan struct{}),
		closed:     make(chan struct{}),
		writerDone: make(chan struct{}),
	}
	s.inputChanged = sync.NewCond(&s.mu)
	go s.writeLoop()
	go s.readLoop()
	go func() {
		err := cmd.Wait()
		s.mu.Lock()
		s.exitErr = err
		s.stopInputLocked()
		s.mu.Unlock()
		// A descendant may still hold the slave. Interrupt only writes so
		// readLoop can continue draining the child's final output.
		_ = master.SetWriteDeadline(time.Now())
		close(s.done)
	}()
	return s, nil
}

// Use Control rather than Fd to preserve polling and guard against concurrent Close.
func withFD(f *os.File, fn func(int) error) error {
	conn, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var opErr error
	if err := conn.Control(func(fd uintptr) { opErr = fn(int(fd)) }); err != nil {
		return err
	}
	return opErr
}

func setWinsize(f *os.File, cols, rows, width, height int) error {
	ws := &unix.Winsize{Row: uint16(rows), Col: uint16(cols),
		Xpixel: uint16(min(width, 65535)), Ypixel: uint16(min(height, 65535))}
	return withFD(f, func(fd int) error {
		return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, ws)
	})
}

func (s *Session) readLoop() {
	defer close(s.out)
	buf := make([]byte, 32*1024)
	for {
		n, err := s.ptmx.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			// Coalesce only immediately available bytes. The outer File.Read
			// waits via the poller when this nonblocking drain reaches EAGAIN.
			_ = withFD(s.ptmx, func(fd int) error {
				for len(chunk) < 256*1024 {
					n, err := unix.Read(fd, buf)
					if n <= 0 || err != nil {
						break
					}
					chunk = append(chunk, buf[:n]...)
				}
				return nil
			})
			select {
			case s.out <- chunk:
			case <-s.closed:
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *Session) Output() <-chan []byte { return s.out }
func (s *Session) Done() <-chan struct{} { return s.done }

func (s *Session) PID() int {
	if s.cmd == nil || s.cmd.Process == nil {
		return 0
	}
	return s.cmd.Process.Pid
}

// ForegroundDir returns the working directory of the terminal's foreground
// process group (for example the shell, or the program it is running),
// falling back to the session leader. It reads /proc and is Linux-specific.
func (s *Session) ForegroundDir() (string, bool) {
	var pid int
	err := withFD(s.ptmx, func(fd int) error {
		var err error
		pid, err = unix.IoctlGetInt(fd, unix.TIOCGPGRP)
		return err
	})
	if err != nil || pid <= 0 {
		pid = s.PID()
	}
	if pid <= 0 {
		return "", false
	}
	dir, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid))
	if err != nil {
		return "", false
	}
	return dir, true
}

func (s *Session) ExitErr() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exitErr
}

// Enqueue copies data into the input FIFO without waiting for space or PTY I/O.
// ErrInputTooLarge means the data cannot fit even in an empty queue;
// ErrInputQueueFull means the byte or request budget is currently exhausted.
// Success means accepted, not delivered: shutdown discards pending input
// and subsequent calls return os.ErrClosed.
func (s *Session) Enqueue(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inputErr != nil || len(data) == 0 {
		return s.inputErr
	}
	if len(data) > maxInputBytes {
		return ErrInputTooLarge
	}
	if !s.inputFits(len(data)) {
		return ErrInputQueueFull
	}
	s.pushInput(inputRequest{data: bytes.Clone(data)})
	return nil
}

// Write waits for previously queued input and returns the actual PTY write result.
func (s *Session) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	// Write borrows p until completion, so even an oversized buffer can
	// be written synchronously once the queue is empty.
	for s.inputErr == nil && len(s.input) > 0 && !s.inputFits(len(p)) {
		s.inputChanged.Wait()
	}
	if err := s.inputErr; err != nil {
		s.mu.Unlock()
		return 0, err
	}
	result := make(chan writeResult, 1)
	s.pushInput(inputRequest{data: p, result: result})
	s.mu.Unlock()
	r := <-result
	return r.n, r.err
}

func (s *Session) inputFits(n int) bool {
	return len(s.input) < maxInputCount && n <= maxInputBytes-s.inputBytes
}

func (s *Session) pushInput(req inputRequest) {
	s.input = append(s.input, req)
	s.inputBytes += len(req.data)
	if len(s.input) == 1 {
		s.inputChanged.Signal()
	}
}

func (s *Session) stopInputLocked() {
	s.inputErr = os.ErrClosed
	s.inputChanged.Broadcast()
}

func (s *Session) writeLoop() {
	defer close(s.writerDone)
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		for len(s.input) == 0 && s.inputErr == nil {
			s.inputChanged.Wait()
		}
		if len(s.input) == 0 {
			return
		}
		req := s.input[0]
		r := writeResult{err: s.inputErr}
		if r.err == nil {
			s.mu.Unlock()
			r.n, r.err = s.ptmx.Write(req.data)
			s.mu.Lock()
			if r.err != nil && s.inputErr == nil {
				s.inputErr = r.err
			}
		}
		s.input[0] = inputRequest{}
		if len(s.input) == 1 {
			s.input = s.input[:0] // reuse storage for individual keystrokes
		} else {
			s.input = s.input[1:]
		}
		s.inputBytes -= len(req.data)
		if req.result != nil {
			req.result <- r
		}
		s.inputChanged.Broadcast()
	}
}

// Resize sets the terminal size in cells and the text area in pixels
// (0 if unknown); programs read the pixels to size images.
func (s *Session) Resize(cols, rows, width, height int) error {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	return setWinsize(s.ptmx, cols, rows, max(0, width), max(0, height))
}

func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.stopInputLocked()
		s.mu.Unlock()
		close(s.closed)
		_ = s.ptmx.Close()
		<-s.writerDone
		if s.cmd != nil && s.cmd.Process != nil {
			_ = s.cmd.Process.Signal(syscall.SIGHUP)
		}
		select {
		case <-s.done:
		case <-time.After(750 * time.Millisecond):
			if s.cmd != nil && s.cmd.Process != nil {
				_ = s.cmd.Process.Kill()
			}
			<-s.done
		}
	})
	return nil
}
