package cache

import (
	"net/http"
	"sync"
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

	storeMu     sync.RWMutex
	store       *store
	lifecycleMu sync.Mutex

	// flight coalesces concurrent MISSes for one object identity (D54).
	flight *flightGroup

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
		flight:   newFlightGroup(),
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
	decision := e.evaluateRequest(req)
	host := decision.target.host
	if host == "" {
		host = requestHostForLog(req)
	}
	keyHash := ""
	if decision.keyOK {
		keyHash = decision.key.logHash()
	}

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

	id, cacheable := e.lookupIdentity(req, decision)

	// T6 HIT fast path. serveHit never alters the origin response; a miss simply
	// falls through to the origin.
	if cacheable {
		if resp, ok := e.serveHit(req, decision, id); ok {
			e.logDecision(host, "hit", reasonHit, keyHash)
			return resp, nil
		}
	}

	if !cacheable || e.currentStore() == nil {
		if decision.eligible {
			e.logDecision(host, "miss", reasonMiss, keyHash)
		} else {
			e.logDecision(host, "bypass", decision.reason, keyHash)
		}
		return e.forwardMiss(req, origin, decision, variantReq, requestTime, nil)
	}

	return e.flightMiss(req, origin, decision, variantReq, requestTime, id, host, keyHash)
}

// flightMiss coalesces a cacheable MISS across concurrent requests for the same
// object identity. singleflight carries no response data (D54 boundary 3): a
// follower re-checks the store and, on a miss, fetches the origin itself.
func (e *Engine) flightMiss(req *http.Request, origin Origin, decision requestDecision, variantReq *http.Request, requestTime time.Time, id objectIdentity, host, keyHash string) (*http.Response, error) {
	kind, fl := e.flight.enter(id)
	switch kind {
	case flightBypass:
		e.logDecision(host, "miss", reasonMiss, keyHash)
		return e.forwardMiss(req, origin, decision, variantReq, requestTime, nil)
	case flightFollower:
		defer e.flight.waiterDone(id, fl)
		timer := time.NewTimer(flightWaitCap)
		defer timer.Stop()
		select {
		case <-fl.done:
		case <-req.Context().Done():
		case <-timer.C:
		}
		if resp, ok := e.serveHit(req, decision, id); ok {
			e.logDecision(host, "hit", reasonHit, keyHash)
			return resp, nil
		}
		e.logDecision(host, "miss", reasonMiss, keyHash)
		return e.forwardMiss(req, origin, decision, variantReq, requestTime, nil)
	default: // flightLeader
		// A previous flight may have committed between our lookup and enter, so
		// re-check before paying for an origin fetch.
		if resp, ok := e.serveHit(req, decision, id); ok {
			e.flight.leaderDone(id)
			e.logDecision(host, "hit", reasonHit, keyHash)
			return resp, nil
		}
		e.logDecision(host, "miss", reasonMiss, keyHash)
		return e.forwardMiss(req, origin, decision, variantReq, requestTime, func() { e.flight.leaderDone(id) })
	}
}

// forwardMiss runs the origin round-trip and T5 write path. onTeeDone, when
// non-nil, fires exactly once after any installed tee reaches a terminal state
// or immediately when no tee is installed (releasing the leader slot).
func (e *Engine) forwardMiss(req *http.Request, origin Origin, decision requestDecision, variantReq *http.Request, requestTime time.Time, onTeeDone func()) (*http.Response, error) {
	resp, err := origin.RoundTrip(req)
	if err != nil || resp == nil || variantReq == nil {
		if onTeeDone != nil {
			onTeeDone()
		}
		return resp, err
	}
	responseTime := e.nowTime()
	now := e.nowTime()
	in := freshnessInput{RequestTime: requestTime, ResponseTime: responseTime, Now: now}
	pipeline := safeResponsePipeline(func() responsePipeline {
		return e.evaluatePipeline(
			variantReq,
			decision,
			resp,
			in,
			responseAdmissionConfig{MaxObjectSize: e.cfg.MaxObjectSize},
			freshnessConfigFor(decision, e.cfg.Defaults),
		)
	})
	teeInstalled := e.maybeTee(req, decision, resp, pipeline, in, onTeeDone)
	if !teeInstalled && onTeeDone != nil {
		onTeeDone()
	}
	return resp, nil
}

