package cache

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// revalidateReason names independent T7 304 failure paths. Keeping them
// distinct lets tests and callers distinguish validator/Date/Vary/CE/CL policy
// from generic admission or freshness failures.
type revalidateReason string

const (
	revalidateReasonNone                   revalidateReason = ""
	revalidateReasonInvalidInput           revalidateReason = "invalid_input"
	revalidateReasonMetadataInvalid        revalidateReason = "metadata_invalid"
	revalidateReasonStatus                 revalidateReason = "status"
	revalidateReasonValidatorMismatch      revalidateReason = "validator_mismatch"
	revalidateReasonDateInvalid            revalidateReason = "date_invalid"
	revalidateReasonDateMultiple           revalidateReason = "date_multiple"
	revalidateReasonContentLengthConflict  revalidateReason = "content_length_conflict"
	revalidateReasonHeaderInvalid          revalidateReason = "header_invalid"
	revalidateReasonNoStore                revalidateReason = "no_store"
	revalidateReasonPrivate                revalidateReason = "private"
	revalidateReasonVaryStar               revalidateReason = "vary_star"
	revalidateReasonVaryUnsupported        revalidateReason = "vary_unsupported"
	revalidateReasonContentEncodingPresent revalidateReason = "content_encoding_present"
	revalidateReasonContentEncodingEmpty   revalidateReason = "content_encoding_empty"
	revalidateReasonAdmissionUndecidable   revalidateReason = "admission_undecidable"
	revalidateReasonAdmissionRejected      revalidateReason = "admission_rejected"
	revalidateReasonFreshnessUndecidable   revalidateReason = "freshness_undecidable"
)

type revalidate304Result struct {
	OK              bool
	Reason          revalidateReason
	AdmissionReason responseReason
	FreshnessReason freshnessReason
	Merged          storedMetadata
	Freshness       freshnessDecision
	StatusCode      int
	BodyLength      int64
	SetCookie       []string
	FinalHeader     http.Header
}

// mergeRevalidate304 merges an internal origin 304 into the stored metadata and
// re-runs admission, Vary, freshness and header filtering. It never returns the
// 304 response or its status to the client: StatusCode always comes from the
// stored 200/203 object. 204 objects are not revalidated.
func mergeRevalidate304(
	old storedMetadata,
	resp *http.Response,
	req *http.Request,
	decision requestDecision,
	in freshnessInput,
	admissionCfg responseAdmissionConfig,
	defaults Freshness,
) revalidate304Result {
	if resp == nil || resp.StatusCode != http.StatusNotModified || req == nil {
		return revalidate304Result{Reason: revalidateReasonInvalidInput}
	}
	if err := old.validate(0); err != nil {
		return revalidate304Result{Reason: revalidateReasonMetadataInvalid}
	}
	if old.Status != http.StatusOK && old.Status != http.StatusNonAuthoritativeInfo {
		return revalidate304Result{Reason: revalidateReasonStatus}
	}

	raw := canonicalHeaderCopy(resp.Header)
	dateMissing, dateReason := validate304Date(raw)
	if dateReason != revalidateReasonNone {
		return revalidate304Result{Reason: dateReason}
	}
	if reason := validate304ContentLength(raw, old.BodyLength); reason != revalidateReasonNone {
		return revalidate304Result{Reason: reason}
	}
	if reason := validate304Validator(old, raw); reason != revalidateReasonNone {
		return revalidate304Result{Reason: reason}
	}
	filtered, _, ok := filterResponseHeaders(raw)
	if !ok {
		return revalidate304Result{Reason: revalidateReasonHeaderInvalid}
	}

	mergedHeader := canonicalHeaderCopy(old.Header)
	for name := range metadataHeaderAllowlist {
		key := http.CanonicalHeaderKey(name)
		if values, present := filtered[key]; present {
			mergedHeader[key] = append([]string(nil), values...)
		}
	}
	setCookie := append([]string(nil), filtered.Values("Set-Cookie")...)
	merged := old
	merged.Header = mergedHeader
	merged.ETag = mergedHeader.Get("Etag")
	merged.LastModified = mergedHeader.Get("Last-Modified")
	merged.ContentEncoding = mergedHeader.Get("Content-Encoding")
	merged.Freshness = storedFreshness{}

	evalResp := &http.Response{
		StatusCode:    old.Status,
		Header:        mergedHeader.Clone(),
		ContentLength: old.BodyLength,
		ProtoMajor:    1,
		ProtoMinor:    1,
	}
	admission := evaluateResponseAdmission(req, decision, evalResp, admissionCfg)
	if !admission.candidate() {
		return revalidate304Result{
			Reason:          admissionRevalidateReason(admission),
			AdmissionReason: admission.reason,
		}
	}

	freshHeader := mergedHeader.Clone()
	if dateMissing {
		freshHeader.Del("Date")
	}
	freshResp := &http.Response{
		StatusCode:    old.Status,
		Header:        freshHeader,
		ContentLength: old.BodyLength,
		ProtoMajor:    1,
		ProtoMinor:    1,
	}
	freshnessCfg := freshnessConfigFor(decision, defaults)
	freshness := evaluateFreshness(admission, freshResp, in, freshnessCfg)
	if freshness.state == freshnessUndecidable {
		return revalidate304Result{
			Reason:          revalidateReasonFreshnessUndecidable,
			FreshnessReason: freshness.reason,
		}
	}
	applyAbsoluteFreshness(&merged, freshness, decision, defaults, in)
	if err := merged.validate(0); err != nil {
		return revalidate304Result{Reason: revalidateReasonMetadataInvalid}
	}
	finalHeader, headerReason := buildRevalidatedResponseHeader(merged, in.Now, setCookie)
	if headerReason != revalidateReasonNone {
		return revalidate304Result{Reason: headerReason}
	}
	return revalidate304Result{
		OK:          true,
		Merged:      merged,
		Freshness:   freshness,
		StatusCode:  old.Status,
		BodyLength:  old.BodyLength,
		SetCookie:   setCookie,
		FinalHeader: finalHeader,
	}
}

