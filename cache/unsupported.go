package cache

// D55 / PD-07: an explicit request for a cache feature that is parsed but not
// yet wired to runtime behavior must disable the whole cache as
// config_unsupported. Defaults never trigger this: only explicit user settings
// do. The names below are static enums; they never carry config values, paths,
// tokens, or header contents.

// UnsupportedFeature names an explicitly requested but unimplemented feature.
type UnsupportedFeature string

const (
	FeatureProbe                 UnsupportedFeature = "probe"
	FeatureAdmin                 UnsupportedFeature = "admin"
	FeatureMetrics               UnsupportedFeature = "metrics"
	FeatureXCacheHeader          UnsupportedFeature = "x_cache_header"
	FeatureStaleServeOnOriginErr UnsupportedFeature = "stale_serve_on_origin_error"
	FeatureStaleMaxStale         UnsupportedFeature = "stale_max_stale"
	FeatureStaleAllow500         UnsupportedFeature = "stale_allow_500"
	FeatureMemoryIndexBudget     UnsupportedFeature = "memory_index_budget"
	FeatureAllowCookiePublic     UnsupportedFeature = "allow_cookie_public"
	FeatureAssumePublicMedia     UnsupportedFeature = "assume_public_media"
	FeatureCloudflareTTL         UnsupportedFeature = "cloudflare_ttl"
	FeatureAnonymousOnlyDisabled UnsupportedFeature = "anonymous_only_false"
	FeaturePlatformUnsupported   UnsupportedFeature = "platform_unsupported"
)

// ExplicitUnsupported returns the first explicitly requested unimplemented
// feature in a fixed order, so the same config always yields the same reason.
//
// Order: config-level fields first (probe, admin, metrics, x_cache_header,
// stale.*, memory_index_budget), then rules in slice order, checking each
// rule's features in a fixed order (probe, allow_cookie_public,
// assume_public_media, cloudflare_ttl, anonymous_only=false).
func ExplicitUnsupported(cfg Config) (UnsupportedFeature, bool) {
	// Config-level features.
	if cfg.Probe.EnabledSet && cfg.Probe.Enabled {
		return FeatureProbe, true
	}
	if cfg.Admin.EnabledSet && cfg.Admin.Enabled {
		return FeatureAdmin, true
	}
	if cfg.MetricsSet && cfg.Metrics {
		return FeatureMetrics, true
	}
	if cfg.XCacheHeaderSet && cfg.XCacheHeader {
		return FeatureXCacheHeader, true
	}
	if cfg.Stale.ServeOnOriginErrorSet && cfg.Stale.ServeOnOriginError {
		return FeatureStaleServeOnOriginErr, true
	}
	if cfg.Stale.MaxStaleSet {
		return FeatureStaleMaxStale, true
	}
	if cfg.Stale.Allow500Set && cfg.Stale.Allow500 {
		return FeatureStaleAllow500, true
	}
	if cfg.MemoryIndexBudgetSet {
		return FeatureMemoryIndexBudget, true
	}

	// Rule-level features, in rule order.
	for i := range cfg.Rules {
		r := &cfg.Rules[i]
		if r.Probe != nil && r.Probe.EnabledSet && r.Probe.Enabled {
			return FeatureProbe, true
		}
		if r.AllowCookiePublicSet && r.AllowCookiePublic {
			return FeatureAllowCookiePublic, true
		}
		if r.AssumePublicMediaSet && r.AssumePublicMedia {
			return FeatureAssumePublicMedia, true
		}
		if r.CloudflareTTL != "" {
			return FeatureCloudflareTTL, true
		}
		if r.AnonymousOnlySet && !r.AnonymousOnly {
			return FeatureAnonymousOnlyDisabled, true
		}
	}
	return "", false
}
