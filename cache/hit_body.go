package cache

// F8: HIT body length contract. The wrapper never emits more than the declared
// BodyLength, reports a premature EOF as io.ErrUnexpectedEOF, and preserves
// non-EOF I/O errors unchanged. It is used by a single response flow, but all
// state is mutex-guarded so Read and Close cannot race.

import (
	"io"
	"sync"
)

type boundedBodyReader struct {
	inner       io.ReadCloser
	remaining   int64
	termErr     error
	corrupt     bool
	closed      bool
	invalidated bool
	onCorrupt   func()
	mu          sync.Mutex
}

func newBoundedBodyReader(inner io.ReadCloser, length int64, onCorrupt func()) *boundedBodyReader {
	return &boundedBodyReader{inner: inner, remaining: length, onCorrupt: onCorrupt}
}

func (r *boundedBodyReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.termErr != nil {
		return 0, r.termErr
	}
	if r.closed {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	if r.remaining == 0 {
		r.termErr = io.EOF
		return 0, io.EOF
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}

	n, err := r.inner.Read(p)
	r.remaining -= int64(n)

	switch {
	case err == nil:
		return n, nil
	case err == io.EOF:
		if r.remaining == 0 {
			// Exactly the declared length: normal end, next Read returns EOF.
			r.termErr = io.EOF
			return n, nil
		}
		r.corrupt = true
		r.termErr = io.ErrUnexpectedEOF
		return n, r.termErr
	default:
		r.termErr = err
		return n, err
	}
}

func (r *boundedBodyReader) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	run := r.corrupt && !r.invalidated
	r.invalidated = true
	r.mu.Unlock()

	err := r.inner.Close()
	if run && r.onCorrupt != nil {
		r.onCorrupt()
	}
	return err
}
