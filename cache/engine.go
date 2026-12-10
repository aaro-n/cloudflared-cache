package cache

import (
	"net/http"

	"github.com/rs/zerolog"
)

// Origin is the upstream HTTP origin (cloudflared's httpService).
type Origin interface {
	RoundTrip(*http.Request) (*http.Response, error)
}

// Engine is the cache entry point. It is process-scoped and survives ingress
// reloads. When disabled it is a strict passthrough.
type Engine struct {
	cfg     Config
	log     zerolog.Logger
	sampler *sampler
	matcher *compiledMatcher
}

// New validates the config and creates an engine. Callers should treat an
// error as "disable cache and keep the tunnel running" (LIFE-002).
func New(cfg Config, log zerolog.Logger) (*Engine, error) {
	if err := cfg.Validate(); err != nil {
		return nil, &ConfigError{Err: err}
	}
	matcher, err := compileMatcher(cfg.Rules)
	if err != nil {
		return nil, &ConfigError{Err: err}
	}
	e := &Engine{
		cfg:     cfg,
		log:     log.With().Str("component", "cache").Logger(),
		matcher: matcher,
	}
	e.attachSampler(newSamplerFromEnv(e.log))
	return e, nil
}

// attachSampler starts temporary sampling only while caching is disabled.
func (e *Engine) attachSampler(s *sampler) {
	if s == nil {
		return
	}
	if e.cfg.Enabled {
		e.log.Warn().Msg("cache sample: disabled because cache is enabled")
		return
	}
	s.engineEnabled = false
	s.maxObjectSize = e.cfg.MaxObjectSize
	e.sampler = s
	s.start()
}

// Enabled reports whether caching is on.
func (e *Engine) Enabled() bool { return e.cfg.Enabled }

// Config returns the resolved configuration.
func (e *Engine) Config() Config { return e.cfg }

// RoundTrip is the single integration point (docs/architecture.md section 3).
// T1 implements the total switch and passthrough; policy/store land in T2+.
func (e *Engine) RoundTrip(req *http.Request, origin Origin) (*http.Response, error) {
	var view *requestView
	if e.sampler != nil {
		view = e.sampler.safeObserveRequest(req)
	}
	resp, err := e.roundTrip(req, origin)
	if e.sampler != nil {
		e.sampler.safeObserveResponse(view, resp, err)
	}
	return resp, err
}

func (e *Engine) roundTrip(req *http.Request, origin Origin) (*http.Response, error) {
	if !e.cfg.Enabled {
		return origin.RoundTrip(req)
	}
	// T2 evaluates request eligibility but still has no store or hit path. Keep
	// the decision visible so an enabled-but-no-op cache is not mistaken for a
	// working one.
	decision := e.evaluateRequest(req)
	result, reason := "bypass", decision.reason
	if decision.eligible {
		reason = reasonNotImplemented
	}
	host := decision.target.host
	if host == "" {
		host = requestHostForLog(req)
	}
	keyHash := ""
	if decision.keyOK {
		keyHash = decision.key.logHash()
	}
	e.logDecision(host, result, reason, keyHash)

	// Snapshot the ingress headers before origin.RoundTrip: cloudflared's origin
	// rewrites URL/Host in place, and variant dimensions must come from the
	// request as received, not from the rewritten origin request.
	var variantReq *http.Request
	if decision.eligible {
		variantReq = new(http.Request)
		*variantReq = *req
		variantReq.Header = req.Header.Clone()
	}

	resp, err := origin.RoundTrip(req)
	if err == nil && resp != nil && variantReq != nil {
		// T2b computes the response-variant identity for eligible requests.
		// The result is intentionally not consumed or logged yet: T3b/T4 will
		// connect it to storage/lookup. This call must never alter the response
		// or consume its Body.
		_ = safeEvaluateResponseVariant(variantReq, decision, resp)
	}
	return resp, err
}
