package vt

import (
	"bytes"
	"reflect"
	"testing"
	"time"
)

func applyReady(t *testing.T, term *Terminal, ready <-chan struct{}) {
	t.Helper()
	select {
	case <-ready:
		if !term.ApplyPendingImages() {
			t.Fatal("woke before image published")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing image notification")
	}
}

func TestAsyncInlineImagesMatchSync(t *testing.T) {
	stream := []byte("x\x1b]1337;File=inline=1;width=2;height=1;preserveAspectRatio=0:" + inlinePNG(t) + "\aA" +
		"\x1bPq#1;2;100;0;0~\x1b\\B" + graphics("a=T,i=8,s=1,v=1,f=24;AP8A") + "C\x1b[6n")
	want := NewTerminal(16, 4, 2)
	var syncReplies string
	want.OnReply = func(b []byte) { syncReplies += string(b) }
	want.Write(stream)
	if len(want.Images()) != 3 {
		t.Fatalf("synchronous images: %+v", want.Images())
	}

	term := NewTerminal(16, 4, 2)
	ready := make(chan struct{}, 1)
	term.OnImageReady = func() { ready <- struct{}{} }
	var replies string
	term.OnReply = func(b []byte) { replies += string(b) }
	term.Write(stream)
	clear(stream) // callers can immediately recycle PTY buffers
	if len(term.Images()) != 0 || replies != "" {
		t.Fatal("worker mutated terminal")
	}
	checkCursorPosition(t, term, 1, 0)
	for i := 1; i <= 3; i++ {
		applyReady(t, term, ready)
		if len(term.Images()) != i {
			t.Fatalf("after %d decodes got %d images", i, len(term.Images()))
		}
	}
	if !reflect.DeepEqual(want.Images(), term.Images()) || replies != syncReplies || term.ApplyPendingImages() {
		t.Fatal("sync and async differ", replies, syncReplies)
	}
	for y := 0; y < term.Rows(); y++ {
		if !reflect.DeepEqual(want.VisibleLine(y), term.VisibleLine(y)) {
			t.Fatalf("row %d differs", y)
		}
	}
}

func TestAsyncKittyOrdering(t *testing.T) {
	term := NewTerminal(6, 2, 2)
	ready := make(chan struct{}, 1)
	term.OnImageReady = func() { ready <- struct{}{} }
	var replies string
	term.OnReply = func(b []byte) { replies += string(b) }
	term.Write([]byte("\x1b[2;2H" + graphics("a=q,i=7,s=1,v=1,f=24;AAAA") + "\x1b[c"))
	later := []byte(graphics("a=t,i=7,s=1,v=1,f=24;AAAA") + graphics("a=p,i=7,c=2,r=2") + "z" + graphics("a=d,d=I,i=7"))
	term.Write(later)
	clear(later)
	if replies != "" {
		t.Fatal("reply passed pending query")
	}
	applyReady(t, term, ready)
	ok := graphics("i=7;OK")
	if replies != ok+deviceAttributes {
		t.Fatalf("query ordering = %q", replies)
	}
	applyReady(t, term, ready)
	if replies != ok+deviceAttributes+ok+ok || len(term.Images()) != 0 || term.imageBytes != 0 || term.ScrollbackLen() != 1 || term.VisibleLine(1)[3].Rune != 'z' {
		t.Fatal("out of order placement, scroll, text or deletion", replies, term.Images())
	}
	checkCursorPosition(t, term, 4, 1)
}

func TestAsyncFailureAndInputBound(t *testing.T) {
	term := NewTerminal(6, 2, 2)
	ready := make(chan struct{}, 1)
	term.OnImageReady = func() { ready <- struct{}{} }
	term.Write([]byte("A\x1b]1337;File=inline=1:not-a-png\aB"))
	applyReady(t, term, ready)
	checkCursorPosition(t, term, 2, 0)
	term.Write([]byte("\x1bPq~\x1b\\"))
	term.Write(bytes.Repeat([]byte{0x7f}, maxDeferredInput))
	term.Write([]byte("C"))
	if len(term.imageQueue.deferred) != 0 || term.VisibleLine(1)[2].Rune != 'C' || len(term.Images()) != 1 {
		t.Fatal("backpressure lost output")
	}
	select {
	case <-ready:
		if term.ApplyPendingImages() {
			t.Fatal("stale wakeup reapplied result")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing wakeup")
	}
}
