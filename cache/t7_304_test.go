package cache

import (
	"context"
	"io"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"
)

func t7Old304Meta(t *testing.T, id objectIdentity) storedMetadata {
	t.Helper()
	meta := t4dMetadata(t, id, "hello")
	meta.Generation = 1
	meta.LastAccess = t4cNow
	meta.Header.Del("Date")
	return meta
}

func t7Merge304(t *testing.T, old storedMetadata, resp *http.Response) revalidate304Result {
	t.Helper()
	req := &http.Request{Method: http.MethodGet, Header: make(http.Header), ProtoMajor: 1, ProtoMinor: 1}
	decision := requestDecision{eligible: true}
	in := freshnessInput{
		RequestTime:  t4cNow.Add(-2 * time.Second),
		ResponseTime: t4cNow.Add(-time.Second),
		Now:          t4cNow,
	}
	defaults := Freshness{TTL: 60 * time.Second}
	return mergeRevalidate304(old, resp, req, decision, in, responseAdmissionConfig{MaxObjectSize: 1024}, defaults)
}

func t7NotModified(header http.Header) *http.Response {
	return &http.Response{
		StatusCode: http.StatusNotModified,
		Header:     header,
		ProtoMajor: 1,
		ProtoMinor: 1,
	}
}

func TestT7Merge304SuccessPreservesStatusAndFields(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNonAuthoritativeInfo} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			id := t4cIdentityN(60)
			old := t7Old304Meta(t, id)
			old.Status = status
			old.Header.Set("Cache-Control", "max-age=30")
			old.Header.Set("Content-Type", "text/plain")
			old.Header.Set("Etag", `"v1"`)
			old.ETag = `"v1"`

			responseTime := t4cNow.Add(-time.Second)
			h := make(http.Header)
			h.Set("Date", responseTime.UTC().Format(http.TimeFormat))
			h.Set("Cache-Control", "max-age=120")
			h.Set("Content-Language", "fr")
			h.Set("Etag", `"v1"`)
			res := t7Merge304(t, old, t7NotModified(h))
			if !res.OK || res.Reason != revalidateReasonNone {
				t.Fatalf("merge failed: ok=%v reason=%s admission=%s freshness=%s", res.OK, res.Reason, res.AdmissionReason, res.FreshnessReason)
			}
			if res.StatusCode != status || res.Merged.Status != status {
				t.Fatalf("status = %d merged=%d, want %d", res.StatusCode, res.Merged.Status, status)
			}
			if res.BodyLength != old.BodyLength || res.Merged.BodyLength != old.BodyLength || res.Merged.BodySHA256 != old.BodySHA256 {
				t.Fatalf("body identity changed: res=%+v merged=%+v", res, res.Merged)
			}
			if res.Merged.Header.Get("Cache-Control") != "max-age=120" {
				t.Fatalf("updated Cache-Control = %q", res.Merged.Header.Get("Cache-Control"))
			}
			if res.Merged.Header.Get("Content-Type") != "text/plain" {
				t.Fatalf("absent Content-Type must be retained, got %q", res.Merged.Header.Get("Content-Type"))
			}
			if res.Merged.Header.Get("Content-Language") != "fr" {
				t.Fatalf("new Content-Language = %q", res.Merged.Header.Get("Content-Language"))
			}
			if res.Merged.ETag != `"v1"` {
				t.Fatalf("merged ETag = %q", res.Merged.ETag)
			}
			if res.Freshness.state != freshnessFresh || res.Freshness.lifetime != 120*time.Second {
				t.Fatalf("freshness = %+v", res.Freshness)
			}
			if res.Merged.Freshness.FreshUntil.IsZero() || !res.Merged.Freshness.FreshUntil.After(t4cNow) {
				t.Fatalf("merged FreshUntil = %v", res.Merged.Freshness.FreshUntil)
			}
			if got := res.FinalHeader.Get("Content-Length"); got != strconv.FormatInt(old.BodyLength, 10) {
				t.Fatalf("final Content-Length = %q", got)
			}
			wantAge := strconv.FormatInt(cacheCurrentAge(res.Merged.Freshness, t4cNow), 10)
			if got := res.FinalHeader.Get("Age"); got != wantAge {
				t.Fatalf("final Age = %q, want %q", got, wantAge)
			}
		})
	}
}

