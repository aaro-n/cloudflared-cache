package cache

import (
	"net/http"
	"reflect"
	"testing"
	"time"
)

var (
	freshT0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	freshT1 = freshT0.Add(2 * time.Second) // response_time
	freshT2 = freshT1.Add(8 * time.Second) // now: delay=2s, resident=8s, age=10s
)

func freshDurationPtr(d time.Duration) *time.Duration { return &d }

func freshPolicy(t *testing.T, values ...string) cacheControlPolicy {
	t.Helper()
	cc, err := parseCacheControlPolicy(values)
	if err != nil {
		t.Fatalf("parse cache-control %v: %v", values, err)
	}
	return cc
}

func freshCandidate(t *testing.T, values ...string) responseDecision {
	t.Helper()
	cc := freshPolicy(t, values...)
	return responseDecision{
		admission:    responseAdmissible,
		reason:       responseReasonAdmissible,
		cacheControl: cc,
		revalidate:   cc.NoCache,
	}
}

func freshResponse(h http.Header) *http.Response {
	if h == nil {
		h = make(http.Header)
	}
	return &http.Response{StatusCode: http.StatusOK, Header: h, Body: http.NoBody}
}

func TestFreshnessLifetimeAndState(t *testing.T) {
	in := freshnessInput{RequestTime: freshT0, ResponseTime: freshT1, Now: freshT2}

	tests := []struct {
		name string

		cc      []string
		noDate  bool
		mutate  func(http.Header)
		ruleTTL *time.Duration

		wantState       freshnessState
		wantReason      freshnessReason
		wantSource      freshnessSource
		wantLifetime    time.Duration
		wantAge         *time.Duration
		wantDateMissing bool
	}{
		{
			name: "s-maxage wins over max-age and expires",
			cc:   []string{"max-age=30, s-maxage=60"},
			mutate: func(h http.Header) {
				h.Set("Expires", freshT1.Add(120*time.Second).Format(http.TimeFormat))
			},
			wantState: freshnessFresh, wantReason: freshnessReasonFresh, wantSource: freshnessSourceSMaxAge, wantLifetime: 60 * time.Second,
		},
		{
			name: "smaller s-maxage still wins over max-age",
			cc:   []string{"max-age=120, s-maxage=20"},
			mutate: func(h http.Header) {
				h.Set("Expires", freshT1.Add(120*time.Second).Format(http.TimeFormat))
			},
			wantState: freshnessFresh, wantReason: freshnessReasonFresh, wantSource: freshnessSourceSMaxAge, wantLifetime: 20 * time.Second,
		},
		{
			name: "max-age wins over expires",
			cc:   []string{"max-age=30"},
			mutate: func(h http.Header) {
				h.Set("Expires", freshT1.Add(120*time.Second).Format(http.TimeFormat))
			},
			wantState: freshnessFresh, wantReason: freshnessReasonFresh, wantSource: freshnessSourceMaxAge, wantLifetime: 30 * time.Second,
		},
		{
			name: "expires minus date",
			mutate: func(h http.Header) {
				h.Set("Expires", freshT1.Add(60*time.Second).Format(http.TimeFormat))
			},
			wantState: freshnessFresh, wantReason: freshnessReasonFresh, wantSource: freshnessSourceExpires, wantLifetime: 60 * time.Second,
		},
		{
			name:   "expires missing date uses receipt time",
			noDate: true,
			mutate: func(h http.Header) {
				h.Set("Expires", freshT1.Add(60*time.Second).Format(http.TimeFormat))
			},
			wantState: freshnessFresh, wantReason: freshnessReasonFresh, wantSource: freshnessSourceExpires, wantLifetime: 60 * time.Second, wantDateMissing: true,
		},
		{
			name: "expires equal date is stale",
			mutate: func(h http.Header) {
				h.Set("Expires", freshT1.Format(http.TimeFormat))
			},
			wantState: freshnessStale, wantReason: freshnessReasonStale, wantSource: freshnessSourceExpires,
		},
		{
			name: "expires in the past is stale",
			mutate: func(h http.Header) {
				h.Set("Expires", freshT1.Add(-time.Second).Format(http.TimeFormat))
			},
			wantState: freshnessStale, wantReason: freshnessReasonStale, wantSource: freshnessSourceExpires,
		},
		{
			name: "expires zero string is already expired",
			mutate: func(h http.Header) {
				h.Set("Expires", "0")
			},
			wantState: freshnessStale, wantReason: freshnessReasonStale, wantSource: freshnessSourceExpires,
		},
		{
			name: "expires garbage is already expired",
			mutate: func(h http.Header) {
				h.Set("Expires", "not-a-date")
			},
			wantState: freshnessStale, wantReason: freshnessReasonStale, wantSource: freshnessSourceExpires,
		},
		{
			name: "multiple identical expires are used",
			mutate: func(h http.Header) {
				v := freshT1.Add(60 * time.Second).Format(http.TimeFormat)
				h["Expires"] = []string{v, v}
			},
			wantState: freshnessFresh, wantReason: freshnessReasonFresh, wantSource: freshnessSourceExpires, wantLifetime: 60 * time.Second,
		},
		{
			name: "multiple different expires are stale",
			mutate: func(h http.Header) {
				h["Expires"] = []string{
					freshT1.Add(60 * time.Second).Format(http.TimeFormat),
					freshT1.Add(61 * time.Second).Format(http.TimeFormat),
				}
			},
			wantState: freshnessStale, wantReason: freshnessReasonStale, wantSource: freshnessSourceExpires,
		},
		{
			name: "mixed valid and invalid expires are stale",
			mutate: func(h http.Header) {
				h["Expires"] = []string{
					freshT1.Add(60 * time.Second).Format(http.TimeFormat),
					"not-a-date",
				}
			},
			wantState: freshnessStale, wantReason: freshnessReasonStale, wantSource: freshnessSourceExpires,
		},
		{
			name:      "rule ttl fallback",
			ruleTTL:   freshDurationPtr(45 * time.Second),
			wantState: freshnessFresh, wantReason: freshnessReasonFresh, wantSource: freshnessSourceRuleTTL, wantLifetime: 45 * time.Second,
		},
		{
			name:      "rule ttl zero is stale",
			ruleTTL:   freshDurationPtr(0),
			wantState: freshnessStale, wantReason: freshnessReasonStale, wantSource: freshnessSourceRuleTTL,
		},
		{
			name:      "rule ttl negative is invalid",
			ruleTTL:   freshDurationPtr(-time.Second),
			wantState: freshnessUndecidable, wantReason: freshnessReasonRuleTTLInvalid, wantSource: freshnessSourceNone,
		},
		{
			name:       "no explicit freshness and no rule ttl",
			wantState:  freshnessUndecidable,
			wantReason: freshnessReasonNoExplicitFreshness,
			wantSource: freshnessSourceNone,
		},
		{
			name:      "max-age zero does not fall back to rule ttl",
			cc:        []string{"max-age=0"},
			ruleTTL:   freshDurationPtr(45 * time.Second),
			wantState: freshnessStale, wantReason: freshnessReasonStale, wantSource: freshnessSourceMaxAge,
		},
		{
			name: "invalid expires does not fall back to rule ttl",
			mutate: func(h http.Header) {
				h.Set("Expires", "0")
			},
			ruleTTL:   freshDurationPtr(45 * time.Second),
			wantState: freshnessStale, wantReason: freshnessReasonStale, wantSource: freshnessSourceExpires,
		},
		{
			name:       "public without explicit freshness has no freshness",
			cc:         []string{"public"},
			wantState:  freshnessUndecidable,
			wantReason: freshnessReasonNoExplicitFreshness,
			wantSource: freshnessSourceNone,
		},
		{
			name:         "max-age overflow saturates",
			cc:           []string{"max-age=9223372036854775807"},
			wantState:    freshnessFresh,
			wantReason:   freshnessReasonFresh,
			wantSource:   freshnessSourceMaxAge,
			wantLifetime: time.Duration(maxDeltaSeconds) * time.Second,
		},
		{
			name:         "s-maxage overflow saturates",
			cc:           []string{"s-maxage=9223372036854775807"},
			wantState:    freshnessFresh,
			wantReason:   freshnessReasonFresh,
			wantSource:   freshnessSourceSMaxAge,
			wantLifetime: time.Duration(maxDeltaSeconds) * time.Second,
		},
		{
			name: "invalid date is undecidable",
			mutate: func(h http.Header) {
				h.Set("Date", "not-a-date")
			},
			cc:        []string{"max-age=60"},
			wantState: freshnessUndecidable, wantReason: freshnessReasonDateInvalid, wantSource: freshnessSourceNone,
		},
		{
			name: "empty date is invalid not missing",
			mutate: func(h http.Header) {
				h["Date"] = []string{""}
			},
			cc:        []string{"max-age=60"},
			wantState: freshnessUndecidable, wantReason: freshnessReasonDateInvalid, wantSource: freshnessSourceNone,
		},
		{
			name: "multiple dates are undecidable",
			mutate: func(h http.Header) {
				v := freshT1.Format(http.TimeFormat)
				h["Date"] = []string{v, v}
			},
			cc:        []string{"max-age=60"},
			wantState: freshnessUndecidable, wantReason: freshnessReasonDateMultiple, wantSource: freshnessSourceNone,
		},
		{
			name: "invalid age is ignored and does not block freshness",
			cc:   []string{"max-age=60"},
			mutate: func(h http.Header) {
				h.Set("Age", "abc")
			},
			wantState: freshnessFresh, wantReason: freshnessReasonFresh, wantSource: freshnessSourceMaxAge, wantLifetime: 60 * time.Second,
		},
		{
			name: "negative age is ignored and does not block freshness",
			cc:   []string{"max-age=60"},
			mutate: func(h http.Header) {
				h.Set("Age", "-5")
			},
			wantState: freshnessFresh, wantReason: freshnessReasonFresh, wantSource: freshnessSourceMaxAge, wantLifetime: 60 * time.Second,
		},
		{
			name: "age list uses first member",
			cc:   []string{"max-age=60"},
			mutate: func(h http.Header) {
				h.Set("Age", "0, 9999")
			},
			wantState: freshnessFresh, wantReason: freshnessReasonFresh, wantSource: freshnessSourceMaxAge, wantLifetime: 60 * time.Second,
		},
		{
			name: "age overflow makes response stale",
			cc:   []string{"max-age=9223372036854775807"},
			mutate: func(h http.Header) {
				h.Set("Age", "999999999999999999999999")
			},
			wantState: freshnessStale, wantReason: freshnessReasonStale, wantSource: freshnessSourceMaxAge,
			wantLifetime: time.Duration(maxDeltaSeconds) * time.Second,
			wantAge:      freshDurationPtr(time.Duration(maxDeltaSeconds) * time.Second),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := make(http.Header)
			if !tc.noDate {
				h.Set("Date", freshT1.Format(http.TimeFormat))
			}
			if tc.mutate != nil {
				tc.mutate(h)
			}
			got := evaluateFreshness(
				freshCandidate(t, tc.cc...),
				freshResponse(h),
				in,
				freshnessConfig{RuleTTL: tc.ruleTTL},
			)
			if got.state != tc.wantState || got.reason != tc.wantReason {
				t.Fatalf("state=%v reason=%s, want %v/%s", got.state, got.reason, tc.wantState, tc.wantReason)
			}
			if got.source != tc.wantSource {
				t.Fatalf("source=%v want %v", got.source, tc.wantSource)
			}
			if got.lifetime != tc.wantLifetime {
				t.Fatalf("lifetime=%v want %v", got.lifetime, tc.wantLifetime)
			}
			if got.dateMissing != tc.wantDateMissing {
				t.Fatalf("dateMissing=%v want %v", got.dateMissing, tc.wantDateMissing)
			}
			if tc.wantState != freshnessUndecidable {
				wantAge := 10 * time.Second
				if tc.wantAge != nil {
					wantAge = *tc.wantAge
				}
				if got.currentAge != wantAge {
					t.Fatalf("currentAge=%v want %v", got.currentAge, wantAge)
				}
			}
		})
	}
}

