package cache

import (
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestObserveTrailerDecision(t *testing.T) {
	cases := []struct {
		name string
		resp *http.Response
		want trailerState
	}{
		{
			name: "present when Trailer map is non-nil",
			resp: &http.Response{ProtoMajor: 1, Header: http.Header{}, Trailer: http.Header{"X": nil}},
			want: trailerPresent,
		},
		{
			name: "absent when HTTP/1.1 non-chunked and no Trailer key",
			resp: &http.Response{ProtoMajor: 1, Header: http.Header{}},
			want: trailerAbsent,
		},
		{
			name: "unknown when HTTP/1.1 non-chunked but Trailer key has empty value",
			resp: &http.Response{ProtoMajor: 1, Header: http.Header{"Trailer": []string{""}}},
			want: trailerUnknown,
		},
		{
			name: "unknown when HTTP/1.1 non-chunked but Trailer key has nil slice",
			resp: &http.Response{ProtoMajor: 1, Header: http.Header{"Trailer": nil}},
			want: trailerUnknown,
		},
		{
			name: "unknown when HTTP/1.1 chunked and Trailer nil",
			resp: &http.Response{ProtoMajor: 1, Header: http.Header{}, TransferEncoding: []string{"chunked"}},
			want: trailerUnknown,
		},
		{
			name: "unknown when HTTP/2 and Trailer nil",
			resp: &http.Response{ProtoMajor: 2, Header: http.Header{}},
			want: trailerUnknown,
		},
		{
			name: "unknown for nil response",
			resp: nil,
			want: trailerUnknown,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := observeTrailer(tc.resp); got != tc.want {
				t.Fatalf("observeTrailer() = %v, want %v", got, tc.want)
			}
		})
	}
}

// unannouncedChunkedHandler forces chunked framing, then emits a trailer that
// was not declared in advance.
func unannouncedChunkedHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusOK)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	_, _ = io.WriteString(w, "hello-body")
	w.Header().Set(http.TrailerPrefix+"X-Checksum", "abc123")
}

// TR-01 runtime: HTTP/1.1 chunked with unannounced trailer must be undecidable
// at RoundTrip return, without reading the body. After EOF the trailer becomes
// visible, which proves that nil at return cannot be treated as absent.
func TestTrailerChunkedUnannouncedHTTP1Runtime(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(unannouncedChunkedHandler))
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.ProtoMajor != 1 {
		t.Fatalf("proto major = %d, want 1", resp.ProtoMajor)
	}
	if !hasChunkedTransfer(resp.TransferEncoding) {
		t.Fatalf("expected chunked framing, got %v", resp.TransferEncoding)
	}
	if resp.Trailer != nil {
		t.Fatalf("Trailer = %v, want nil at return for unannounced trailers", resp.Trailer)
	}
	if got := observeTrailer(resp); got != trailerUnknown {
		t.Fatalf("observeTrailer() = %v, want unknown for chunked unannounced", got)
	}

	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatal(err)
	}
	if resp.Trailer == nil {
		t.Fatal("HTTP/1.1 chunked unannounced Trailer should be visible after EOF; nil at return must be unknown")
	}
}

// TR-01 runtime: HTTP/2 chunked-equivalent unannounced trailer is invisible at
// RoundTrip return and only visible after EOF.
func TestTrailerChunkedUnannouncedHTTP2Runtime(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(unannouncedChunkedHandler))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	client := &http.Client{Transport: &http.Transport{
		ForceAttemptHTTP2: true,
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
	}}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.ProtoMajor != 2 {
		t.Fatalf("proto major = %d, want 2", resp.ProtoMajor)
	}
	if resp.Trailer != nil {
		t.Fatalf("Trailer = %v, want nil at return for unannounced trailers", resp.Trailer)
	}
	if got := observeTrailer(resp); got != trailerUnknown {
		t.Fatalf("observeTrailer() = %v, want unknown for HTTP/2 unannounced", got)
	}

	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatal(err)
	}
	if resp.Trailer == nil {
		t.Fatal("HTTP/2 unannounced Trailer should be visible after EOF")
	}
}

// TR-02 runtime: non-chunked response that still carries a Trailer header must
// be undecidable, not treated as a normal trailer-free response.
func TestTrailerNonChunkedWithTrailerHeaderRuntime(t *testing.T) {
	h := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "5")
		w.Header().Set("Trailer", "X-Checksum")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "hello")
	}
	srv := httptest.NewServer(http.HandlerFunc(h))
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if hasChunkedTransfer(resp.TransferEncoding) {
		t.Fatalf("expected non-chunked framing, got %v", resp.TransferEncoding)
	}
	if !headerHasKey(resp.Header, "Trailer") {
		t.Fatalf("server did not preserve Trailer header: %v", resp.Header)
	}
	if resp.Trailer != nil {
		t.Fatalf("Trailer = %v, want nil for non-chunked response", resp.Trailer)
	}
	if got := observeTrailer(resp); got != trailerUnknown {
		t.Fatalf("observeTrailer() = %v, want unknown for non-chunked with Trailer header", got)
	}
}