func TestT7Merge304DatePolicy(t *testing.T) {
	t.Run("missing Date uses receipt time and adds no Date header", func(t *testing.T) {
		old := t7Old304Meta(t, t4cIdentityN(61))
		h := make(http.Header)
		h.Set("Cache-Control", "max-age=60")
		res := t7Merge304(t, old, t7NotModified(h))
		if !res.OK {
			t.Fatalf("merge failed: reason=%s", res.Reason)
		}
		if !res.Freshness.dateMissing {
			t.Fatal("freshness must record missing Date")
		}
		if res.Merged.Freshness.ResponseTime != t4cNow.Add(-time.Second) {
			t.Fatalf("ResponseTime = %v", res.Merged.Freshness.ResponseTime)
		}
		if headerHasKey(res.Merged.Header, "Date") {
			t.Fatalf("missing Date must not be added to metadata: %v", res.Merged.Header.Values("Date"))
		}
		if headerHasKey(res.FinalHeader, "Date") {
			t.Fatalf("missing Date must not be added to final response: %v", res.FinalHeader.Values("Date"))
		}
	})

	t.Run("missing Date keeps old stored Date field without auto adding", func(t *testing.T) {
		old := t7Old304Meta(t, t4cIdentityN(62))
		old.Header.Set("Date", "Wed, 21 Oct 2015 07:28:00 GMT")
		h := make(http.Header)
		h.Set("Cache-Control", "max-age=60")
		res := t7Merge304(t, old, t7NotModified(h))
		if !res.OK {
			t.Fatalf("merge failed: reason=%s", res.Reason)
		}
		if !res.Freshness.dateMissing {
			t.Fatal("304 missing Date must still drive missing-Date freshness")
		}
		if got := res.Merged.Header.Get("Date"); got != "Wed, 21 Oct 2015 07:28:00 GMT" {
			t.Fatalf("merged Date = %q", got)
		}
	})

	cases := []struct {
		name   string
		values []string
		reason revalidateReason
	}{
		{name: "empty", values: []string{""}, reason: revalidateReasonDateInvalid},
		{name: "invalid", values: []string{"not-a-date"}, reason: revalidateReasonDateInvalid},
		{name: "multiple", values: []string{"Wed, 21 Oct 2015 07:28:00 GMT", "Thu, 22 Oct 2015 07:28:00 GMT"}, reason: revalidateReasonDateMultiple},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			old := t7Old304Meta(t, t4cIdentityN(63))
			h := make(http.Header)
			h.Set("Cache-Control", "max-age=60")
			h["Date"] = append([]string(nil), tc.values...)
			res := t7Merge304(t, old, t7NotModified(h))
			if res.OK || res.Reason != tc.reason {
				t.Fatalf("ok=%v reason=%s, want %s", res.OK, res.Reason, tc.reason)
			}
		})
	}
}