func TestParseResponseDate(t *testing.T) {
	valid := freshT1.Format(http.TimeFormat)
	tests := []struct {
		name     string
		values   []string
		wantDate time.Time
		missing  bool
		ok       bool
		reason   freshnessReason
	}{
		{"missing", nil, freshT1, true, true, ""},
		{"valid", []string{valid}, freshT1, false, true, ""},
		{"whitespace", []string{" " + valid + " "}, freshT1, false, true, ""},
		{"empty", []string{""}, time.Time{}, false, false, freshnessReasonDateInvalid},
		{"invalid", []string{"nonsense"}, time.Time{}, false, false, freshnessReasonDateInvalid},
		{"multiple", []string{valid, valid}, time.Time{}, false, false, freshnessReasonDateMultiple},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var h http.Header
			if tc.values != nil {
				h = http.Header{"Date": tc.values}
			}
			date, missing, ok, reason := parseResponseDate(h, freshT1)
			if !date.Equal(tc.wantDate) || missing != tc.missing || ok != tc.ok || reason != tc.reason {
				t.Fatalf("date=%v missing=%v ok=%v reason=%s, want %v/%v/%v/%s",
					date, missing, ok, reason, tc.wantDate, tc.missing, tc.ok, tc.reason)
			}
		})
	}
}