func admissionRevalidateReason(admission responseDecision) revalidateReason {
	switch admission.reason {
	case responseReasonNoStore:
		return revalidateReasonNoStore
	case responseReasonPrivate:
		return revalidateReasonPrivate
	case responseReasonVaryStar:
		return revalidateReasonVaryStar
	case responseReasonVaryInvalid:
		return revalidateReasonVaryUnsupported
	case responseReasonContentEncoding:
		return revalidateReasonContentEncodingPresent
	case responseReasonContentEncodingEmpty:
		return revalidateReasonContentEncodingEmpty
	default:
		if admission.admission == responseNotAdmissible {
			return revalidateReasonAdmissionRejected
		}
		return revalidateReasonAdmissionUndecidable
	}
}

func validate304Date(h http.Header) (bool, revalidateReason) {
	values, present := h[http.CanonicalHeaderKey("Date")]
	if !present {
		return true, revalidateReasonNone
	}
	if len(values) == 0 {
		return false, revalidateReasonDateInvalid
	}
	if len(values) > 1 {
		return false, revalidateReasonDateMultiple
	}
	raw := trimOWS(values[0])
	if raw == "" {
		return false, revalidateReasonDateInvalid
	}
	if _, err := http.ParseTime(raw); err != nil {
		return false, revalidateReasonDateInvalid
	}
	return false, revalidateReasonNone
}

func validate304ContentLength(h http.Header, expected int64) revalidateReason {
	values, present := h[http.CanonicalHeaderKey("Content-Length")]
	if !present {
		return revalidateReasonNone
	}
	if len(values) == 0 {
		return revalidateReasonContentLengthConflict
	}
	have := false
	var parsed int64
	for _, line := range values {
		for _, raw := range strings.Split(line, ",") {
			part := trimOWS(raw)
			if part == "" {
				return revalidateReasonContentLengthConflict
			}
			n, ok := parseContentLengthValue(part)
			if !ok {
				return revalidateReasonContentLengthConflict
			}
			if !have {
				parsed = n
				have = true
				continue
			}
			if n != parsed {
				return revalidateReasonContentLengthConflict
			}
		}
	}
	if !have || parsed != expected {
		return revalidateReasonContentLengthConflict
	}
	return revalidateReasonNone
}