func TestT7Merge304IndependentFailureReasons(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, old *storedMetadata, h http.Header)
		reason revalidateReason
	}{
		{
			name: "etag validator mismatch",
			mutate: func(t *testing.T, old *storedMetadata, h http.Header) {
				old.Header.Set("Etag", `"v1"`)
				old.ETag = `"v1"`
				h.Set("Etag", `"v2"`)
			},
			reason: revalidateReasonValidatorMismatch,
		},
		{
			name: "last-modified validator mismatch",
			mutate: func(t *testing.T, old *storedMetadata, h http.Header) {
				old.Header.Del("Etag")
				old.ETag = ""
				old.Header.Set("Last-Modified", "Wed, 21 Oct 2015 07:28:00 GMT")
				old.LastModified = "Wed, 21 Oct 2015 07:28:00 GMT"
				h.Set("Last-Modified", "Thu, 22 Oct 2015 07:28:00 GMT")
			},
			reason: revalidateReasonValidatorMismatch,
		},
		{
			name: "no-store",
			mutate: func(t *testing.T, old *storedMetadata, h http.Header) {
				h.Set("Cache-Control", "no-store")
			},
			reason: revalidateReasonNoStore,
		},
		{
			name: "private",
			mutate: func(t *testing.T, old *storedMetadata, h http.Header) {
				h.Set("Cache-Control", "private")
			},
			reason: revalidateReasonPrivate,
		},
		{
			name: "vary star",
			mutate: func(t *testing.T, old *storedMetadata, h http.Header) {
				h.Set("Vary", "*")
			},
			reason: revalidateReasonVaryStar,
		},
		{
			name: "non-AE vary",
			mutate: func(t *testing.T, old *storedMetadata, h http.Header) {
				h.Set("Vary", "Accept-Language")
			},
			reason: revalidateReasonVaryUnsupported,
		},
		{
			name: "content-encoding present",
			mutate: func(t *testing.T, old *storedMetadata, h http.Header) {
				h.Set("Content-Encoding", "gzip")
			},
			reason: revalidateReasonContentEncodingPresent,
		},
		{
			name: "content-encoding empty",
			mutate: func(t *testing.T, old *storedMetadata, h http.Header) {
				h["Content-Encoding"] = []string{""}
			},
			reason: revalidateReasonContentEncodingEmpty,
		},
		{
			name: "content-length conflict",
			mutate: func(t *testing.T, old *storedMetadata, h http.Header) {
				h.Set("Content-Length", strconv.FormatInt(old.BodyLength+1, 10))
			},
			reason: revalidateReasonContentLengthConflict,
		},
		{
			name: "invalid content-length",
			mutate: func(t *testing.T, old *storedMetadata, h http.Header) {
				h.Set("Content-Length", "abc")
			},
			reason: revalidateReasonContentLengthConflict,
		},
		{
			name: "connection removes protected field",
			mutate: func(t *testing.T, old *storedMetadata, h http.Header) {
				h.Set("Connection", "Cache-Control")
				h.Set("Cache-Control", "max-age=60")
			},
			reason: revalidateReasonHeaderInvalid,
		},
		{
			name: "204 object is not revalidated",
			mutate: func(t *testing.T, old *storedMetadata, h http.Header) {
				old.Status = http.StatusNoContent
			},
			reason: revalidateReasonStatus,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := t4cIdentityN(64)
			old := t7Old304Meta(t, id)
			if tc.name != "no-store" && tc.name != "private" && tc.name != "connection removes protected field" {
				h := make(http.Header)
				tc.mutate(t, &old, h)
				if tc.name == "204 object is not revalidated" {
					h.Set("Cache-Control", "max-age=60")
				}
				res := t7Merge304(t, old, t7NotModified(h))
				if res.OK || res.Reason != tc.reason {
					t.Fatalf("ok=%v reason=%s, want %s", res.OK, res.Reason, tc.reason)
				}
				if res.FinalHeader != nil {
					t.Fatalf("failed merge must not build final header: %v", res.FinalHeader)
				}
				return
			}
			h := make(http.Header)
			tc.mutate(t, &old, h)
			res := t7Merge304(t, old, t7NotModified(h))
			if res.OK || res.Reason != tc.reason {
				t.Fatalf("ok=%v reason=%s, want %s", res.OK, res.Reason, tc.reason)
			}
			if res.FinalHeader != nil {
				t.Fatalf("failed merge must not build final header: %v", res.FinalHeader)
			}
		})
	}
}