func TestFreshnessReuseFlags(t *testing.T) {
	in := freshnessInput{RequestTime: freshT0, ResponseTime: freshT1, Now: freshT2}

	tests := []struct {
		name string

		cc      []string
		cfg     freshnessConfig
		ruleTTL *time.Duration

		wantState        freshnessState
		wantRevalidate   bool
		wantStaleAllowed bool
		wantImmutable    bool
		wantUsable       bool
		wantServeStale   bool
	}{
		{
			name:      "fresh plain response is reusable",
			cc:        []string{"max-age=60"},
			wantState: freshnessFresh, wantStaleAllowed: true, wantUsable: true,
		},
		{
			name:      "fresh no-cache requires validation",
			cc:        []string{"no-cache, max-age=60"},
			wantState: freshnessFresh, wantRevalidate: true, wantUsable: false,
		},
		{
			name:      "ignore_origin_no_cache only clears no-cache revalidation",
			cc:        []string{"no-cache, max-age=60"},
			cfg:       freshnessConfig{IgnoreOriginNoCache: true},
			wantState: freshnessFresh, wantRevalidate: false, wantStaleAllowed: false, wantUsable: true,
		},
		{
			name:      "stale must-revalidate cannot be served stale",
			cc:        []string{"must-revalidate, max-age=0"},
			wantState: freshnessStale, wantStaleAllowed: false, wantServeStale: false,
		},
		{
			name:      "stale proxy-revalidate cannot be served stale",
			cc:        []string{"proxy-revalidate, max-age=0"},
			wantState: freshnessStale, wantStaleAllowed: false, wantServeStale: false,
		},
		{
			name:      "stale s-maxage implies proxy-revalidate",
			cc:        []string{"s-maxage=0"},
			wantState: freshnessStale, wantStaleAllowed: false, wantServeStale: false,
		},
		{
			name:      "stale no-cache cannot be served stale",
			cc:        []string{"no-cache, max-age=0"},
			wantState: freshnessStale, wantRevalidate: true, wantStaleAllowed: false, wantServeStale: false,
		},
		{
			name:      "stale plain response allows stale",
			cc:        []string{"max-age=0"},
			wantState: freshnessStale, wantStaleAllowed: true, wantServeStale: true,
		},
		{
			name:      "fresh immutable is reusable",
			cc:        []string{"immutable, max-age=60"},
			wantState: freshnessFresh, wantStaleAllowed: true, wantImmutable: true, wantUsable: true,
		},
		{
			name:      "expired immutable does not extend freshness",
			cc:        []string{"immutable, max-age=0"},
			wantState: freshnessStale, wantStaleAllowed: true, wantImmutable: true, wantServeStale: true,
		},
		{
			name:      "public does not create freshness",
			cc:        []string{"public"},
			wantState: freshnessUndecidable,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := http.Header{"Date": {freshT1.Format(http.TimeFormat)}}
			cfg := tc.cfg
			cfg.RuleTTL = tc.ruleTTL
			adm := freshCandidate(t, tc.cc...)
			got := evaluateFreshness(adm, freshResponse(h), in, cfg)
			usable := got.usableWithoutValidation(adm)
			if got.state != tc.wantState || got.revalidate != tc.wantRevalidate || got.staleAllowed != tc.wantStaleAllowed ||
				got.immutable != tc.wantImmutable || usable != tc.wantUsable || got.canServeStale() != tc.wantServeStale {
				t.Fatalf("state=%v revalidate=%v staleAllowed=%v immutable=%v usable=%v serveStale=%v, want %v/%v/%v/%v/%v/%v",
					got.state, got.revalidate, got.staleAllowed, got.immutable, usable, got.canServeStale(),
					tc.wantState, tc.wantRevalidate, tc.wantStaleAllowed, tc.wantImmutable, tc.wantUsable, tc.wantServeStale)
			}
		})
	}
}

