package cache

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// maxDeltaSeconds is the RFC 9111 §1.2.2 saturation point for delta-seconds.
// It is not a resource budget: it only prevents integer wrap-around.
const maxDeltaSeconds int64 = 1 << 31

// freshnessInput carries the timestamps captured by the caller. T3b never reads
// the wall clock; all three values must come from the same clock source.
type freshnessInput struct {
	RequestTime  time.Time // before sending the origin request
	ResponseTime time.Time // when the response headers were received
	Now          time.Time // decision time
}

type freshnessConfig struct {
	// RuleTTL is the D11 fallback (rule ttl or defaults.ttl). Nil means no
	// fallback; zero is a valid immediate expiry.
	RuleTTL *time.Duration

	// IgnoreOriginNoCache is D24's explicit override. It only suppresses the
	// per-use validation requirement of no-cache; it never permits stale reuse
	// and never overrides private/no-store/must-revalidate.
	IgnoreOriginNoCache bool
}

// freshnessState is T3b's three-way classification. The zero value is
// freshnessUndecidable so unset decisions fail closed.
type freshnessState uint8

const (
	freshnessUndecidable freshnessState = iota
	freshnessStale
	freshnessFresh
)

type freshnessSource uint8

const (
	freshnessSourceNone freshnessSource = iota
	freshnessSourceSMaxAge
	freshnessSourceMaxAge
	freshnessSourceExpires
	freshnessSourceRuleTTL
)

type freshnessReason string

const (
	freshnessReasonFresh                 freshnessReason = "fresh"
	freshnessReasonStale                 freshnessReason = "stale"
	freshnessReasonInvalidInput          freshnessReason = "invalid_input"
	freshnessReasonAdmissionNotCandidate freshnessReason = "admission_not_candidate"
	freshnessReasonDateInvalid           freshnessReason = "date_invalid"
	freshnessReasonDateMultiple          freshnessReason = "date_multiple"
	freshnessReasonTimeAnomaly           freshnessReason = "time_anomaly"
	freshnessReasonNoExplicitFreshness   freshnessReason = "no_explicit_freshness"
	freshnessReasonRuleTTLInvalid        freshnessReason = "rule_ttl_invalid"
)

// freshnessDecision is T3b's output. It never widens T3a: a usable decision
// requires both a candidate admission and a fresh, non-no-cache state.
type freshnessDecision struct {
	state  freshnessState
	reason freshnessReason

	lifetime    time.Duration
	currentAge  time.Duration
	ageSeconds  int64
	source      freshnessSource
	dateMissing bool

	revalidate   bool
	staleAllowed bool
	immutable    bool
}

// usableWithoutValidation is the hard non-relaxation contract. It re-checks the
// admission so a forged fresh decision cannot bypass T3a.
func (d freshnessDecision) usableWithoutValidation(admission responseDecision) bool {
	return admission.candidate() && d.state == freshnessFresh && !d.revalidate
}

// canServeStale reports whether stale reuse is not prohibited by an in-protocol
// directive. Grace/STALE policy is a later stage and may still reject it.
func (d freshnessDecision) canServeStale() bool {
	return d.state == freshnessStale && d.staleAllowed
}

// evaluateFreshness computes freshness lifetime and current age for an origin
// response that already passed T3a. It only reads resp.Header and never touches
// the Body, status, request or headers.
func evaluateFreshness(
	admission responseDecision,
	resp *http.Response,
	in freshnessInput,
	cfg freshnessConfig,
) freshnessDecision {
	if resp == nil || in.RequestTime.IsZero() || in.ResponseTime.IsZero() || in.Now.IsZero() {
		return freshnessDecision{state: freshnessUndecidable, reason: freshnessReasonInvalidInput}
	}
	if !admission.candidate() {
		return freshnessDecision{state: freshnessUndecidable, reason: freshnessReasonAdmissionNotCandidate}
	}
	// A backwards clock would make an old object look younger. Reject it
	// instead of clamping; callers should use time.Now(), which carries a
	// monotonic reading.
	if in.ResponseTime.Before(in.RequestTime) || in.Now.Before(in.ResponseTime) {
		return freshnessDecision{state: freshnessUndecidable, reason: freshnessReasonTimeAnomaly}
	}

	cc := admission.cacheControl

	date, dateMissing, ok, reason := parseResponseDate(resp.Header, in.ResponseTime)
	if !ok {
		return freshnessDecision{state: freshnessUndecidable, reason: reason}
	}

	lifetime, source, ok, reason := freshnessLifetime(resp.Header, cc, date, cfg.RuleTTL)
	if !ok {
		return freshnessDecision{state: freshnessUndecidable, reason: reason}
	}

	age, ageSeconds := currentAge(resp.Header, in, date, dateMissing)

	needsValidation := admission.revalidate || cc.NoCache
	revalidate := needsValidation && !cfg.IgnoreOriginNoCache
	staleAllowed := !(needsValidation || cc.MustRevalidate || cc.ProxyRevalidate || cc.SMaxAge != nil)

	state := freshnessStale
	stateReason := freshnessReasonStale
	if lifetime > age {
		state = freshnessFresh
		stateReason = freshnessReasonFresh
	}

	return freshnessDecision{
		state:        state,
		reason:       stateReason,
		lifetime:     lifetime,
		currentAge:   age,
		ageSeconds:   ageSeconds,
		source:       source,
		dateMissing:  dateMissing,
		revalidate:   revalidate,
		staleAllowed: staleAllowed,
		immutable:    cc.Immutable,
	}
}

