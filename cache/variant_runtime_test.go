package cache

import (
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func variantRequest(t *testing.T, ae []string, headers map[string][]string) *http.Request {
	t.Helper()
	req := absoluteRequest(t, "https://example.com/assets/a.css")
	req.Header.Del("Accept-Encoding")
	if ae != nil {
		req.Header["Accept-Encoding"] = append([]string(nil), ae...)
	}
	for name, values := range headers {
		req.Header[http.CanonicalHeaderKey(name)] = append([]string(nil), values...)
	}
	return req
}

func variantEligibleDecision(t *testing.T, req *http.Request) requestDecision {
	t.Helper()
	eng := newTestEngine(t, enabledTestConfig(Rule{
		Name: "all", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Enabled: true,
	}))
	decision := eng.evaluateRequest(req)
	if !decision.eligible {
		t.Fatalf("request is not eligible: %s", decision.reason)
	}
	return decision
}

func variantResponse(vary []string) *http.Response {
	h := make(http.Header)
	for _, v := range vary {
		h.Add("Vary", v)
	}
	return &http.Response{StatusCode: http.StatusOK, Header: h, Body: http.NoBody}
}

type trackingBody struct {
	reads  int
	closes int
	data   string
	pos    int
}

func (b *trackingBody) Read(p []byte) (int, error) {
	b.reads++
	if b.pos >= len(b.data) {
		return 0, io.EOF
	}
	n := copy(p, b.data[b.pos:])
	b.pos += n
	return n, nil
}

func (b *trackingBody) Close() error {
	b.closes++
	return nil
}

func TestEvaluateResponseVariantImplicitAE(t *testing.T) {
	req := variantRequest(t, []string{"gzip"}, nil)
	decision := variantEligibleDecision(t, req)

	vd := evaluateResponseVariant(req, decision, variantResponse(nil))
	if !vd.computed || vd.reason != variantComputed {
		t.Fatalf("computed=%v reason=%s", vd.computed, vd.reason)
	}
	if len(vd.names) != 0 {
		t.Fatalf("names=%v, want none", vd.names)
	}

	// No response Vary still carries exactly one implicit AE dimension.
	want, err := variantKeyForCanonicalAE(req.Header, nil, decision.aeCanonical)
	if err != nil {
		t.Fatalf("canonical AE key: %v", err)
	}
	if vd.key != want {
		t.Fatalf("runtime key != canonical AE key: %+v vs %+v", vd.key, want)
	}
	fromHeader, err := variantKeyFor(req.Header, nil)
	if err != nil {
		t.Fatalf("header AE key: %v", err)
	}
	if vd.key != fromHeader {
		t.Fatalf("runtime key != variantKeyFor key: %+v vs %+v", vd.key, fromHeader)
	}
}

func TestEvaluateResponseVariantExplicitAEIsDeduped(t *testing.T) {
	req := variantRequest(t, []string{"gzip"}, nil)
	decision := variantEligibleDecision(t, req)

	noVary := evaluateResponseVariant(req, decision, variantResponse(nil))
	explicitAE := evaluateResponseVariant(req, decision, variantResponse([]string{"Accept-Encoding"}))
	if !noVary.computed || !explicitAE.computed {
		t.Fatalf("both variants should compute: %s / %s", noVary.reason, explicitAE.reason)
	}
	if len(explicitAE.names) != 0 {
		t.Fatalf("explicit AE must be removed from explicit names: %v", explicitAE.names)
	}
	if noVary.key != explicitAE.key {
		t.Fatalf("explicit and implicit AE produced different keys: %+v vs %+v", noVary.key, explicitAE.key)
	}
}

func TestEvaluateResponseVariantDifferentAE(t *testing.T) {
	gzipReq := variantRequest(t, []string{"gzip"}, nil)
	brReq := variantRequest(t, []string{"br"}, nil)
	gzipKey := evaluateResponseVariant(gzipReq, variantEligibleDecision(t, gzipReq), variantResponse(nil))
	brKey := evaluateResponseVariant(brReq, variantEligibleDecision(t, brReq), variantResponse(nil))

	if !gzipKey.computed || !brKey.computed {
		t.Fatalf("both AE variants should compute: %s / %s", gzipKey.reason, brKey.reason)
	}
	if gzipKey.key.hash == brKey.key.hash {
		t.Fatal("different Accept-Encoding values must not share a variant hash")
	}
}

func TestEvaluateResponseVariantLanguage(t *testing.T) {
	en := variantRequest(t, []string{"gzip"}, map[string][]string{"Accept-Language": {"en"}})
	fr := variantRequest(t, []string{"gzip"}, map[string][]string{"Accept-Language": {"fr"}})
	enDecision := variantEligibleDecision(t, en)
	frDecision := variantEligibleDecision(t, fr)

	enVariant := evaluateResponseVariant(en, enDecision, variantResponse([]string{"Accept-Language"}))
	if !enVariant.computed {
		t.Fatalf("en variant not computed: %s", enVariant.reason)
	}
	if !reflect.DeepEqual(enVariant.names, []string{"accept-language"}) {
		t.Fatalf("names=%v", enVariant.names)
	}
	frVariant := evaluateResponseVariant(fr, frDecision, variantResponse([]string{"Accept-Language"}))
	if !frVariant.computed {
		t.Fatalf("fr variant not computed: %s", frVariant.reason)
	}
	if enVariant.key.hash == frVariant.key.hash {
		t.Fatal("different Accept-Language values must not share a variant hash")
	}

	// Same value must produce the same identity.
	enAgain := evaluateResponseVariant(en, enDecision, variantResponse([]string{"Accept-Language"}))
	if enVariant.key != enAgain.key {
		t.Fatal("same request variant produced different identities")
	}
}

func TestEvaluateResponseVariantMissingVsEmpty(t *testing.T) {
	missing := variantRequest(t, []string{"gzip"}, nil)
	empty := variantRequest(t, []string{"gzip"}, map[string][]string{"Accept-Language": {""}})
	missingDecision := variantEligibleDecision(t, missing)
	emptyDecision := variantEligibleDecision(t, empty)

	missingVariant := evaluateResponseVariant(missing, missingDecision, variantResponse([]string{"Accept-Language"}))
	emptyVariant := evaluateResponseVariant(empty, emptyDecision, variantResponse([]string{"Accept-Language"}))
	if !missingVariant.computed || !emptyVariant.computed {
		t.Fatalf("both variants should compute: %s / %s", missingVariant.reason, emptyVariant.reason)
	}
	if missingVariant.key.size != emptyVariant.key.size {
		t.Fatalf("sizes differ: %d vs %d", missingVariant.key.size, emptyVariant.key.size)
	}
	if missingVariant.key.hash == emptyVariant.key.hash {
		t.Fatal("missing and explicit-empty Vary field must have different identities")
	}
}

func TestEvaluateResponseVariantFieldLineBoundaryAndOrder(t *testing.T) {
	oneLine := variantRequest(t, []string{"gzip"}, map[string][]string{"Accept-Language": {"a,b"}})
	twoLines := variantRequest(t, []string{"gzip"}, map[string][]string{"Accept-Language": {"a", "b"}})
	reversed := variantRequest(t, []string{"gzip"}, map[string][]string{"Accept-Language": {"b", "a"}})

	one := evaluateResponseVariant(oneLine, variantEligibleDecision(t, oneLine), variantResponse([]string{"Accept-Language"}))
	two := evaluateResponseVariant(twoLines, variantEligibleDecision(t, twoLines), variantResponse([]string{"Accept-Language"}))
	rev := evaluateResponseVariant(reversed, variantEligibleDecision(t, reversed), variantResponse([]string{"Accept-Language"}))
	for name, v := range map[string]variantDecision{"one": one, "two": two, "reversed": rev} {
		if !v.computed {
			t.Fatalf("%s not computed: %s", name, v.reason)
		}
	}
	if one.key.hash == two.key.hash {
		t.Fatal("single field line and two field lines must have different identities")
	}
	if two.key.hash == rev.key.hash {
		t.Fatal("field-line order must be part of the identity")
	}
}

func TestVariantDecisionUsableKeyGatesBypass(t *testing.T) {
	req := variantRequest(t, []string{"gzip"}, nil)
	decision := variantEligibleDecision(t, req)

	computed := evaluateResponseVariant(req, decision, variantResponse(nil))
	if _, ok := computed.usableKey(); !ok {
		t.Fatalf("computed variant should expose a usable key, reason=%s", computed.reason)
	}
	for name, vd := range map[string]variantDecision{
		"star":    evaluateResponseVariant(req, decision, variantResponse([]string{"*"})),
		"invalid": evaluateResponseVariant(req, decision, variantResponse([]string{"a/b"})),
	} {
		if _, ok := vd.usableKey(); ok {
			t.Fatalf("%s variant exposed a usable key", name)
		}
	}
}

func TestEvaluateResponseVariantStar(t *testing.T) {
	req := variantRequest(t, []string{"gzip"}, nil)
	vd := evaluateResponseVariant(req, variantEligibleDecision(t, req), variantResponse([]string{"*"}))
	if vd.computed || vd.reason != variantVaryStar {
		t.Fatalf("computed=%v reason=%s", vd.computed, vd.reason)
	}
	if vd.key != (variantKey{}) || vd.names != nil {
		t.Fatalf("star returned partial result: %+v", vd)
	}
}

func TestEvaluateResponseVariantInvalid(t *testing.T) {
	req := variantRequest(t, []string{"gzip"}, nil)
	vd := evaluateResponseVariant(req, variantEligibleDecision(t, req), variantResponse([]string{"a/b"}))
	if vd.computed || vd.reason != variantVaryInvalid {
		t.Fatalf("computed=%v reason=%s", vd.computed, vd.reason)
	}
	if vd.key != (variantKey{}) || vd.names != nil {
		t.Fatalf("invalid Vary returned partial result: %+v", vd)
	}
}

func TestEvaluateResponseVariantBudget(t *testing.T) {
	req := variantRequest(t, []string{"gzip"}, map[string][]string{
		"X-Large": {strings.Repeat("a", maxVariantSize)},
	})
	vd := evaluateResponseVariant(req, variantEligibleDecision(t, req), variantResponse([]string{"X-Large"}))
	if vd.computed || vd.reason != variantBudgetExceeded {
		t.Fatalf("computed=%v reason=%s", vd.computed, vd.reason)
	}
	if vd.key != (variantKey{}) {
		t.Fatalf("budget overflow returned partial key: %+v", vd)
	}
}

func TestEvaluateResponseVariantBypassRequest(t *testing.T) {
	req := variantRequest(t, []string{"gzip"}, nil)
	req.Header.Set("Authorization", "Bearer secret")
	eng := newTestEngine(t, enabledTestConfig(Rule{
		Name: "all", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Enabled: true,
	}))
	decision := eng.evaluateRequest(req)
	if decision.eligible {
		t.Fatal("authorization request must not be eligible")
	}

	vd := evaluateResponseVariant(req, decision, variantResponse([]string{"Accept-Language"}))
	if vd.computed || vd.reason != variantRequestBypass {
		t.Fatalf("computed=%v reason=%s", vd.computed, vd.reason)
	}
	if vd.key != (variantKey{}) || vd.names != nil {
		t.Fatalf("bypass request produced a variant: %+v", vd)
	}
}

func TestEvaluateResponseVariantInvalidInput(t *testing.T) {
	if vd := evaluateResponseVariant(nil, requestDecision{}, nil); vd.computed || vd.reason != variantInvalidInput {
		t.Fatalf("nil input: computed=%v reason=%s", vd.computed, vd.reason)
	}
	req := variantRequest(t, []string{"gzip"}, nil)
	decision := variantEligibleDecision(t, req)
	if vd := evaluateResponseVariant(req, decision, nil); vd.computed || vd.reason != variantInvalidInput {
		t.Fatalf("nil response: computed=%v reason=%s", vd.computed, vd.reason)
	}
}

func TestEvaluateResponseVariantDoesNotMutateOrConsume(t *testing.T) {
	body := &trackingBody{data: "payload"}
	req := variantRequest(t, []string{"gzip"}, map[string][]string{"Accept-Language": {"en"}})
	decision := variantEligibleDecision(t, req)
	resp := &http.Response{
		StatusCode: http.StatusCreated,
		Header:     http.Header{"Vary": {"Accept-Language"}},
		Body:       body,
	}
	reqHeaders := req.Header.Clone()
	respHeaders := resp.Header.Clone()
	status := resp.StatusCode

	vd := evaluateResponseVariant(req, decision, resp)
	if !vd.computed {
		t.Fatalf("variant not computed: %s", vd.reason)
	}
	if !reflect.DeepEqual(req.Header, reqHeaders) {
		t.Fatal("request headers were mutated")
	}
	if !reflect.DeepEqual(resp.Header, respHeaders) {
		t.Fatal("response headers were mutated")
	}
	if resp.StatusCode != status || resp.Body != body {
		t.Fatal("response status or body reference was mutated")
	}
	if body.reads != 0 || body.closes != 0 {
		t.Fatalf("body was consumed: reads=%d closes=%d", body.reads, body.closes)
	}
}

func TestVariantKeyForCanonicalAEMatchesHeaderParser(t *testing.T) {
	req := variantRequest(t, []string{"gzip;q=1, br;q=0.5"}, map[string][]string{"Accept-Language": {"en"}})
	decision := variantEligibleDecision(t, req)
	names := t2ParseVary(t, "Accept-Language")

	fromHeader, err := variantKeyFor(req.Header, names)
	if err != nil {
		t.Fatalf("variantKeyFor: %v", err)
	}
	fromCanonical, err := variantKeyForCanonicalAE(req.Header, names, decision.aeCanonical)
	if err != nil {
		t.Fatalf("variantKeyForCanonicalAE: %v", err)
	}
	if fromHeader != fromCanonical {
		t.Fatalf("canonical AE path changed the key: %+v vs %+v", fromHeader, fromCanonical)
	}

	key, err := variantKeyForCanonicalAE(req.Header, names, "")
	if !isBypassReason(err, bypassReasonAEInvalid) {
		t.Fatalf("empty canonical AE error = %v", err)
	}
	if key != (variantKey{}) {
		t.Fatalf("empty canonical AE returned partial key: %+v", key)
	}
}

func isBypassReason(err error, want bypassReason) bool {
	return errors.Is(err, want)
}

type variantOrigin struct {
	resp  *http.Response
	calls int
}

func (o *variantOrigin) RoundTrip(*http.Request) (*http.Response, error) {
	o.calls++
	return o.resp, nil
}

func TestEngineVariantRuntimeDoesNotMutateResponse(t *testing.T) {
	body := &trackingBody{data: "ok"}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Vary": {"Accept-Language"}},
		Body:       body,
	}
	origin := &variantOrigin{resp: resp}
	eng := newTestEngine(t, enabledTestConfig(Rule{
		Name: "all", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Enabled: true,
	}))
	req := variantRequest(t, []string{"gzip"}, map[string][]string{"Accept-Language": {"en"}})

	got, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if got != resp {
		t.Fatal("engine replaced the origin response")
	}
	if origin.calls != 1 {
		t.Fatalf("origin calls=%d want 1", origin.calls)
	}
	if body.reads != 0 || body.closes != 0 {
		t.Fatalf("engine consumed the origin body: reads=%d closes=%d", body.reads, body.closes)
	}
	if got.StatusCode != http.StatusOK || got.Header.Get("Vary") != "Accept-Language" {
		t.Fatal("engine mutated the origin response")
	}
}