func validate304Validator(old storedMetadata, h http.Header) revalidateReason {
	oldETag := old.Header.Get("Etag")
	if oldETag == "" {
		oldETag = old.ETag
	}
	if oldETag != "" {
		return match304Validator(h, "Etag", oldETag)
	}
	oldLastModified := old.Header.Get("Last-Modified")
	if oldLastModified == "" {
		oldLastModified = old.LastModified
	}
	if oldLastModified != "" {
		return match304Validator(h, "Last-Modified", oldLastModified)
	}
	return revalidateReasonNone
}

func match304Validator(h http.Header, name, want string) revalidateReason {
	values, present := h[http.CanonicalHeaderKey(name)]
	if !present {
		return revalidateReasonNone
	}
	if len(values) != 1 || trimOWS(values[0]) != want {
		return revalidateReasonValidatorMismatch
	}
	return revalidateReasonNone
}

// requestSnapshot is a deep copy of the ingress request fields needed to build
// fresh origin requests. Context is intentionally not stored: callers pass the
// original Context via WithContext on each built request. Body is not copied
// because T7 excludes GET requests with a request Body.
type requestSnapshot struct {
	method           string
	url              url.URL
	header           http.Header
	host             string
	proto            string
	protoMajor       int
	protoMinor       int
	requestURI       string
	remoteAddr       string
	contentLength    int64
	transferEncoding []string
	trailer          http.Header
	tls              *tls.ConnectionState
}

func snapshotIngressRequest(req *http.Request) *requestSnapshot {
	if req == nil {
		return nil
	}
	s := &requestSnapshot{
		method:        req.Method,
		host:          req.Host,
		proto:         req.Proto,
		protoMajor:    req.ProtoMajor,
		protoMinor:    req.ProtoMinor,
		requestURI:    req.RequestURI,
		remoteAddr:    req.RemoteAddr,
		contentLength: req.ContentLength,
		tls:           req.TLS,
	}
	if req.URL != nil {
		s.url = *req.URL
		if req.URL.User != nil {
			user := *req.URL.User
			s.url.User = &user
		}
	}
	s.header = canonicalHeaderCopy(req.Header)
	if req.TransferEncoding != nil {
		s.transferEncoding = append([]string(nil), req.TransferEncoding...)
	}
	if req.Trailer != nil {
		s.trailer = req.Trailer.Clone()
	}
	return s
}

func (s *requestSnapshot) newRequest(ctx context.Context) *http.Request {
	if s == nil {
		return nil
	}
	u := s.url
	if s.url.User != nil {
		user := *s.url.User
		u.User = &user
	}
	r := &http.Request{
		Method:           s.method,
		URL:              &u,
		Header:           s.header.Clone(),
		Host:             s.host,
		Proto:            s.proto,
		ProtoMajor:       s.protoMajor,
		ProtoMinor:       s.protoMinor,
		RequestURI:       s.requestURI,
		RemoteAddr:       s.remoteAddr,
		ContentLength:    s.contentLength,
		TransferEncoding: append([]string(nil), s.transferEncoding...),
		TLS:              s.tls,
	}
	if s.trailer != nil {
		r.Trailer = s.trailer.Clone()
	}
	if ctx != nil {
		r = r.WithContext(ctx)
	}
	return r
}

func clearConditionalRequestHeaders(h http.Header) {
	if h == nil {
		return
	}
	for name := range h {
		switch {
		case strings.EqualFold(name, "If-None-Match"),
			strings.EqualFold(name, "If-Modified-Since"),
			strings.EqualFold(name, "If-Match"),
			strings.EqualFold(name, "If-Unmodified-Since"),
			strings.EqualFold(name, "If-Range"):
			delete(h, name)
		}
	}
}

