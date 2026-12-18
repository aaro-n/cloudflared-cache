package cache

import (
	"context"
	"errors"
	"io"
	"io/fs"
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
	// falls through to the origin.
	if cacheable {
		if resp, ok := e.serveHit(req, decision, id); ok {
			e.logDecision(host, "hit", reasonHit, keyHash)
			return resp, nil
		}
		if resp, handled, err := e.revalidateObject(req, origin, decision, id, host, keyHash); handled {
			return resp, err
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
		var leaderOnce sync.Once
		leaderDone := func() { leaderOnce.Do(func() { e.flight.leaderDone(id) }) }
		defer func() {
			if r := recover(); r != nil {
				leaderDone()
				panic(r)
			}
		}()
		// A previous flight may have committed between our lookup and enter, so
		// re-check before paying for an origin fetch.
		if resp, ok := e.serveHit(req, decision, id); ok {
			leaderDone()
			e.logDecision(host, "hit", reasonHit, keyHash)
			return resp, nil
		}
		e.logDecision(host, "miss", reasonMiss, keyHash)
		return e.forwardMiss(req, origin, decision, variantReq, requestTime, leaderDone)
	}
}

// forwardMiss runs the origin round-trip and T5 write path. onTeeDone, when
// non-nil, fires exactly once after any installed tee reaches a terminal state
// or immediately when no tee is installed (releasing the leader slot).
func (e *Engine) forwardMiss(req *http.Request, origin Origin, decision requestDecision, variantReq *http.Request, requestTime time.Time, onTeeDone func()) (resp *http.Response, err error) {
	var doneOnce sync.Once
	fireDone := func() {
		if onTeeDone != nil {
			doneOnce.Do(onTeeDone)
		}
	}
	handedOff := false
	// A panic anywhere before a tee takes ownership must still release the
	// leader slot, otherwise followers wait until flightWaitCap.
	defer func() {
		if !handedOff {
			fireDone()
		}
	}()
	resp, err = origin.RoundTrip(req)
	if err != nil || resp == nil || variantReq == nil {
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
	teeInstalled := e.maybeTee(req, decision, resp, pipeline, in, fireDone)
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

// revalidateObject performs one synchronous conditional origin request for an
// expired or revalidation-required stored object. handled=false means the
// normal T6 MISS path should proceed.
func (e *Engine) revalidateObject(req *http.Request, origin Origin, decision requestDecision, id objectIdentity, host, keyHash string) (*http.Response, bool, error) {
	st := e.currentStore()
	if st == nil || req == nil || req.Method != http.MethodGet {
		return nil, false, nil
	}
	entry, ok := st.peekEntry(id)
	if !ok {
		return nil, false, nil
	}
	now := e.nowTime()
	if entry.serviceable(now) {
		return nil, false, nil
	}
	if entry.Status != http.StatusOK && entry.Status != http.StatusNonAuthoritativeInfo {
		return nil, false, nil
	}
	oldMeta, err := st.readMetadata(id)
	if err != nil {
		return nil, false, nil
	}
	if oldMeta.Identity != id || oldMeta.Generation != entry.Generation || oldMeta.BodyLength != entry.BodyLength {
		return nil, false, nil
	}
	useETag, validator := selectRevalidateValidator(oldMeta)
	if validator == "" {
		return nil, false, nil
	}
	snap := snapshotIngressRequest(req)
	if snap == nil {
		return nil, false, nil
	}
	ctx := req.Context()
	revalReq := snap.conditionalRequest(ctx, useETag, validator)
	if revalReq == nil {
		return nil, false, nil
	}
	requestTime := e.nowTime()
	resp, err := origin.RoundTrip(revalReq)
	if err != nil || resp == nil {
		return resp, true, err
	}
	responseTime := e.nowTime()
	now = e.nowTime()
	in := freshnessInput{RequestTime: requestTime, ResponseTime: responseTime, Now: now}
	switch {
	case resp.StatusCode == http.StatusNotModified:
		return e.handleRevalidate304(req, snap, origin, decision, id, oldMeta, resp, in, host, keyHash)
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		e.retireOldObject(id, oldMeta.Generation)
		return resp, true, nil
	case resp.StatusCode >= http.StatusInternalServerError:
		return resp, true, nil
	case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNonAuthoritativeInfo:
		return e.handleRevalidate200(req, snap, decision, id, oldMeta, resp, in)
	default:
		return resp, true, nil
	}
}

func (e *Engine) handleRevalidate304(req *http.Request, snap *requestSnapshot, origin Origin, decision requestDecision, id objectIdentity, oldMeta storedMetadata, resp *http.Response, in freshnessInput, host, keyHash string) (*http.Response, bool, error) {
	if resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err := req.Context().Err(); err != nil {
		return nil, true, err
	}
	st := e.currentStore()
	if st == nil {
		return e.fallbackUnconditional(req, snap, origin, decision, host, keyHash)
	}
	result := mergeRevalidate304(
		oldMeta,
		resp,
		req,
		decision,
		in,
		responseAdmissionConfig{MaxObjectSize: e.cfg.MaxObjectSize},
		e.cfg.Defaults,
	)
	if !result.OK {
		e.retireOldObject(id, oldMeta.Generation)
		return e.fallbackUnconditional(req, snap, origin, decision, host, keyHash)
	}

	respReader, entry, err := st.openObjectEntry(req.Context(), id)
	if err != nil {
		if respReader != nil {
			_ = respReader.Close()
		}
		if oldObjectOpenIsCorrupt(err) {
			return e.fallbackAfterCorruptOldObject(req, snap, origin, decision, id, oldMeta.Generation, host, keyHash)
		}
		return e.staleOrUnavailable(req, snap, origin, decision, id, host, keyHash)
	}
	if entry.Generation != oldMeta.Generation || entry.BodyLength != oldMeta.BodyLength {
		if respReader != nil {
			_ = respReader.Close()
		}
		if entry.Generation == oldMeta.Generation && entry.BodyLength != oldMeta.BodyLength {
			return e.fallbackAfterCorruptOldObject(req, snap, origin, decision, id, oldMeta.Generation, host, keyHash)
		}
		return e.staleOrUnavailable(req, snap, origin, decision, id, host, keyHash)
	}
	sw, copyReader, err := st.beginRefreshStream(req.Context(), id, oldMeta, result.Merged, e.cfg.MaxObjectSize, storeDurability(e.cfg.Durability))
	if err != nil {
		_ = respReader.Close()
		if ctxErr := req.Context().Err(); ctxErr != nil {
			return nil, true, ctxErr
		}
		if errors.Is(err, errGenerationStale) {
			return e.staleOrUnavailable(req, snap, origin, decision, id, host, keyHash)
		}
		e.retireOldObject(id, oldMeta.Generation)
		return e.fallbackUnconditional(req, snap, origin, decision, host, keyHash)
	}
	if _, copyErr := io.Copy(sw, copyReader); copyErr != nil {
		sw.abort()
		_ = copyReader.Close()
		_ = respReader.Close()
		if ctxErr := req.Context().Err(); ctxErr != nil {
			return nil, true, ctxErr
		}
		e.retireOldObject(id, oldMeta.Generation)
		return e.fallbackUnconditional(req, snap, origin, decision, host, keyHash)
	}
	_ = copyReader.Close()
	if finishErr := sw.finish(req.Context(), -1, true); finishErr != nil {
		if ctxErr := req.Context().Err(); ctxErr != nil {
			_ = respReader.Close()
			return nil, true, ctxErr
		}
		if errors.Is(finishErr, errGenerationStale) {
			_ = respReader.Close()
			return e.staleOrUnavailable(req, snap, origin, decision, id, host, keyHash)
		}
		if sw.verified && e.oldGenerationStillCurrent(st, id, oldMeta.Generation) {
			outcome, retireErr := e.retireVerifiedOldObject(st, id, oldMeta.Generation)
			if outcome == retireOutcomeNoop && errors.Is(retireErr, errGenerationStale) {
				_ = respReader.Close()
				return e.staleOrUnavailable(req, snap, origin, decision, id, host, keyHash)
			}
			return e.revalidatedStoredResponse(req, respReader, result), true, nil
		}
		_ = respReader.Close()
		outcome, retireErr := e.retireVerifiedOldObject(st, id, oldMeta.Generation)
		if outcome == retireOutcomeNoop && errors.Is(retireErr, errGenerationStale) {
			return e.staleOrUnavailable(req, snap, origin, decision, id, host, keyHash)
		}
		return e.fallbackUnconditional(req, snap, origin, decision, host, keyHash)
	}
	return e.revalidatedStoredResponse(req, respReader, result), true, nil
}

// oldObjectOpenIsCorrupt classifies an openObjectEntry error without treating
// errObjectNotFound or a concurrent generation change as corruption.
func oldObjectOpenIsCorrupt(err error) bool {
	if err == nil || errors.Is(err, errObjectNotFound) || errors.Is(err, errGenerationStale) {
		return false
	}
	var openErr *objectOpenError
	if errors.As(err, &openErr) {
		return openErr.Invalidate()
	}
	return errors.Is(err, fs.ErrNotExist)
}

// fallbackAfterCorruptOldObject retires a confirmed corrupt old generation and
// then performs the single unconditional MISS. A generation that changed before
// retirement is rechecked instead of being retired or served.
func (e *Engine) fallbackAfterCorruptOldObject(req *http.Request, snap *requestSnapshot, origin Origin, decision requestDecision, id objectIdentity, expected uint64, host, keyHash string) (*http.Response, bool, error) {
	st := e.currentStore()
	if st == nil {
		return e.staleOrUnavailable(req, snap, origin, decision, id, host, keyHash)
	}
	outcome, retireErr := e.retireVerifiedOldObject(st, id, expected)
	if outcome == retireOutcomeNoop && errors.Is(retireErr, errGenerationStale) {
		return e.staleOrUnavailable(req, snap, origin, decision, id, host, keyHash)
	}
	return e.fallbackUnconditional(req, snap, origin, decision, host, keyHash)
}

func (e *Engine) staleOrUnavailable(req *http.Request, snap *requestSnapshot, origin Origin, decision requestDecision, id objectIdentity, host, keyHash string) (*http.Response, bool, error) {
	if err := req.Context().Err(); err != nil {
		return nil, true, err
	}
	if resp, ok := e.serveHit(req, decision, id); ok {
		e.logDecision(host, "hit", reasonHit, keyHash)
		return resp, true, nil
	}
	return e.fallbackUnconditional(req, snap, origin, decision, host, keyHash)
}

func (e *Engine) fallbackUnconditional(req *http.Request, snap *requestSnapshot, origin Origin, decision requestDecision, host, keyHash string) (*http.Response, bool, error) {
	if err := req.Context().Err(); err != nil {
		return nil, true, err
	}
	fallbackReq := snap.unconditionalRequest(req.Context())
	if fallbackReq == nil {
		fallbackReq = req
	}
	requestTime := e.nowTime()
	resp, err := e.forwardMiss(fallbackReq, origin, decision, fallbackReq, requestTime, nil)
	return resp, true, err
}

func (e *Engine) oldGenerationStillCurrent(st *store, id objectIdentity, generation uint64) bool {
	st.mu.RLock()
	defer st.mu.RUnlock()
	entry, ok := st.index.lookup(id)
	return ok && entry.Generation == generation
}

func (e *Engine) revalidatedStoredResponse(req *http.Request, reader *objectReader, result revalidate304Result) *http.Response {
	return &http.Response{
		Status:        hitStatus(result.StatusCode),
		StatusCode:    result.StatusCode,
		Proto:         req.Proto,
		ProtoMajor:    req.ProtoMajor,
		ProtoMinor:    req.ProtoMinor,
		Header:        result.FinalHeader.Clone(),
		ContentLength: result.BodyLength,
		Body:          newBoundedBodyReader(reader, result.BodyLength, nil),
		Request:       req,
	}
}

// retireVerifiedOldObject retires the verified old generation after a refresh
// commit failure. The caller keeps the response reader pinned, so retirement
// cannot physically delete the body until the response finishes.
func (e *Engine) retireVerifiedOldObject(st *store, id objectIdentity, generation uint64) (retireOutcome, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cacheCorruptInvalidateTimeout)
	defer cancel()
	return st.retireObjectIfGeneration(ctx, id, generation)
}

func (e *Engine) retireOldObject(id objectIdentity, generation uint64) {
	st := e.currentStore()
	if st == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), cacheCorruptInvalidateTimeout)
	defer cancel()
	_, _ = st.retireObjectIfGeneration(ctx, id, generation)
}

