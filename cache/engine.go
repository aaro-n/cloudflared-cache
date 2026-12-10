package cache

import (
	"net/http"
	"time"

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

	// Internal seams; not public configuration. Tests may replace them.
	now      clockFunc
	pipeline pipelineFunc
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
		cfg:      cfg,
		log:      log.With().Str("component", "cache").Logger(),
		matcher:  matcher,
		now:      time.Now,
		pipeline: evaluateResponsePipeline,
	}
	e.attachSampler(newSamplerFromEnv(e.log))
	return e, nil
}

func (e *Engine) nowTime() time.Time {
	if e.now != nil {
		return e.now()
	}
	return time.Now()
}

func (e *Engine) evaluatePipeline(
	req *http.Request,
	decision requestDecision,
	resp *http.Response,
	in freshnessInput,
	admissionCfg responseAdmissionConfig,
	freshnessCfg freshnessConfig,
) responsePipeline {
	if e.pipeline != nil {
		return e.pipeline(req, decision, resp, in, admissionCfg, freshnessCfg)
	}
	return evaluateResponsePipeline(req, decision, resp, in, admissionCfg, freshnessCfg)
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

	var requestTime time.Time
	if variantReq != nil {
		requestTime = e.nowTime()
	}
	resp, err := origin.RoundTrip(req)
	if err == nil && resp != nil && variantReq != nil {
		// T3d computes the full candidate pipeline for eligible requests. The
		// result is intentionally discarded: there is still no store or HIT.
		// The pipeline only reads headers/framing metadata and must never alter
		// the response or consume its Body.
		responseTime := e.nowTime()
		now := e.nowTime()
		_ = safeResponsePipeline(func() responsePipeline {
			return e.evaluatePipeline(
				variantReq,
				decision,
				resp,
				freshnessInput{RequestTime: requestTime, ResponseTime: responseTime, Now: now},
				responseAdmissionConfig{MaxObjectSize: e.cfg.MaxObjectSize},
				freshnessConfigFor(decision, e.cfg.Defaults),
			)
		})
	}
	return resp, err
}