// attachStore wires a recovered store into the write path. T5 does not create
// the store: process lifecycle (open/recover/shutdown) is a separate concern.
func (e *Engine) attachStore(s *store) {
	if e == nil {
		return
	}
	e.setStore(s)
}

// maybeTee wraps resp.Body with a tee and a stream writer when the response is
// storable. Every failure degrades to passthrough; it must not change the
// origin response. It reports whether a tee was installed so the leader slot is
// released by onDone exactly once.
func (e *Engine) maybeTee(req *http.Request, decision requestDecision, resp *http.Response, p responsePipeline, in freshnessInput, onDone func()) (installed bool) {
	if e == nil || req == nil || resp == nil || resp.Body == nil {
		return false
	}
	st := e.currentStore()
	if st == nil {
		return false
	}
	var sw *streamWriter
	defer func() {
		if r := recover(); r != nil && sw != nil {
			sw.abort()
		}
	}()
	if req.Method != http.MethodGet {
		return false
	}
	if p.internalError || !p.snapshot.ready() {
		return false
	}
	// D53: HEAD and 204 are never written.
	if p.snapshot.statusCode == http.StatusNoContent {
		return false
	}
	if !storageEligibilityFor(p.admission, p.freshness).Storable {
		return false
	}
	variant, ok := p.variant.usableKey()
	if !ok {
		return false
	}
	base, ok := decision.cacheKey()
	if !ok {
		return false
	}
	id := newObjectIdentity(base.hash, variant.hash)
	meta, err := metadataFromSnapshot(p.snapshot, id, 1, 1, zerosHash, e.nowTime())
	if err != nil {
		return false
	}
	applyAbsoluteFreshness(&meta, p.freshness, decision, e.cfg.Defaults, in)
	sw, err = st.beginStream(req.Context(), id, meta, e.cfg.MaxObjectSize, storeDurability(e.cfg.Durability))
	if err != nil {
		return false
	}
	resp.Body = &teeBody{
		origin:         resp.Body,
		stream:         sw,
		resp:           resp,
		expectedLength: p.snapshot.bodyLength,
		trailerPending: p.snapshot.trailerPending,
		onDone:         onDone,
	}
	return true
}

// zerosHash is a placeholder body hash for metadata construction; the stream
// replaces it with the real digest at EOF.
const zerosHash = "0000000000000000000000000000000000000000000000000000000000000000"

// storeDurability applies D53: none stays none; meta and full both use sync.
func storeDurability(d Durability) durabilityMode {
	if d == DurabilityNone {
		return durabilityNone
	}
	return durabilitySync
}

// applyAbsoluteFreshness fills the absolute times T4 recovery needs. It never
// widens freshness: a stale decision keeps a past FreshUntil.
func applyAbsoluteFreshness(meta *storedMetadata, f freshnessDecision, decision requestDecision, defaults Freshness, in freshnessInput) {
	meta.Freshness.RequestTime = in.RequestTime
	meta.Freshness.ResponseTime = in.ResponseTime
	meta.Freshness.OriginAge = f.ageSeconds
	meta.Freshness.Revalidate = f.revalidate
	meta.Freshness.StaleAllowed = f.staleAllowed
	meta.Freshness.Immutable = f.immutable
	if f.state != freshnessFresh && f.state != freshnessStale {
		return
	}
	freshUntil := in.Now.Add(f.lifetime - f.currentAge)
	meta.Freshness.FreshUntil = freshUntil
	grace, keep := freshnessWindowFor(decision, defaults)
	meta.Freshness.GraceUntil = freshUntil.Add(grace)
	meta.Freshness.KeepUntil = freshUntil.Add(keep)
}

func freshnessWindowFor(decision requestDecision, defaults Freshness) (grace, keep time.Duration) {
	grace = defaults.Grace
	keep = defaults.Keep
	if decision.rule != nil {
		if decision.rule.Grace != nil {
			grace = *decision.rule.Grace
		}
		if decision.rule.Keep != nil {
			keep = *decision.rule.Keep
		}
	}
	if grace < 0 {
		grace = 0
	}
	if keep < 0 {
		keep = 0
	}
	return grace, keep
}