func TestEvaluateFreshnessNonRelaxation(t *testing.T) {
	in := freshnessInput{RequestTime: freshT0, ResponseTime: freshT1, Now: freshT2}
	h := http.Header{"Date": {freshT1.Format(http.TimeFormat)}}
	response := freshResponse(h)

	bypass := responseDecision{admission: responseNotAdmissible, reason: responseReasonStatus}
	if got := evaluateFreshness(bypass, response, in, freshnessConfig{RuleTTL: freshDurationPtr(time.Hour)}); got.state != freshnessUndecidable || got.reason != freshnessReasonAdmissionNotCandidate {
		t.Fatalf("bypass admission: state=%v reason=%s", got.state, got.reason)
	}

	forged := freshnessDecision{state: freshnessFresh, reason: freshnessReasonFresh}
	if forged.usableWithoutValidation(bypass) {
		t.Fatal("forged fresh decision must not bypass a non-candidate admission")
	}
	if !forged.usableWithoutValidation(freshCandidate(t, "max-age=60")) {
		t.Fatal("fresh decision should be usable for a candidate admission without no-cache")
	}
	stale := freshnessDecision{state: freshnessStale, reason: freshnessReasonStale, staleAllowed: true}
	if stale.usableWithoutValidation(freshCandidate(t, "max-age=60")) {
		t.Fatal("stale decision must not be usable without validation")
	}

	undecidable := freshnessDecision{state: freshnessUndecidable, reason: freshnessReasonDateInvalid}
	if undecidable.usableWithoutValidation(freshCandidate(t, "max-age=60")) || undecidable.canServeStale() {
		t.Fatal("undecidable decision must not be usable")
	}
	var zero freshnessDecision
	if zero.state != freshnessUndecidable || zero.usableWithoutValidation(freshCandidate(t, "max-age=60")) || zero.canServeStale() {
		t.Fatal("zero-value freshness decision must fail closed")
	}
}