func TestT7Merge304HeaderContractAndSetCookieLifecycle(t *testing.T) {
	id := t4cIdentityN(65)
	old := t7Old304Meta(t, id)
	old.Header.Set("Cache-Control", "max-age=30")
	old.Header.Set("Content-Type", "text/plain")
	old.Header.Set("Etag", `"v1"`)
	old.ETag = `"v1"`

	h := make(http.Header)
	h.Set("Cache-Control", "max-age=90")
	h.Set("Content-Language", "fr")
	h.Set("Etag", `"v1"`)
	h.Set("Connection", "X-Hop")
	h.Set("X-Hop", "drop-me")
	h.Set("Keep-Alive", "timeout=5")
	h.Set("X-Ignored", "not-persisted")
	h.Set("Age", "999")
	h.Set("Content-Length", strconv.FormatInt(old.BodyLength, 10))
	h.Add("Set-Cookie", "a=1")
	h.Add("Set-Cookie", "b=2")

	res := t7Merge304(t, old, t7NotModified(h))
	if !res.OK {
		t.Fatalf("merge failed: reason=%s", res.Reason)
	}
	if len(res.SetCookie) != 2 || res.SetCookie[0] != "a=1" || res.SetCookie[1] != "b=2" {
		t.Fatalf("SetCookie = %v", res.SetCookie)
	}
	if headerHasKey(res.Merged.Header, "Set-Cookie") {
		t.Fatal("Set-Cookie must not enter shared metadata")
	}
	if err := res.Merged.validate(0); err != nil {
		t.Fatalf("merged metadata invalid: %v", err)
	}
	if res.Merged.Header.Get("Cache-Control") != "max-age=90" ||
		res.Merged.Header.Get("Content-Type") != "text/plain" ||
		res.Merged.Header.Get("Content-Language") != "fr" {
		t.Fatalf("merged headers = %v", res.Merged.Header)
	}
	for _, name := range []string{"Connection", "X-Hop", "Keep-Alive", "X-Ignored", "Age", "Content-Length", "Set-Cookie"} {
		if headerHasKey(res.Merged.Header, name) {
			t.Fatalf("metadata must not contain %s", name)
		}
	}
	for _, name := range []string{"Connection", "X-Hop", "Keep-Alive", "X-Ignored"} {
		if headerHasKey(res.FinalHeader, name) {
			t.Fatalf("final header must not contain %s", name)
		}
	}
	if got := res.FinalHeader.Values("Set-Cookie"); len(got) != 2 || got[0] != "a=1" || got[1] != "b=2" {
		t.Fatalf("final Set-Cookie = %v", got)
	}
	if got := res.FinalHeader.Get("Age"); got == "999" {
		t.Fatal("Age must be recomputed, not replayed")
	}
	if got := res.FinalHeader.Get("Content-Length"); got != strconv.FormatInt(old.BodyLength, 10) {
		t.Fatalf("final Content-Length = %q", got)
	}
	wantAge := strconv.FormatInt(cacheCurrentAge(res.Merged.Freshness, t4cNow), 10)
	if got := res.FinalHeader.Get("Age"); got != wantAge {
		t.Fatalf("final Age = %q, want %q", got, wantAge)
	}

	hitHeader, reason := buildRevalidatedResponseHeader(res.Merged, t4cNow, nil)
	if reason != revalidateReasonNone {
		t.Fatalf("hit header reason = %s", reason)
	}
	if headerHasKey(hitHeader, "Set-Cookie") {
		t.Fatalf("subsequent HIT must not replay Set-Cookie: %v", hitHeader.Values("Set-Cookie"))
	}
	if headerHasKey(res.Merged.Header, "Set-Cookie") {
		t.Fatal("metadata must remain free of Set-Cookie after hit build")
	}

	later := t4cNow.Add(5 * time.Second)
	laterHeader, reason := buildRevalidatedResponseHeader(res.Merged, later, nil)
	if reason != revalidateReasonNone {
		t.Fatalf("later header reason = %s", reason)
	}
	if got := laterHeader.Get("Age"); got != strconv.FormatInt(cacheCurrentAge(res.Merged.Freshness, later), 10) {
		t.Fatalf("later Age = %q", got)
	}
	if got := res.FinalHeader.Get("Age"); got != wantAge {
		t.Fatalf("building later header mutated previous header: %q want %q", got, wantAge)
	}
}

func TestT7Fix1Revalidate200DoesNotOverwriteNewerGeneration(t *testing.T) {
	engineNow := t4cNow.Add(time.Hour)
	eng, st, _ := t7EngineStore(t, engineNow)
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)

	var newer publishedObject
	origin := &t7Origin{respond: func(call int, r *http.Request) (*http.Response, error) {
		newer = t7CommitOldObject(t, st, id, "newer", http.StatusOK, func(meta *storedMetadata) {
			meta.Freshness.FreshUntil = engineNow.Add(time.Minute)
			meta.Freshness.Revalidate = false
		})
		return t7Response(http.StatusOK, t7CacheableHeader(), "stale-200"), nil
	}}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if body := t7ReadBody(t, resp); body != "stale-200" {
		t.Fatalf("body = %q, want stale origin 200", body)
	}
	if origin.calls != 1 {
		t.Fatalf("origin calls = %d, want 1", origin.calls)
	}
	entry, ok := st.entry(id)
	if !ok || entry.Generation != newer.Generation {
		t.Fatalf("stale 200 overwrote newer generation: entry=%+v ok=%v newer=%d", entry, ok, newer.Generation)
	}
	meta, err := st.readMetadata(id)
	if err != nil || meta.Generation != newer.Generation {
		t.Fatalf("newer metadata changed: meta=%+v err=%v", meta, err)
	}

	origin2 := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
		t.Fatal("newer generation must remain serviceable without origin")
		return nil, nil
	}}
	resp2, err := eng.RoundTrip(t7Request(t, http.MethodGet, "/assets/a.css"), origin2)
	if err != nil {
		t.Fatalf("second roundtrip: %v", err)
	}
	if body := t7ReadBody(t, resp2); body != "newer" {
		t.Fatalf("second body = %q, want newer", body)
	}
	if origin2.calls != 0 {
		t.Fatalf("second origin calls = %d, want 0", origin2.calls)
	}
}

