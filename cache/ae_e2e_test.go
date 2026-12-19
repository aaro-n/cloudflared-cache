package cache

import (
	"net/http"
	"strconv"
	"testing"
)

func TestAEEndToEndMissingEmptyAndWhitespaceBypass(t *testing.T) {
	cases := []struct {
		name string
		set  func(*http.Request)
	}{
		{
			name: "missing header",
			set:  func(*http.Request) {},
		},
		{
			name: "explicit empty field value",
			set: func(req *http.Request) {
				req.Header["Accept-Encoding"] = []string{""}
			},
		},
		{
			name: "whitespace only field value",
			set: func(req *http.Request) {
				req.Header["Accept-Encoding"] = []string{" \t "}
			},
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			st, _ := t5NewStore(t, newStoreFS(), t5Limits())
			now := t4cNow
			eng := t6Engine(t, st, &now)
			origin := &t6Origin{build: func() *http.Response {
				return t5Response("hello", func(resp *http.Response) {
					resp.Header.Set("Cache-Control", "max-age=60")
				})
			}}
			buildReq := func() *http.Request {
				req := t6Req(http.MethodGet, "/assets/app.css", "")
				tc.set(req)
				return req
			}

			resp1, body1 := t6RoundTrip(t, eng, buildReq(), origin)
			if body1 != "hello" {
				t.Fatalf("first body = %q, want hello", body1)
			}
			if resp1.StatusCode != http.StatusOK {
				t.Fatalf("first status = %d", resp1.StatusCode)
			}
			if got := resp1.Header.Values("X-Cloudflared-Cache"); len(got) != 1 || got[0] != "BYPASS" {
				t.Fatalf("first status header = %v, want BYPASS", got)
			}
			if got := origin.count(); got != 1 {
				t.Fatalf("origin calls after first request = %d, want 1", got)
			}
			if got := st.objectCount(); got != 0 {
				t.Fatalf("object count after first request = %d, want 0", got)
			}

			resp2, body2 := t6RoundTrip(t, eng, buildReq(), origin)
			if body2 != "hello" {
				t.Fatalf("second body = %q, want hello", body2)
			}
			if resp2.StatusCode != http.StatusOK {
				t.Fatalf("second status = %d", resp2.StatusCode)
			}
			if got := resp2.Header.Values("X-Cloudflared-Cache"); len(got) != 1 || got[0] != "BYPASS" {
				t.Fatalf("second status header = %v, want BYPASS", got)
			}
			if got := origin.count(); got != 2 {
				t.Fatalf("origin calls after second request = %d, want 2", got)
			}
			if got := st.objectCount(); got != 0 {
				t.Fatalf("object count after second request = %d, want 0", got)
			}
		})
	}
}

func TestAEThreeVariantsTwoRoundIsolation(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	bodies := map[string]string{
		"gzip":     "gzip-body",
		"br":       "br-body",
		"identity": "identity-body",
	}
	variants := []string{"gzip", "br", "identity"}
	origin := &t6AEBodyOrigin{bodies: bodies}

	seenIDs := make(map[objectIdentity]string, len(variants))
	for _, ae := range variants {
		id := t6RequestIdentity(t, eng, t6Req(http.MethodGet, "/assets/app.css", ae))
		if prev, ok := seenIDs[id]; ok {
			t.Fatalf("ae=%s shares object identity with ae=%s", ae, prev)
		}
		seenIDs[id] = ae
	}

	for _, ae := range variants {
		resp, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", ae), origin)
		if body != bodies[ae] {
			t.Fatalf("ae=%s first body = %q, want %q", ae, body, bodies[ae])
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("ae=%s first status = %d", ae, resp.StatusCode)
		}
		if got := resp.Header.Get("X-Cloudflared-Cache"); got != "MISS" {
			t.Fatalf("ae=%s first status header = %q, want MISS", ae, got)
		}
		if got := resp.Header.Get("Content-Type"); got != "text/css" {
			t.Fatalf("ae=%s first Content-Type = %q, want text/css", ae, got)
		}
	}
	if got := origin.count(); got != len(variants) {
		t.Fatalf("origin calls after first round = %d, want %d", got, len(variants))
	}
	if got := st.objectCount(); got != len(variants) {
		t.Fatalf("object count after first round = %d, want %d", got, len(variants))
	}

	for _, ae := range variants {
		resp, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", ae), origin)
		if body != bodies[ae] {
			t.Fatalf("ae=%s second body = %q, want %q", ae, body, bodies[ae])
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("ae=%s second status = %d", ae, resp.StatusCode)
		}
		if got := resp.Header.Get("X-Cloudflared-Cache"); got != "HIT" {
			t.Fatalf("ae=%s second status header = %q, want HIT", ae, got)
		}
		if got := resp.Header.Get("Content-Length"); got != strconv.Itoa(len(bodies[ae])) {
			t.Fatalf("ae=%s second Content-Length = %q, want %d", ae, got, len(bodies[ae]))
		}
		if resp.ContentLength != int64(len(bodies[ae])) {
			t.Fatalf("ae=%s second ContentLength = %d, want %d", ae, resp.ContentLength, len(bodies[ae]))
		}
		if got := resp.Header.Get("Content-Type"); got != "text/css" {
			t.Fatalf("ae=%s second Content-Type = %q, want text/css", ae, got)
		}
		if !headerHasKey(resp.Header, "Age") {
			t.Fatalf("ae=%s second response must include Age", ae)
		}
	}
	if got := origin.count(); got != len(variants) {
		t.Fatalf("origin calls after second round = %d, want %d", got, len(variants))
	}
	if got := st.objectCount(); got != len(variants) {
		t.Fatalf("object count after second round = %d, want %d", got, len(variants))
	}
}
