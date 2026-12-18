package cache

import (
	"context"
	"io"
	"net/http"
	"sync"
)

// teeBody forwards origin bytes to the client while writing them to a
// streamWriter. Cache-side failures never change the bytes or the terminal error
// returned to the client (LIFE-002 / D53).
type teeBody struct {
	origin         io.ReadCloser
	stream         *streamWriter
	resp           *http.Response
	expectedLength int64
	trailerPending bool

	// onDone runs exactly once after the stream reaches a terminal state
	// (commit, abort or read error). It releases the singleflight leader slot.
	onDone func()

	mu   sync.Mutex
	done bool
}

func (t *teeBody) Read(p []byte) (int, error) {
	n, err := t.origin.Read(p)
	if n > 0 && t.stream != nil {
		_, _ = t.stream.Write(p[:n])
	}
	switch {
	case err == io.EOF:
		t.complete(true)
	case err != nil:
		t.complete(false)
	}
	return n, err
}

// Close aborts an uncommitted stream. Close after EOF is a no-op for caching.
func (t *teeBody) Close() error {
	t.mu.Lock()
	notify := false
	if !t.done {
		t.done = true
		if t.stream != nil {
			t.stream.abort()
		}
		notify = true
	}
	t.mu.Unlock()
	if notify {
		t.fireDone()
	}
	return t.origin.Close()
}

// complete commits only on EOF with the trailer re-check performed here. A read
// error aborts.
func (t *teeBody) complete(eof bool) {
	t.mu.Lock()
	if t.done {
		t.mu.Unlock()
		return
	}
	t.done = true
	if t.stream == nil {
		t.mu.Unlock()
		t.fireDone()
		return
	}
	if !eof {
		t.stream.abortWithOutcome("aborted", "origin_read_error")
		t.mu.Unlock()
		t.fireDone()
		return
	}
	trailerOK := true
	if t.trailerPending && t.resp != nil {
		if len(t.resp.Trailer) > 0 || headerHasKey(t.resp.Header, "Trailer") {
			trailerOK = false
		}
	}
	_ = t.stream.finish(context.Background(), t.expectedLength, trailerOK)
	t.mu.Unlock()
	t.fireDone()
}

// fireDone invokes the completion callback exactly once.
func (t *teeBody) fireDone() {
	t.mu.Lock()
	cb := t.onDone
	t.onDone = nil
	t.mu.Unlock()
	if cb != nil {
		cb()
	}
}

var _ io.ReadCloser = (*teeBody)(nil)
