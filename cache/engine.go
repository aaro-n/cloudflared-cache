package cache

import (
	"io"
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
	cfg Config
	log zerolog.Logger
	// logCloser closes an independent log file (CFG-010); nil when the engine
	// logs through the injected cloudflared logger.
	logCloser io.Closer
	sampler   *sampler
	matcher   *compiledMatcher

	storeMu       sync.RWMutex
	store         *store
	lifecycleGate chan struct{}
	lifecycleOnce sync.Once

	// flight coalesces concurrent MISSes for one object identity (D54).
	flight *flightGroup

	// Internal seams; not public configuration. Tests may replace them.
	now         clockFunc
	pipeline    pipelineFunc
	hitPeekHook func(objectIdentity)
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
		matcher:  matcher,
		now:      time.Now,
		pipeline: evaluateResponsePipeline,
		flight:   newFlightGroup(),
	}
	// CFG-010: derive the engine logger (level/output/format) from the
	// resolved logging config. resolveEngineLogger never fails; a broken file
	// output falls back to the injected logger with one static WARN.
	engineLog, closer := resolveEngineLogger(cfg, log)
	e.log = engineLog
	e.logCloser = closer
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
	clientConditional := hasClientConditional(req.Header)
	var variantReq *http.Request
	if decision.eligible && !clientConditional {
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
	// falls through to the origin. A request-side no-cache (F-022) skips the
	// fresh HIT path entirely: RFC 9111 5.2.1.4 forbids reuse without
	// successful revalidation.
	if cacheable {
		if !decision.forceRevalidate {
			if resp, ok := e.serveHit(req, decision, id); ok {
				e.logDecision(host, "hit", reasonHit, keyHash)
				return resp, nil
			}
		}
		if resp, handled, err := e.revalidateObject(req, origin, decision, id, host, keyHash); handled {
			return resp, err
		}
	}

	if !cacheable {
		e.logDecision(host, "bypass", lookupBypassReason(req, decision), keyHash)
		return e.forwardMiss(req, origin, decision, variantReq, requestTime, host, keyHash, cacheStatusBypass, nil)
	}
	if e.currentStore() == nil {
		e.logDecision(host, "miss", reasonMiss, keyHash)
		return e.forwardMiss(req, origin, decision, variantReq, requestTime, host, keyHash, cacheStatusMiss, nil)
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
		return e.forwardMiss(req, origin, decision, variantReq, requestTime, host, keyHash, cacheStatusMiss, nil)
	case flightFollower:
		defer e.flight.waiterDone(id, fl)
		timer := time.NewTimer(flightWaitTimeout)
		defer timer.Stop()
		select {
		case <-fl.done:
		case <-req.Context().Done():
		case <-timer.C:
		}
		// A flight waiter with a request-side no-cache must not reuse the
		// leader's stored result without validation either.
		if !decision.forceRevalidate {
			if resp, ok := e.serveHit(req, decision, id); ok {
				e.logDecision(host, "hit", reasonHit, keyHash)
				return resp, nil
			}
		}
		e.logDecision(host, "miss", reasonMiss, keyHash)
		return e.forwardMiss(req, origin, decision, variantReq, requestTime, host, keyHash, cacheStatusMiss, nil)
	default: // flightLeader
		var leaderOnce sync.Once
		leaderDone := func() { leaderOnce.Do(func() { e.flight.leaderDone(id) }) }
		defer func() {
			if r := recover(); r != nil {
				leaderDone()
				panic(r)
			}
		}()
		// A previous flight may have committed between our lookup and enter, so
		// re-check before paying for an origin fetch. A request-side no-cache
		// leader skips the check: it must validate instead of reusing.
		if !decision.forceRevalidate {
			if resp, ok := e.serveHit(req, decision, id); ok {
				leaderDone()
				e.logDecision(host, "hit", reasonHit, keyHash)
				return resp, nil
			}
		}
		e.logDecision(host, "miss", reasonMiss, keyHash)
		return e.forwardMiss(req, origin, decision, variantReq, requestTime, host, keyHash, cacheStatusMiss, leaderDone)
	}
}

