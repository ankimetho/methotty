package vt

// Decode at most one image per terminal, and limit concurrent large pixel
// allocations across panes. The parser stops at the terminator: even a failed
// decode can affect where the next character goes or which reply comes first.
var imageWorkers = make(chan struct{}, 2)

const maxDeferredInput = 4 << 20

type imageResult func(*Terminal)

type imageQueue struct {
	result   chan imageResult
	wake     chan struct{}
	deferred []byte
}

// decode must own its input and not access the terminal. Only the returned
// function runs on the terminal's owner, in both synchronous and async mode.
func (t *Terminal) decodeImage(decode func() imageResult) {
	ready := t.OnImageReady
	if ready == nil {
		decode()(t)
		return
	}
	q := &t.imageQueue
	if q.wake == nil {
		q.wake = make(chan struct{}, 1)
	}
	wake := q.wake
	result := make(chan imageResult, 1)
	q.result = result
	t.parser.paused = true
	go func() {
		imageWorkers <- struct{}{}
		apply := decode()
		<-imageWorkers
		// Publish before notifying: even if the event queue is full, the
		// owner can still make progress at the input high-water mark.
		result <- apply
		select {
		case wake <- struct{}{}:
			ready()
		default: // a wakeup for this terminal is already pending
		}
	}()
}

// ApplyPendingImages nonblockingly applies a finished decode and resumes
// parsing pending output. Call from the same goroutine as Write, on receipt
// of an OnImageReady notification. This can trigger any terminal callback.
func (t *Terminal) ApplyPendingImages() bool {
	q := &t.imageQueue
	select {
	case <-q.wake:
	default:
	}
	select {
	case apply := <-q.result:
		t.resumeImage(apply)
		return true
	default:
		return false
	}
}

func (t *Terminal) resumeImage(apply imageResult) {
	q := &t.imageQueue
	q.result = nil
	t.parser.paused = false
	apply(t)
	// Reuse the owned tail across consecutive images, rather than copying
	// the remaining PTY output after each one.
	q.deferred = t.parser.feed(q.deferred)
}

func (t *Terminal) writeInput(data []byte) {
	q := &t.imageQueue
	for len(data) > 0 {
		if q.result == nil {
			data = t.parser.feed(data)
			continue
		}
		if len(data) <= maxDeferredInput-len(q.deferred) {
			q.deferred = append(q.deferred, data...)
			return
		}
		// Write doesn't return a short count. Under sustained overload,
		// backpressure the writer rather than drop text or grow unboundedly.
		t.resumeImage(<-q.result)
	}
}
