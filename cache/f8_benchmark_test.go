package cache

// F8: HIT read-path cost. These benchmarks record a baseline before any
// performance claim is made; no absolute threshold is set. Baseline measures
// open+read+close, WithStat adds the real fstat used by the F8 length check, and
// the engine benchmark covers the full HIT synthesis path.

import (
	"context"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func f8BenchStore(b *testing.B) (*store, objectLayout) {
	b.Helper()
	layout := newObjectLayout(b.TempDir())
	st := newStoreWithLimits(layout, newStoreFS(), func() time.Time { return t4cNow }, t5Limits())
	if err := st.recover(context.Background()); err != nil {
		b.Fatalf("recover: %v", err)
	}
	return st, layout
}

func f8BenchEngine(b *testing.B, st *store) *Engine {
	b.Helper()
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Durability = DurabilityNone
	cfg.MaxSize = 1 << 20
	cfg.MaxObjectSize = 1 << 20
	ttl := time.Hour
	cfg.Rules = []Rule{{
		Name:         "f8",
		Hosts:        []string{"*"},
		PathPrefixes: []string{"/assets/"},
		Methods:      []string{"GET", "HEAD"},
		Enabled:      true,
		TTL:          &ttl,
	}}
	eng, err := New(cfg, zerolog.Nop())
	if err != nil {
		b.Fatalf("new engine: %v", err)
	}
	eng.now = func() time.Time { return t4cNow }
	eng.attachStore(st)
	return eng
}

func f8BenchPopulate(b *testing.B, eng *Engine, st *store, layout objectLayout, origin *t6Origin) objectPaths {
	b.Helper()
	resp, err := eng.RoundTrip(t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if err != nil {
		b.Fatalf("populate: %v", err)
	}
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		b.Fatalf("populate read: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		b.Fatalf("populate close: %v", err)
	}
	entries := st.index.snapshot()
	if len(entries) != 1 {
		b.Fatalf("index entries = %d, want 1", len(entries))
	}
	paths, err := layout.paths(entries[0].Identity, entries[0].Generation)
	if err != nil {
		b.Fatalf("paths: %v", err)
	}
	return paths
}

func BenchmarkF8HitServeBaseline(b *testing.B) {
	st, layout := f8BenchStore(b)
	eng := f8BenchEngine(b, st)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	paths := f8BenchPopulate(b, eng, st, layout, origin)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f, err := os.Open(paths.Body)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := io.Copy(io.Discard, f); err != nil {
			_ = f.Close()
			b.Fatal(err)
		}
		if err := f.Close(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkF8HitServeWithStat(b *testing.B) {
	st, layout := f8BenchStore(b)
	eng := f8BenchEngine(b, st)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	paths := f8BenchPopulate(b, eng, st, layout, origin)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f, err := os.Open(paths.Body)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := f.Stat(); err != nil {
			_ = f.Close()
			b.Fatal(err)
		}
		if _, err := io.Copy(io.Discard, f); err != nil {
			_ = f.Close()
			b.Fatal(err)
		}
		if err := f.Close(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkF8HitServeParallel(b *testing.B) {
	st, layout := f8BenchStore(b)
	eng := f8BenchEngine(b, st)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	paths := f8BenchPopulate(b, eng, st, layout, origin)

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			f, err := os.Open(paths.Body)
			if err != nil {
				b.Error(err)
				return
			}
			if _, err := f.Stat(); err != nil {
				_ = f.Close()
				b.Error(err)
				return
			}
			if _, err := io.Copy(io.Discard, f); err != nil {
				_ = f.Close()
				b.Error(err)
				return
			}
			if err := f.Close(); err != nil {
				b.Error(err)
				return
			}
		}
	})
}

func BenchmarkF8Fstat(b *testing.B) {
	st, layout := f8BenchStore(b)
	eng := f8BenchEngine(b, st)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	paths := f8BenchPopulate(b, eng, st, layout, origin)
	f, err := os.Open(paths.Body)
	if err != nil {
		b.Fatalf("open: %v", err)
	}
	defer func() { _ = f.Close() }()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := f.Stat(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkF8EngineRoundTripHit(b *testing.B) {
	st, layout := f8BenchStore(b)
	eng := f8BenchEngine(b, st)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	f8BenchPopulate(b, eng, st, layout, origin)
	req := t6Req(http.MethodGet, "/assets/app.css", "gzip")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp, err := eng.RoundTrip(req, origin)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := io.Copy(io.Discard, resp.Body); err != nil {
			b.Fatal(err)
		}
		if err := resp.Body.Close(); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	if got := origin.count(); got != 1 {
		b.Fatalf("origin calls = %d, want 1 (benchmark must stay on the HIT path)", got)
	}
}