// forwardMiss runs the origin round-trip and T5 write path. onTeeDone, when
// non-nil, fires exactly once after any installed tee reaches a terminal state
// or immediately when no tee is installed (releasing the leader slot).
func (e *Engine) forwardMiss(req *http.Request, origin Origin, decision requestDecision, variantReq *http.Request, requestTime time.Time, host, keyHash, status string, onTeeDone func()) (resp *http.Response, err error) {
	defer func() {
		e.setCacheStatusHeader(resp, status)
	}()
	var doneOnce sync.Once
	fireDone := func() {
		if onTeeDone != nil {
			doneOnce.Do(onTeeDone)
		}
	}
	handedOff := false
	// Capture the ingress method and PD-06A invalidation sequence before the
	// origin can mutate the request or return. The sequence closes the window
	// between the origin response and write-lease acquisition below.
	unsafeRequest := req != nil && !isSafeRequestMethod(req.Method)
	var startInvalidation invalidationSnapshot
	if req != nil && !unsafeRequest && variantReq != nil {
		if st := e.currentStore(); st != nil {
			startInvalidation = st.invalidationSnapshotFor(decision.key.hex())
		}
	}
	// A panic anywhere before a tee takes ownership must still release the
	// leader slot, otherwise followers wait until flightWaitCap.
	defer func() {
		if !handedOff {
			fireDone()
		}
	}()
	resp, err = origin.RoundTrip(req)
	if err != nil || resp == nil {
		e.logDebugEvent("cache_origin_error", "origin_error", "origin_error", host, keyHash, "origin request failed")
		return resp, err
	}
	// RFC 9111 section 4.4 (PD-06A): a non-error response to an unsafe request
	// method invalidates every cached variant of the target URI.
	e.invalidateAfterUnsafeRequest(decision, resp, unsafeRequest, host, keyHash)
	if variantReq == nil {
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
	teeInstalled := e.maybeTee(req, decision, resp, pipeline, in, host, keyHash, fireDone, startInvalidation)
	if teeInstalled {
		handedOff = true
	}
	return resp, nil
}

// attachStore wires a recovered store into the write path. T5 does not create
// the store: process lifecycle (open/recover/shutdown) is a separate concern.
func (e *Engine) attachStore(s *store) {
	if e == nil {
		return
	}
	if s != nil {
		s.setStateLog(e.logStorageState)
	}
	e.setStore(s)
}

// maybeTee wraps resp.Body with a tee and a stream writer when the response is
// storable. Every failure degrades to passthrough; it must not change the
// origin response. It reports whether a tee was installed so the leader slot is
// released by onDone exactly once.
func (e *Engine) maybeTee(req *http.Request, decision requestDecision, resp *http.Response, p responsePipeline, in freshnessInput, host, keyHash string, onDone func(), startInvalidation invalidationSnapshot) (installed bool) {
	if e == nil || req == nil || resp == nil || resp.Body == nil {
		return false
	}
	st := e.currentStore()
	if st == nil {
		return false
	}
	logNotStored := func(reason string) {
		e.logDebugEvent("cache_response_not_stored", "not_stored", reason, host, keyHash, "origin response not stored")
	}
	var sw *streamWriter
	defer func() {
		if r := recover(); r != nil {
			if sw != nil {
				sw.abort()
			}
			// onDone is fired by forwardMiss when installed is false; recovering
			// here makes the panic path return installed=false explicitly.
			installed = false
		}
	}()
	if req.Method != http.MethodGet {
		logNotStored("method_not_get")
		return false
	}
	if p.internalError || !p.snapshot.ready() {
		reason := notStoredPipelineReason(p)
		if reason == "" {
			reason = "snapshot_not_ready"
		}
		logNotStored(reason)
		return false
	}
	// D53: HEAD and 204 are never written.
	if p.snapshot.statusCode == http.StatusNoContent {
		logNotStored("status_no_content")
		return false
	}
	elig := storageEligibilityFor(p.admission, p.freshness)
	if !elig.Storable {
		reason := notStoredPipelineReason(p)
		if reason == "" {
			reason = string(elig.Reason)
		}
		logNotStored(reason)
		return false
	}
	variant, ok := p.variant.usableKey()
	if !ok {
		logNotStored("variant_unusable")
		return false
	}
	base, ok := decision.cacheKey()
	if !ok {
		logNotStored("cache_key_unavailable")
		return false
	}
	id := newObjectIdentity(base.hash, variant.hash)
	meta, err := metadataFromSnapshot(p.snapshot, id, 1, 1, zerosHash, e.nowTime())
	if err != nil {
		logNotStored("metadata_invalid")
		return false
	}
	applyAbsoluteFreshness(&meta, p.freshness, decision, e.cfg.Defaults, in)
	sw, err = st.beginStreamWithInvalidation(req.Context(), id, meta, e.cfg.MaxObjectSize, storeDurability(e.cfg.Durability), startInvalidation)
	if err != nil {
		result, reason := classifyWriteError(err)
		e.logDebugEvent("cache_write", result, reason, host, keyHash, "cache write rejected")
		return false
	}
	sw.setObserver(e.writeObserver(host, keyHash))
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
