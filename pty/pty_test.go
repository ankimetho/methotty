package pty

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"
)

func startRaw(t *testing.T, script string) *Session {
	t.Helper()
	s, err := Start(Config{Shell: "/bin/sh", Args: []string{"-c", "stty raw -echo && printf ready && " + script}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	expectOutput(t, s, []byte("ready"))
	return s
}

func expectOutput(t *testing.T, s *Session, want []byte) {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for len(want) > 0 {
		select {
		case p, ok := <-s.Output():
			if !ok {
				t.Fatalf("output closed with %d bytes still expected", len(want))
			}
			if !bytes.HasPrefix(want, p) {
				t.Fatalf("unexpected output: got %.32q, want prefix of %.32q", p, want)
			}
			want = want[len(p):]
		case <-timeout:
			t.Fatalf("timed out waiting for %d output bytes", len(want))
		}
	}
}

func waitDone(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestEnqueueFIFOAndCopy(t *testing.T) {
	s := startRaw(t, "exec cat")
	if err := s.Enqueue(nil); err != nil {
		t.Fatal(err)
	}
	var want []byte
	buf := make([]byte, 4096)
	for i := range 96 {
		for j := range buf {
			buf[j] = byte(i + j)
		}
		want = append(want, buf...)
		if err := s.Enqueue(buf); err != nil {
			t.Fatal(err)
		}
	}
	clear(buf)
	// Drain while the synchronous Write waits behind the asynchronous data.
	written := make(chan writeResult, 1)
	go func() {
		n, err := s.Write([]byte("end"))
		written <- writeResult{n, err}
	}()
	expectOutput(t, s, append(want, "end"...))
	select {
	case r := <-written:
		if r.err != nil || r.n != 3 {
			t.Fatalf("Write = (%d, %v)", r.n, r.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Write did not return")
	}
}

// Reading one byte proves the writer has started. The remaining input is
// larger than Linux's PTY buffers, so it stays in flight until shutdown.
const readOne = "dd bs=1 count=1 of=/dev/null 2>/dev/null && printf received"

func TestEnqueueBackpressureAndClose(t *testing.T) {
	for _, limit := range []string{"bytes", "count"} {
		t.Run(limit, func(t *testing.T) {
			s := startRaw(t, readOne+" && exec sleep 10")
			const first = 1 << 20
			if err := s.Enqueue(make([]byte, first)); err != nil {
				t.Fatal(err)
			}
			expectOutput(t, s, []byte("received"))
			if limit == "bytes" {
				buf := make([]byte, maxInputBytes+1)
				if err := s.Enqueue(buf); !errors.Is(err, ErrInputTooLarge) {
					t.Fatalf("oversized input: %v", err)
				}
				if err := s.Enqueue(buf[:maxInputBytes-first]); err != nil {
					t.Fatal(err)
				}
			} else {
				for i := 1; i < maxInputCount; i++ {
					if err := s.Enqueue([]byte{'x'}); err != nil {
						t.Fatalf("request %d: %v", i+1, err)
					}
				}
			}
			if err := s.Enqueue([]byte{'x'}); !errors.Is(err, ErrInputQueueFull) {
				t.Fatalf("full queue: %v", err)
			}

			written := make(chan error, 1)
			go func() {
				_, err := s.Write([]byte("waiting"))
				written <- err
			}()
			closed := make(chan struct{})
			go func() {
				_ = s.Close()
				close(closed)
			}()
			waitDone(t, closed, "Close with a stalled PTY write")
			waitDone(t, s.writerDone, "writer shutdown")
			select {
			case err := <-written:
				if !errors.Is(err, os.ErrClosed) {
					t.Fatalf("waiting Write: %v", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("waiting Write did not return")
			}
			if err := s.Enqueue([]byte{'x'}); !errors.Is(err, os.ErrClosed) {
				t.Fatalf("Enqueue after Close: %v", err)
			}
		})
	}
}

func TestChildExitStopsWriterWithoutClosingOutput(t *testing.T) {
	s := startRaw(t, readOne)
	// Model a descendant holding the slave open after the session leader exits.
	slave, err := os.OpenFile(fmt.Sprintf("/proc/%d/fd/0", s.PID()), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()
	if err := s.Enqueue(make([]byte, 1<<20)); err != nil {
		t.Fatal(err)
	}
	waitDone(t, s.Done(), "child exit")
	waitDone(t, s.writerDone, "writer shutdown after child exit")
	if err := s.Enqueue([]byte{'x'}); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Enqueue after child exit: %v", err)
	}
	expectOutput(t, s, []byte("received"))
	if _, err := slave.Write([]byte("tail")); err != nil {
		t.Fatal(err)
	}
	expectOutput(t, s, []byte("tail"))
}
