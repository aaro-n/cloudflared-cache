package cache

import (
	"context"
	"io"
	"net/http"
	"syscall"
	"testing"
)

type t5ErrFile struct {
	storeFile
	err error
}

func (f *t5ErrFile) Write([]byte) (int, error) { return 0, f.err }

func TestT5WriteErrorDisablesStore(t *testing.T) {
	fs := newStoreFS()
	origCreate := fs.createTemp
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		f, err := origCreate(dir, pattern)
		if err != nil {
			return nil, err
		}
		return &t5ErrFile{storeFile: f, err: syscall.ENOSPC}, nil
	}
	st, _ := t5NewStore(t, fs, t5Limits())
	eng := t5Engine(t, st, DurabilityNone)
	_, body := t5RoundTrip(t, eng, t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), func() *http.Response {
		return t5Response("hello", nil)
	})
	if body != "hello" {
		t.Fatalf("body = %q", body)
	}
	if st.objectCount() != 0 {
		t.Fatalf("write failure must not commit")
	}
	if st.writableState() {
		t.Fatal("ENOSPC during streaming must disable writes")
	}
}

func TestT5MinFreeBytesRejectionForwards(t *testing.T) {
	fs := newStoreFS()
	fs.freeBytes = func(string) (uint64, error) { return 999, nil }
	st, _ := t5NewStore(t, fs, storeLimits{MaxSize: 1 << 20, MaxObjectSize: 64 << 10, MinFreeBytes: 1000})
	eng := t5Engine(t, st, DurabilityNone)
	_, body := t5RoundTrip(t, eng, t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), func() *http.Response {
		return t5Response("hello", nil)
	})
	if body != "hello" || st.objectCount() != 0 {
		t.Fatalf("body=%q count=%d", body, st.objectCount())
	}
}

func TestT5LeaseBusyForwards(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)
	req := t5Request(t, http.MethodGet, "/assets/a.css", "gzip")

	decision := eng.evaluateRequest(req)
	p := evaluateResponsePipeline(
		req,
		decision,
		t5Response("hello", nil),
		freshnessInput{RequestTime: t4cNow, ResponseTime: t4cNow, Now: t4cNow},
		responseAdmissionConfig{MaxObjectSize: eng.cfg.MaxObjectSize},
		freshnessConfigFor(decision, eng.cfg.Defaults),
	)
	variant, ok := p.variant.usableKey()
	if !ok {
		t.Fatalf("variant not usable: %+v", p)
	}
	id := newObjectIdentity(decision.key.hash, variant.hash)
	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}

	_, body := t5RoundTrip(t, eng, req, func() *http.Response { return t5Response("hello", nil) })
	lease.release()
	if body != "hello" || st.objectCount() != 0 {
		t.Fatalf("busy lease must bypass storage: body=%q count=%d", body, st.objectCount())
	}
}

func TestT5NonStorablePassthroughEquality(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)
	resp, body := t5RoundTrip(t, eng, t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), func() *http.Response {
		return t5Response("hello", func(r *http.Response) { r.Header.Set("Cache-Control", "no-store") })
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if resp.Header.Get("Content-Type") != "text/css" || resp.ContentLength != 5 {
		t.Fatalf("header/CL changed: %v %d", resp.Header, resp.ContentLength)
	}
	if body != "hello" || st.objectCount() != 0 {
		t.Fatalf("body=%q count=%d", body, st.objectCount())
	}
}

type t5BlockingOriginReader struct {
	first   []byte
	release chan struct{}
	sent    bool
}

func (r *t5BlockingOriginReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		return copy(p, r.first), nil
	}
	<-r.release
	return 0, io.EOF
}

func TestT5StreamingBeforeEOF(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)
	reader := &t5BlockingOriginReader{first: []byte("hello"), release: make(chan struct{})}

	resp, err := eng.RoundTrip(t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), &t5Origin{
		build: func() *http.Response {
			return t5Response("hello", func(r *http.Response) { r.Body = io.NopCloser(reader) })
		},
	})
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	buf := make([]byte, 5)
	n, err := resp.Body.Read(buf)
	if n != 5 || err != nil || string(buf) != "hello" {
		t.Fatalf("read before origin EOF = %d, %v, %q", n, err, buf)
	}
	close(reader.release)
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatalf("read rest: %v", err)
	}
	_ = resp.Body.Close()
	if st.objectCount() != 1 {
		t.Fatalf("count = %d", st.objectCount())
	}
}
