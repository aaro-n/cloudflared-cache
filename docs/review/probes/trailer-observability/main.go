// Trailer observability probe.
//
// Purpose: determine, for the locked Go toolchain, whether an origin response's
// trailers are observable at the moment http.Response is returned by
// Transport.RoundTrip (i.e. before the caller reads the body), for HTTP/1.1 and
// HTTP/2.
//
// This is a standalone probe, not part of cloudflared and not the sampler
// implementation. Run with the locked toolchain:
//
//	GOTOOLCHAIN=go1.27.4 go run .
package main

import (
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
)

type observation struct {
	proto         string
	trailerHeader string
	trailerIsNil  bool
	keys          []string
	values        map[string]string
	contentLength int64
	transferEnc   string
}

func observe(resp *http.Response) observation {
	keys := make([]string, 0, len(resp.Trailer))
	values := make(map[string]string, len(resp.Trailer))
	for k, v := range resp.Trailer {
		keys = append(keys, k)
		values[k] = strings.Join(v, ",")
	}
	sort.Strings(keys)
	return observation{
		proto:         resp.Proto,
		trailerHeader: resp.Header.Get("Trailer"),
		trailerIsNil:  resp.Trailer == nil,
		keys:          keys,
		values:        values,
		contentLength: resp.ContentLength,
		transferEnc:   strings.Join(resp.TransferEncoding, ","),
	}
}

func render(o observation) string {
	if len(o.keys) == 0 {
		return "[]"
	}
	parts := make([]string, 0, len(o.keys))
	for _, k := range o.keys {
		parts = append(parts, fmt.Sprintf("%s=%q", k, o.values[k]))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// handler writes a 200 response. When withTrailer is true it declares trailer
// names up front and sets their values after the body is written.
func handler(withTrailer bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if withTrailer {
			w.Header().Set("Trailer", "X-Checksum, X-Extra")
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "hello-body-0123456789")
		if withTrailer {
			w.Header().Set("X-Checksum", "abc123")
			w.Header().Set("X-Extra", "z")
		}
	}
}

// handlerUnannounced sends trailers that are NOT declared up front, using the
// http.TrailerPrefix mechanism. This models origins that emit trailers without
// advertising their names in advance (legal for HTTP/2, unusual for HTTP/1.1).
func handlerUnannounced() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "hello-body-0123456789")
		w.Header().Set(http.TrailerPrefix+"X-Checksum", "abc123")
		w.Header().Set(http.TrailerPrefix+"X-Extra", "z")
	}
}

func h2Client() *http.Client {
	// ForceAttemptHTTP2 is required because a custom TLSClientConfig disables
	// automatic HTTP/2 negotiation. InsecureSkipVerify is acceptable for a
	// local probe against httptest's self-signed certificate.
	return &http.Client{
		Transport: &http.Transport{
			ForceAttemptHTTP2: true,
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
		},
	}
}

func run(label, url string, client *http.Client) {
	resp, err := client.Get(url)
	if err != nil {
		fmt.Printf("%-22s ERROR: %v\n\n", label, err)
		return
	}
	defer resp.Body.Close()

	before := observe(resp)
	body, readErr := io.ReadAll(resp.Body)
	after := observe(resp)

	fmt.Printf("=== %s ===\n", label)
	fmt.Printf("  proto=%s contentLength=%d transferEncoding=%q bodyLen=%d\n",
		before.proto, before.contentLength, before.transferEnc, len(body))
	if readErr != nil {
		fmt.Printf("  read error: %v\n", readErr)
	}
	fmt.Printf("  AT RoundTrip RETURN (before reading body):\n")
	fmt.Printf("    Header[\"Trailer\"]=%q  Trailer==nil:%v  Trailer=%s\n",
		before.trailerHeader, before.trailerIsNil, render(before))
	fmt.Printf("  AFTER reading body to EOF:\n")
	fmt.Printf("    Header[\"Trailer\"]=%q  Trailer==nil:%v  Trailer=%s\n",
		after.trailerHeader, after.trailerIsNil, render(after))
	fmt.Println()
}

func main() {
	// HTTP/1.1 over cleartext.
	h1Trailer := httptest.NewServer(handler(true))
	defer h1Trailer.Close()
	run("HTTP/1.1 with trailer", h1Trailer.URL, h1Trailer.Client())

	h1NoTrailer := httptest.NewServer(handler(false))
	defer h1NoTrailer.Close()
	run("HTTP/1.1 no trailer", h1NoTrailer.URL, h1NoTrailer.Client())

	// HTTP/2 over TLS.
	h2Trailer := httptest.NewUnstartedServer(handler(true))
	h2Trailer.EnableHTTP2 = true
	h2Trailer.StartTLS()
	defer h2Trailer.Close()
	run("HTTP/2 with trailer", h2Trailer.URL, h2Client())

	h2NoTrailer := httptest.NewUnstartedServer(handler(false))
	h2NoTrailer.EnableHTTP2 = true
	h2NoTrailer.StartTLS()
	defer h2NoTrailer.Close()
	run("HTTP/2 no trailer", h2NoTrailer.URL, h2Client())

	// Unannounced trailers (names not advertised in advance).
	h1Unannounced := httptest.NewServer(handlerUnannounced())
	defer h1Unannounced.Close()
	run("HTTP/1.1 unannounced", h1Unannounced.URL, h1Unannounced.Client())

	h2Unannounced := httptest.NewUnstartedServer(handlerUnannounced())
	h2Unannounced.EnableHTTP2 = true
	h2Unannounced.StartTLS()
	defer h2Unannounced.Close()
	run("HTTP/2 unannounced", h2Unannounced.URL, h2Client())
}