func TestT7Fix1Revalidate200StreamInitFailurePreservesOldObject(t *testing.T) {
	engineNow := t4cNow.Add(time.Hour)
	eng, st, _ := t7EngineStore(t, engineNow)
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	usage := t7Usage(t, st)
	st.mu.Lock()
	st.limits.MaxObjectSize = 5
	st.limits.MaxSize = usage
	st.mu.Unlock()

	origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
		return t7Response(http.StatusOK, t7CacheableHeader(), "new"), nil
	}}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if body := t7ReadBody(t, resp); body != "new" {
		t.Fatalf("body = %q, want origin new", body)
	}
	if origin.calls != 1 {
		t.Fatalf("origin calls = %d, want 1", origin.calls)
	}
	entry, ok := st.entry(id)
	if !ok || entry.Generation != oldPub.Generation {
		t.Fatalf("stream init failure must preserve old object: entry=%+v ok=%v old=%d", entry, ok, oldPub.Generation)
	}
	if _, err := os.Stat(oldPub.MetadataPath); err != nil {
		t.Fatalf("old metadata must remain: %v", err)
	}
	if _, err := os.Stat(oldPub.BodyPath); err != nil {
		t.Fatalf("old body must remain: %v", err)
	}
	reader, _, err := st.openObjectEntry(context.Background(), id)
	if err != nil {
		t.Fatalf("open preserved old object: %v", err)
	}
	data, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil || string(data) != "old" {
		t.Fatalf("preserved old body = %q readErr=%v closeErr=%v", data, readErr, closeErr)
	}
	st.mu.RLock()
	writers := len(st.writers)
	reserved := st.reserved
	ledger := len(st.retiredLedger)
	st.mu.RUnlock()
	if writers != 0 || reserved != 0 || ledger != 0 {
		t.Fatalf("stream init failure leaked state: writers=%d reserved=%d ledger=%d", writers, reserved, ledger)
	}
}

func TestT7Fix3Revalidate304MissingBodyRetiresAndFallsBack(t *testing.T) {
	engineNow := t4cNow.Add(time.Hour)
	eng, st, _ := t7EngineStore(t, engineNow)
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	if err := os.Remove(oldPub.BodyPath); err != nil {
		t.Fatalf("remove old body: %v", err)
	}
	origin := &t7Origin{respond: func(call int, r *http.Request) (*http.Response, error) {
		if call == 1 {
			return t7NotModifiedResponse(), nil
		}
		return t7Response(http.StatusOK, t7CacheableHeader(), "fresh"), nil
	}}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if body := t7ReadBody(t, resp); body != "fresh" {
		t.Fatalf("body = %q, want fresh fallback", body)
	}
	if origin.calls != 2 {
		t.Fatalf("origin calls = %d, want 2", origin.calls)
	}
	if rec, ok := t7LedgerRecord(t, st, ledgerIDFor(id, oldPub.Generation)); ok {
		t.Fatalf("missing body retirement must be cleaned synchronously: rec=%+v", rec)
	}
	entry, ok := st.entry(id)
	if !ok || entry.Generation <= oldPub.Generation {
		t.Fatalf("fallback entry = %+v ok=%v, old=%d", entry, ok, oldPub.Generation)
	}
	origin2 := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
		t.Fatal("fresh fallback object must HIT")
		return nil, nil
	}}
	resp2, err := eng.RoundTrip(t7Request(t, http.MethodGet, "/assets/a.css"), origin2)
	if err != nil {
		t.Fatalf("second roundtrip: %v", err)
	}
	if body := t7ReadBody(t, resp2); body != "fresh" {
		t.Fatalf("second body = %q, want fresh", body)
	}
	if origin2.calls != 0 {
		t.Fatalf("second origin calls = %d, want 0", origin2.calls)
	}
}

func TestT7BuildRevalidatedResponseHeaderRejectsUnsupportedStatus(t *testing.T) {
	old := t7Old304Meta(t, t4cIdentityN(66))
	old.Status = http.StatusNoContent
	_, reason := buildRevalidatedResponseHeader(old, t4cNow, nil)
	if reason != revalidateReasonStatus {
		t.Fatalf("reason = %s, want %s", reason, revalidateReasonStatus)
	}
}