func (s *requestSnapshot) conditionalRequest(ctx context.Context, useETag bool, validator string) *http.Request {
	r := s.newRequest(ctx)
	if r == nil {
		return nil
	}
	clearConditionalRequestHeaders(r.Header)
	if r.Header == nil {
		r.Header = make(http.Header)
	}
	if useETag {
		r.Header.Set("If-None-Match", validator)
	} else {
		r.Header.Set("If-Modified-Since", validator)
	}
	return r
}

func (s *requestSnapshot) unconditionalRequest(ctx context.Context) *http.Request {
	r := s.newRequest(ctx)
	if r == nil {
		return nil
	}
	clearConditionalRequestHeaders(r.Header)
	return r
}

// revalidateTeeBody forwards an origin 200 body to the client while streaming
// it into a new cache object. Completion reports whether the replacement was
// committed; read errors and early Close abort and invoke the failure callback.
type revalidateTeeBody struct {
	origin         io.ReadCloser
	stream         *streamWriter
	resp           *http.Response
	expectedLength int64
	trailerPending bool
	onDone         func(success bool)

	mu   sync.Mutex
	done bool
}

func newRevalidateTeeBody(origin io.ReadCloser, stream *streamWriter, expectedLength int64, trailerPending bool, resp *http.Response, onDone func(bool)) *revalidateTeeBody {
	return &revalidateTeeBody{
		origin:         origin,
		stream:         stream,
		resp:           resp,
		expectedLength: expectedLength,
		trailerPending: trailerPending,
		onDone:         onDone,
	}
}

func (t *revalidateTeeBody) Read(p []byte) (int, error) {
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

func (t *revalidateTeeBody) Close() error {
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
		t.fireDone(false)
	}
	return t.origin.Close()
}

func (t *revalidateTeeBody) complete(eof bool) {
	t.mu.Lock()
	if t.done {
		t.mu.Unlock()
		return
	}
	t.done = true
	if t.stream == nil {
		t.mu.Unlock()
		t.fireDone(eof)
		return
	}
	if !eof {
		t.stream.abortWithOutcome("aborted", "origin_read_error")
		t.mu.Unlock()
		t.fireDone(false)
		return
	}
	trailerOK := true
	if t.trailerPending && t.resp != nil {
		if len(t.resp.Trailer) > 0 || headerHasKey(t.resp.Header, "Trailer") {
			trailerOK = false
		}
	}
	err := t.stream.finish(context.Background(), t.expectedLength, trailerOK)
	t.mu.Unlock()
	t.fireDone(err == nil)
}

func (t *revalidateTeeBody) fireDone(success bool) {
	t.mu.Lock()
	cb := t.onDone
	t.onDone = nil
	t.mu.Unlock()
	if cb != nil {
		cb(success)
	}
}

var _ io.ReadCloser = (*revalidateTeeBody)(nil)

// buildRevalidatedResponseHeader constructs the current client response header
// from stored/merged metadata plus the one-time Set-Cookie list. Age is always
// recomputed and Set-Cookie is never written into shared metadata.
func buildRevalidatedResponseHeader(meta storedMetadata, now time.Time, setCookie []string) (http.Header, revalidateReason) {
	if meta.Status != http.StatusOK && meta.Status != http.StatusNonAuthoritativeInfo {
		return nil, revalidateReasonStatus
	}
	header, _, ok := filterResponseHeaders(meta.Header)
	if !ok {
		return nil, revalidateReasonHeaderInvalid
	}
	if header == nil {
		header = make(http.Header)
	}
	header.Set("Content-Length", strconv.FormatInt(meta.BodyLength, 10))
	header.Set("Age", strconv.FormatInt(cacheCurrentAge(meta.Freshness, now), 10))
	header.Del("Set-Cookie")
	for _, value := range setCookie {
		header.Add("Set-Cookie", value)
	}
	return header, revalidateReasonNone
}

func selectRevalidateValidator(old storedMetadata) (useETag bool, validator string) {
	if old.ETag != "" {
		return true, old.ETag
	}
	if value := old.Header.Get("Etag"); value != "" {
		return true, value
	}
	if old.LastModified != "" {
		return false, old.LastModified
	}
	if value := old.Header.Get("Last-Modified"); value != "" {
		return false, value
	}
	return false, ""
}
