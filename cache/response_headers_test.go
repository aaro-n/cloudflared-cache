package cache

import (
	"net/http"
	"reflect"
	"testing"
)

func TestFilterResponseHeadersRemovesHopByHopAndProxyFields(t *testing.T) {
	src := http.Header{
		"Connection":                {"keep-alive, X-Hop"},
		"Keep-Alive":                {"timeout=5"},
		"Proxy-Connection":          {"X-Proxy-Hop"},
		"Transfer-Encoding":         {"chunked"},
		"Te":                        {"trailers"},
		"Trailer":                   {"X-Checksum"},
		"Upgrade":                   {"h2c"},
		"Proxy-Authenticate":        {"Basic"},
		"Proxy-Authorization":       {"Basic abc"},
		"Proxy-Authentication-Info": {"nextnonce=abc"},
		"X-Hop":                     {"1"},
		"X-Proxy-Hop":               {"2"},
		"Age":                       {"30"},
		"Content-Length":            {"10"},
		"Cache-Control":             {"max-age=60"},
		"Vary":                      {"Accept-Language"},
		"Date":                      {"Thu, 10 Dec 2026 12:00:01 GMT"},
		"Expires":                   {"Thu, 10 Dec 2026 12:01:01 GMT"},
		"Etag":                      {`"abc"`},
		"Last-Modified":             {"Thu, 10 Dec 2026 11:00:00 GMT"},
		"Content-Type":              {"text/html"},
		"Content-Location":          {"/a"},
		"X-Custom":                  {"v"},
		"Server":                    {"origin"},
	}

	got, reason, ok := filterResponseHeaders(src)
	if !ok {
		t.Fatalf("filter failed: %s", reason)
	}
	for _, name := range []string{
		"Connection", "Keep-Alive", "Proxy-Connection", "Transfer-Encoding", "Te",
		"Trailer", "Upgrade", "Proxy-Authenticate", "Proxy-Authorization",
		"Proxy-Authentication-Info", "X-Hop", "X-Proxy-Hop", "Age", "Content-Length",
	} {
		if headerHasKey(got, name) {
			t.Fatalf("%s was not removed", name)
		}
	}
	for _, name := range []string{
		"Cache-Control", "Vary", "Date", "Expires", "Etag", "Last-Modified",
		"Content-Type", "Content-Location", "X-Custom", "Server",
	} {
		if !headerHasKey(got, name) {
			t.Fatalf("%s was removed", name)
		}
	}
	if src.Get("X-Hop") != "1" || src.Get("Cache-Control") != "max-age=60" {
		t.Fatal("filter mutated the source header")
	}
	if !reflect.DeepEqual(got.Values("X-Custom"), []string{"v"}) {
		t.Fatalf("X-Custom=%v", got.Values("X-Custom"))
	}
}

