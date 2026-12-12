package cache

import (
	"net/http"
	"testing"
	"time"
)

// TestD24NoCacheRuleTTLIgnoreIsStorableAndServiceable proves the exact GTS
// /assets scenario used by the T6 tunnel verification: the response carries
// only `Cache-Control: no-cache` (no max-age/Expires), the rule supplies a
// short TTL and enables the D24 override. The object must be storable AND
// serviceable as fresh, and it must expire at the rule TTL.
func TestD24NoCacheRuleTTLIgnoreIsStorableAndServiceable(t *testing.T) {
	h := http.Header{
		"Date":          {freshT1.Format(http.TimeFormat)},
		"Cache-Control": {"no-cache"},
	}
	resp := freshResponse(h)
	in := freshnessInput{RequestTime: freshT0, ResponseTime: freshT1, Now: freshT2}
	adm := freshCandidate(t, "no-cache")

	ttl := 5 * time.Minute
	f := evaluateFreshness(adm, resp, in, freshnessConfig{RuleTTL: &ttl, IgnoreOriginNoCache: true})
	if f.state != freshnessFresh {
		t.Fatalf("state=%v reason=%s, want fresh", f.state, f.reason)
	}
	if f.source != freshnessSourceRuleTTL {
		t.Fatalf("source=%v, want rule TTL", f.source)
	}
	if f.revalidate {
		t.Fatal("ignore_origin_no_cache must clear the no-cache revalidation requirement")
	}

	elig := storageEligibilityFor(adm, f)
	if !elig.Storable || !elig.Serviceable {
		t.Fatalf("eligibility=%+v, want storable+serviceable", elig)
	}

	var meta storedMetadata
	applyAbsoluteFreshness(&meta, f, requestDecision{}, DefaultConfig().Defaults, in)
	if meta.Freshness.Revalidate {
		t.Fatal("metadata must not be marked revalidate with the ignore override")
	}
	if meta.Freshness.FreshUntil.IsZero() || !meta.Freshness.FreshUntil.After(in.Now) {
		t.Fatalf("FreshUntil=%v, want after now %v", meta.Freshness.FreshUntil, in.Now)
	}
	if !meta.serviceable(in.Now) {
		t.Fatal("stored metadata must be serviceable at now")
	}
	if !meta.serviceable(in.Now.Add(4 * time.Minute)) {
		t.Fatal("must stay serviceable within the rule TTL")
	}
	if meta.serviceable(in.Now.Add(6 * time.Minute)) {
		t.Fatal("must not be serviceable after the rule TTL")
	}
}
