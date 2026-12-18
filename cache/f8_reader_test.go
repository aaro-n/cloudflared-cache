package cache

// F8: HIT body length contract. The wrapper must emit at most BodyLength bytes,
// turn a premature EOF into io.ErrUnexpectedEOF, and never hide a non-EOF I/O
// error or send growth bytes to the client.

import (
	"errors"
	"io"
	"sync"
	"testing"
)

type f8Step struct {
	data []byte
	err  error
}

type f8ScriptedReader struct {
	mu     sync.Mutex
	steps  []f8Step
	idx    int
	reads  int
	closes int
}

func (r *f8ScriptedReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads++
	if r.idx >= len(r.steps) {
		return 0, io.EOF
	}
	st := r.steps[r.idx]
	r.idx++
	n := copy(p, st.data)
	return n, st.err
}

func (r *f8ScriptedReader) Close() error {
	r.mu.Lock()
	r.closes++
	r.mu.Unlock()
	return nil
}

func (r *f8ScriptedReader) stats() (reads, closes int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reads, r.closes
}

func TestF8ReaderExactLength(t *testing.T) {
	inner := &f8ScriptedReader{steps: []f8Step{{data: []byte("hello"), err: io.EOF}}}
	r := newBoundedBodyReader(inner, 5, nil)

	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("body = %q", got)
	}
	if r.corrupt {
		t.Fatal("exact-length read must not be marked corrupt")
	}
}

func TestF8ReaderShortReadKeepsBytes(t *testing.T) {
	inner := &f8ScriptedReader{steps: []f8Step{{data: []byte("hel"), err: io.EOF}}}
	r := newBoundedBodyReader(inner, 5, nil)

	got, err := io.ReadAll(r)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("err = %v, want io.ErrUnexpectedEOF", err)
	}
	if string(got) != "hel" {
		t.Fatalf("body = %q, want the bytes read before EOF", got)
	}
	if !r.corrupt {
		t.Fatal("short read must be marked corrupt")
	}
}

func TestF8ReaderShortReadZeroBytes(t *testing.T) {
	inner := &f8ScriptedReader{steps: []f8Step{{err: io.EOF}}}
	r := newBoundedBodyReader(inner, 5, nil)

	got, err := io.ReadAll(r)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("err = %v, want io.ErrUnexpectedEOF", err)
	}
	if len(got) != 0 {
		t.Fatalf("body = %q, want empty", got)
	}
}

func TestF8ReaderGrowthIsBounded(t *testing.T) {
	inner := &f8ScriptedReader{steps: []f8Step{
		{data: []byte("helloEXTRA"), err: nil},
		{data: []byte("more"), err: nil},
	}}
	r := newBoundedBodyReader(inner, 5, nil)

	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("body = %q, want the declared length only", got)
	}
	if reads, _ := inner.stats(); reads != 1 {
		t.Fatalf("inner reads = %d, want 1 (no growth read)", reads)
	}
}

func TestF8ReaderNonEOFErrorPropagates(t *testing.T) {
	errBoom := errors.New("disk io error")
	inner := &f8ScriptedReader{steps: []f8Step{{data: []byte("he"), err: errBoom}}}
	r := newBoundedBodyReader(inner, 5, nil)

	got, err := io.ReadAll(r)
	if !errors.Is(err, errBoom) {
		t.Fatalf("err = %v, want the underlying error", err)
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("non-EOF error must not be converted to ErrUnexpectedEOF")
	}
	if string(got) != "he" {
		t.Fatalf("body = %q", got)
	}
	if r.corrupt {
		t.Fatal("non-EOF error must not mark the object corrupt")
	}
}

func TestF8ReaderZeroLengthAndTerminalError(t *testing.T) {
	inner := &f8ScriptedReader{steps: []f8Step{{data: []byte("hel"), err: io.EOF}}}
	r := newBoundedBodyReader(inner, 5, nil)

	if n, err := r.Read(nil); n != 0 || err != nil {
		t.Fatalf("empty read = (%d, %v), want (0, nil)", n, err)
	}
	if _, err := r.Read(make([]byte, 2)); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("first read err = %v", err)
	}
	reads, _ := inner.stats()
	if _, err := r.Read(make([]byte, 2)); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("terminal read err = %v", err)
	}
	if reads2, _ := inner.stats(); reads2 != reads {
		t.Fatalf("terminal read touched inner: %d -> %d", reads, reads2)
	}
}

func TestF8ReaderCloseIdempotentInvalidatesOnce(t *testing.T) {
	inner := &f8ScriptedReader{steps: []f8Step{{data: []byte("hel"), err: io.EOF}}}
	invalidations := 0
	r := newBoundedBodyReader(inner, 5, func() { invalidations++ })

	if _, err := io.ReadAll(r); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("read err = %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if invalidations != 1 {
		t.Fatalf("invalidations = %d, want 1", invalidations)
	}
	if _, closes := inner.stats(); closes != 1 {
		t.Fatalf("inner closes = %d, want 1", closes)
	}
}

func TestF8ReaderExactCloseDoesNotInvalidate(t *testing.T) {
	inner := &f8ScriptedReader{steps: []f8Step{{data: []byte("hello"), err: io.EOF}}}
	invalidations := 0
	r := newBoundedBodyReader(inner, 5, func() { invalidations++ })

	if _, err := io.ReadAll(r); err != nil {
		t.Fatalf("read: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if invalidations != 0 {
		t.Fatalf("invalidations = %d, want 0", invalidations)
	}
}

func TestF8ReaderConcurrentReadClose(t *testing.T) {
	inner := &f8ScriptedReader{steps: []f8Step{{data: []byte("hello"), err: io.EOF}}}
	invalidations := 0
	var mu sync.Mutex
	r := newBoundedBodyReader(inner, 5, func() {
		mu.Lock()
		invalidations++
		mu.Unlock()
	})

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _, _ = io.ReadAll(r) }()
	go func() { defer wg.Done(); _ = r.Close() }()
	wg.Wait()

	mu.Lock()
	got := invalidations
	mu.Unlock()
	if got > 1 {
		t.Fatalf("invalidations = %d, want at most 1", got)
	}
}