func TestFilterResponseHeadersDynamicConnection(t *testing.T) {
	tests := []struct {
		name string

		src        http.Header
		wantReason snapshotReason
		wantOK     bool

		absent  []string
		present []string
	}{
		{
			name:   "connection names a field",
			src:    http.Header{"Connection": {"X-Foo"}, "X-Foo": {"1"}, "X-Keep": {"2"}},
			wantOK: true, absent: []string{"Connection", "X-Foo"}, present: []string{"X-Keep"},
		},
		{
			name:   "multiple connection field lines",
			src:    http.Header{"Connection": {"X-Foo", "X-Bar"}, "X-Foo": {"1"}, "X-Bar": {"2"}, "X-Keep": {"3"}},
			wantOK: true, absent: []string{"X-Foo", "X-Bar"}, present: []string{"X-Keep"},
		},
		{
			name:   "case and ows",
			src:    http.Header{"Connection": {"  x-foo , X-BAR "}, "X-Foo": {"1"}, "X-Bar": {"2"}, "X-Keep": {"3"}},
			wantOK: true, absent: []string{"X-Foo", "X-Bar"}, present: []string{"X-Keep"},
		},
		{
			name:   "close does not remove unrelated fields",
			src:    http.Header{"Connection": {"close"}, "X-Keep": {"1"}},
			wantOK: true, present: []string{"X-Keep"},
		},
		{
			name:   "proxy-connection names a field",
			src:    http.Header{"Proxy-Connection": {"X-Proxy"}, "X-Proxy": {"1"}, "X-Keep": {"2"}},
			wantOK: true, absent: []string{"Proxy-Connection", "X-Proxy"}, present: []string{"X-Keep"},
		},
		{
			name:       "invalid token",
			src:        http.Header{"Connection": {"X Foo"}},
			wantOK:     false,
			wantReason: snapshotReasonConnectionInvalid,
		},
		{
			name:       "protected cache-control",
			src:        http.Header{"Connection": {"Cache-Control"}, "Cache-Control": {"max-age=60"}},
			wantOK:     false,
			wantReason: snapshotReasonSemanticFieldRemoved,
		},
		{
			name:       "protected vary",
			src:        http.Header{"Connection": {"Vary"}, "Vary": {"Accept-Language"}},
			wantOK:     false,
			wantReason: snapshotReasonSemanticFieldRemoved,
		},
		{
			name:       "protected date",
			src:        http.Header{"Connection": {"Date"}, "Date": {"Thu, 10 Dec 2026 12:00:01 GMT"}},
			wantOK:     false,
			wantReason: snapshotReasonSemanticFieldRemoved,
		},
		{
			name:       "protected expires",
			src:        http.Header{"Connection": {"Expires"}, "Expires": {"Thu, 10 Dec 2026 12:01:01 GMT"}},
			wantOK:     false,
			wantReason: snapshotReasonSemanticFieldRemoved,
		},
		{
			name:       "protected etag",
			src:        http.Header{"Connection": {"Etag"}, "Etag": {`"abc"`}},
			wantOK:     false,
			wantReason: snapshotReasonSemanticFieldRemoved,
		},
		{
			name:       "protected last-modified",
			src:        http.Header{"Connection": {"Last-Modified"}, "Last-Modified": {"Thu, 10 Dec 2026 11:00:00 GMT"}},
			wantOK:     false,
			wantReason: snapshotReasonSemanticFieldRemoved,
		},
		{
			name:       "protected content-type",
			src:        http.Header{"Connection": {"Content-Type"}, "Content-Type": {"text/html"}},
			wantOK:     false,
			wantReason: snapshotReasonSemanticFieldRemoved,
		},
		{
			name:       "protected content-location",
			src:        http.Header{"Connection": {"Content-Location"}, "Content-Location": {"/a"}},
			wantOK:     false,
			wantReason: snapshotReasonSemanticFieldRemoved,
		},
		{
			name:       "proxy-connection protected field",
			src:        http.Header{"Proxy-Connection": {"Cache-Control"}, "Cache-Control": {"max-age=60"}},
			wantOK:     false,
			wantReason: snapshotReasonSemanticFieldRemoved,
		},
		{
			name:   "content-length may be named because it is regenerated",
			src:    http.Header{"Connection": {"Content-Length"}, "Content-Length": {"10"}},
			wantOK: true, absent: []string{"Content-Length"},
		},
		{
			name:   "age may be named because it is regenerated",
			src:    http.Header{"Connection": {"Age"}, "Age": {"10"}},
			wantOK: true, absent: []string{"Age"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, reason, ok := filterResponseHeaders(tc.src)
			if ok != tc.wantOK || reason != tc.wantReason {
				t.Fatalf("ok=%v reason=%s, want %v/%s", ok, reason, tc.wantOK, tc.wantReason)
			}
			if !ok {
				if got != nil {
					t.Fatalf("failed filter returned a header: %v", got)
				}
				return
			}
			for _, name := range tc.absent {
				if headerHasKey(got, name) {
					t.Fatalf("%s should be absent", name)
				}
			}
			for _, name := range tc.present {
				if !headerHasKey(got, name) {
					t.Fatalf("%s should be present", name)
				}
			}
		})
	}
}

func TestFilterResponseHeadersCanonicalizesKeys(t *testing.T) {
	src := http.Header{
		"connection": {"x-hop"},
		"x-hop":      {"1"},
		"x-keep":     {"2"},
	}
	got, reason, ok := filterResponseHeaders(src)
	if !ok {
		t.Fatalf("filter failed: %s", reason)
	}
	if headerHasKey(got, "X-Hop") || headerHasKey(got, "Connection") {
		t.Fatal("lowercase connection fields were not removed")
	}
	if !headerHasKey(got, "X-Keep") {
		t.Fatal("lowercase end-to-end field was not preserved")
	}
}

func TestFilterResponseHeadersNil(t *testing.T) {
	got, reason, ok := filterResponseHeaders(nil)
	if !ok || reason != "" {
		t.Fatalf("nil header: ok=%v reason=%s", ok, reason)
	}
	if got == nil {
		t.Fatal("nil header should return an empty header map")
	}
	if len(got) != 0 {
		t.Fatalf("nil header returned %v", got)
	}
}