func TestEvaluateFreshnessInvalidInput(t *testing.T) {
	candidate := freshCandidate(t, "max-age=60")
	response := freshResponse(nil)
	valid := freshnessInput{RequestTime: freshT0, ResponseTime: freshT1, Now: freshT2}

	if got := evaluateFreshness(candidate, nil, valid, freshnessConfig{}); got.state != freshnessUndecidable || got.reason != freshnessReasonInvalidInput {
		t.Fatalf("nil response: state=%v reason=%s", got.state, got.reason)
	}
	zeroRequest := valid
	zeroRequest.RequestTime = time.Time{}
	if got := evaluateFreshness(candidate, response, zeroRequest, freshnessConfig{}); got.state != freshnessUndecidable || got.reason != freshnessReasonInvalidInput {
		t.Fatalf("zero request time: state=%v reason=%s", got.state, got.reason)
	}
	zeroResponse := valid
	zeroResponse.ResponseTime = time.Time{}
	if got := evaluateFreshness(candidate, response, zeroResponse, freshnessConfig{}); got.state != freshnessUndecidable || got.reason != freshnessReasonInvalidInput {
		t.Fatalf("zero response time: state=%v reason=%s", got.state, got.reason)
	}
	zeroNow := valid
	zeroNow.Now = time.Time{}
	if got := evaluateFreshness(candidate, response, zeroNow, freshnessConfig{}); got.state != freshnessUndecidable || got.reason != freshnessReasonInvalidInput {
		t.Fatalf("zero now: state=%v reason=%s", got.state, got.reason)
	}

	backwardsResponse := valid
	backwardsResponse.ResponseTime = freshT0.Add(-time.Second)
	if got := evaluateFreshness(candidate, response, backwardsResponse, freshnessConfig{}); got.state != freshnessUndecidable || got.reason != freshnessReasonTimeAnomaly {
		t.Fatalf("response before request: state=%v reason=%s", got.state, got.reason)
	}
	backwardsNow := valid
	backwardsNow.Now = freshT1.Add(-time.Second)
	if got := evaluateFreshness(candidate, response, backwardsNow, freshnessConfig{}); got.state != freshnessUndecidable || got.reason != freshnessReasonTimeAnomaly {
		t.Fatalf("now before response: state=%v reason=%s", got.state, got.reason)
	}
}

func TestEvaluateFreshnessDoesNotMutateOrConsume(t *testing.T) {
	body := &trackingBody{data: "payload"}
	adm := freshCandidate(t, "max-age=60")
	resp := &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Date": {freshT1.Format(http.TimeFormat)}, "Age": {"3"}},
		ContentLength: 7,
		ProtoMajor:    2,
		Body:          body,
	}
	beforeHeaders := resp.Header.Clone()
	beforeStatus := resp.StatusCode
	beforeBody := resp.Body
	beforeAdmission := adm

	got := evaluateFreshness(adm, resp, freshnessInput{RequestTime: freshT0, ResponseTime: freshT1, Now: freshT2}, freshnessConfig{})
	if got.state != freshnessFresh {
		t.Fatalf("state=%v reason=%s, want fresh", got.state, got.reason)
	}
	if !reflect.DeepEqual(resp.Header, beforeHeaders) || resp.StatusCode != beforeStatus || resp.Body != beforeBody {
		t.Fatal("freshness evaluation mutated the response")
	}
	if !reflect.DeepEqual(adm, beforeAdmission) {
		t.Fatal("freshness evaluation mutated the admission decision")
	}
	if body.reads != 0 || body.closes != 0 {
		t.Fatalf("freshness evaluation consumed the body: reads=%d closes=%d", body.reads, body.closes)
	}
}