// parseResponseDate returns the Date value, or the receipt time when Date is
// absent. Invalid, empty or multiple Date values are undecidable while PD-17 is
// still proposed.
func parseResponseDate(h http.Header, responseTime time.Time) (time.Time, bool, bool, freshnessReason) {
	values := h.Values("Date")
	if len(values) == 0 {
		return responseTime, true, true, ""
	}
	if len(values) > 1 {
		return time.Time{}, false, false, freshnessReasonDateMultiple
	}
	raw := trimOWS(values[0])
	if raw == "" {
		return time.Time{}, false, false, freshnessReasonDateInvalid
	}
	date, err := http.ParseTime(raw)
	if err != nil {
		return time.Time{}, false, false, freshnessReasonDateInvalid
	}
	return date, false, true, ""
}

// freshnessLifetime implements RFC 9111 §4.2.1 first-match order. Heuristic
// freshness is intentionally not implemented.
func freshnessLifetime(h http.Header, cc cacheControlPolicy, date time.Time, ruleTTL *time.Duration) (time.Duration, freshnessSource, bool, freshnessReason) {
	if cc.SMaxAge != nil {
		return secondsToDuration(*cc.SMaxAge), freshnessSourceSMaxAge, true, ""
	}
	if cc.MaxAge != nil {
		return secondsToDuration(*cc.MaxAge), freshnessSourceMaxAge, true, ""
	}
	if values := h.Values("Expires"); len(values) > 0 {
		return expiresLifetime(values, date), freshnessSourceExpires, true, ""
	}
	if ruleTTL != nil {
		if *ruleTTL < 0 {
			return 0, freshnessSourceNone, false, freshnessReasonRuleTTLInvalid
		}
		// Rule TTL is a project extension; floor it to whole seconds so it uses
		// the same precision as HTTP-dated freshness sources.
		return secondsToDuration(durationToSeconds(*ruleTTL)), freshnessSourceRuleTTL, true, ""
	}
	return 0, freshnessSourceNone, false, freshnessReasonNoExplicitFreshness
}

// expiresLifetime applies RFC 9111 §5.3: invalid Expires values mean "already
// expired"; multiple identical values are used, conflicting values are stale.
func expiresLifetime(values []string, date time.Time) time.Duration {
	var first time.Time
	for i, raw := range values {
		expires, err := http.ParseTime(raw)
		if err != nil {
			return 0
		}
		if i == 0 {
			first = expires
			continue
		}
		if !expires.Equal(first) {
			return 0
		}
	}
	lifetime := first.Sub(date)
	if lifetime < 0 {
		return 0
	}
	return clampDurationToMax(lifetime)
}

// parseAgeSeconds implements RFC 9111 §5.1. Missing Age is zero; a list-based
// value uses its first member; an invalid or negative first member causes the
// whole field to be ignored (zero); overflow saturates at 2^31.
func parseAgeSeconds(h http.Header) int64 {
	values := h.Values("Age")
	if len(values) == 0 {
		return 0
	}
	member := values[0]
	if i := strings.IndexByte(member, ','); i >= 0 {
		member = member[:i]
	}
	member = trimOWS(member)
	if member == "" {
		return 0
	}
	for i := 0; i < len(member); i++ {
		if member[i] < '0' || member[i] > '9' {
			return 0
		}
	}
	n, err := strconv.ParseInt(member, 10, 64)
	if err != nil {
		return maxDeltaSeconds
	}
	return clampDeltaSeconds(n)
}

// currentAge implements RFC 9111 §4.2.3 in whole seconds, saturated at 2^31.
func currentAge(h http.Header, in freshnessInput, date time.Time, dateMissing bool) (time.Duration, int64) {
	var apparent int64
	if !dateMissing {
		apparent = durationToSeconds(in.ResponseTime.Sub(date))
	}
	delay := durationToSeconds(in.ResponseTime.Sub(in.RequestTime))
	ageValue := parseAgeSeconds(h)

	corrected := saturatingAddSeconds(ageValue, delay)
	initial := apparent
	if corrected > initial {
		initial = corrected
	}

	resident := durationToSeconds(in.Now.Sub(in.ResponseTime))
	total := saturatingAddSeconds(initial, resident)
	return secondsToDuration(total), total
}

func clampDeltaSeconds(n int64) int64 {
	if n < 0 {
		return 0
	}
	if n > maxDeltaSeconds {
		return maxDeltaSeconds
	}
	return n
}

func secondsToDuration(n int64) time.Duration {
	return time.Duration(clampDeltaSeconds(n)) * time.Second
}

func clampDurationToMax(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	max := time.Duration(maxDeltaSeconds) * time.Second
	if d > max {
		return max
	}
	return d
}

func durationToSeconds(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	seconds := int64(d / time.Second)
	if seconds > maxDeltaSeconds {
		return maxDeltaSeconds
	}
	return seconds
}

func saturatingAddSeconds(a, b int64) int64 {
	if a < 0 {
		a = 0
	}
	if b < 0 {
		b = 0
	}
	if a > maxDeltaSeconds {
		a = maxDeltaSeconds
	}
	if b > maxDeltaSeconds {
		b = maxDeltaSeconds
	}
	if a > maxDeltaSeconds-b {
		return maxDeltaSeconds
	}
	return a + b
}