func (e *Engine) handleRevalidate200(req *http.Request, snap *requestSnapshot, decision requestDecision, id objectIdentity, oldMeta storedMetadata, resp *http.Response, in freshnessInput) (*http.Response, bool, error) {
	if err := req.Context().Err(); err != nil {
		return nil, true, err
	}
	st := e.currentStore()
	variantReq := snap.unconditionalRequest(req.Context())
	if variantReq == nil {
		variantReq = req
	}
	p := safeResponsePipeline(func() responsePipeline {
		return e.evaluatePipeline(
			variantReq,
			decision,
			resp,
			in,
			responseAdmissionConfig{MaxObjectSize: e.cfg.MaxObjectSize},
			freshnessConfigFor(decision, e.cfg.Defaults),
		)
	})
	// Cache-internal pipeline failures are Best-Effort: forward the origin
	// response unchanged and keep any existing stored object.
	if p.internalError {
		return resp, true, nil
	}
	storable := st != nil && p.snapshot.ready() &&
		p.snapshot.statusCode != http.StatusNoContent &&
		storageEligibilityFor(p.admission, p.freshness).Storable
	if !storable {
		e.retireOldObject(id, oldMeta.Generation)
		return resp, true, nil
	}
	variant, ok := p.variant.usableKey()
	if !ok {
		e.retireOldObject(id, oldMeta.Generation)
		return resp, true, nil
	}
	base, ok := decision.cacheKey()
	if !ok {
		e.retireOldObject(id, oldMeta.Generation)
		return resp, true, nil
	}
	newID := newObjectIdentity(base.hash, variant.hash)
	meta, err := metadataFromSnapshot(p.snapshot, newID, 1, 1, zerosHash, e.nowTime())
	if err != nil {
		return resp, true, nil
	}
	applyAbsoluteFreshness(&meta, p.freshness, decision, e.cfg.Defaults, in)
	sw, err := st.beginRevalidate200Stream(req.Context(), newID, oldMeta.Generation, meta, e.cfg.MaxObjectSize, storeDurability(e.cfg.Durability))
	if err != nil {
		return resp, true, nil
	}
	resp.Body = newRevalidateTeeBody(
		resp.Body,
		sw,
		p.snapshot.bodyLength,
		p.snapshot.trailerPending,
		resp,
		func(success bool) {
			if !success {
				e.retireOldObject(id, oldMeta.Generation)
			}
		},
	)
	return resp, true, nil
}
