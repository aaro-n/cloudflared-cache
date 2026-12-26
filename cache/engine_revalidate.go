package cache

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
)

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
	// A request-side no-cache (F-022) forces revalidation even while the
	// stored object is still fresh; every other gate below still applies.
	if entry.serviceable(now) && !decision.forceRevalidate {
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
		e.logDebugEvent("cache_revalidate", "origin_error", "origin_error", host, keyHash, "cache revalidation origin request failed")
		e.setCacheStatusHeader(resp, cacheStatusMiss)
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
		result := "404"
		if resp.StatusCode == http.StatusGone {
			result = "410"
		}
		e.logDebugEvent("cache_revalidate", result, "retired", host, keyHash, "cache revalidation retired old object")
		e.setCacheStatusHeader(resp, cacheStatusMiss)
		return resp, true, nil
	case resp.StatusCode >= http.StatusInternalServerError:
		e.logDebugEvent("cache_revalidate", "5xx", "origin_error", host, keyHash, "cache revalidation got origin error status")
		e.setCacheStatusHeader(resp, cacheStatusMiss)
		return resp, true, nil
	case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNonAuthoritativeInfo:
		result := "200"
		if resp.StatusCode == http.StatusNonAuthoritativeInfo {
			result = "203"
		}
		e.logDebugEvent("cache_revalidate", result, "revalidated", host, keyHash, "cache revalidation got replacement response")
		return e.handleRevalidate200(req, snap, decision, id, oldMeta, resp, in, host, keyHash)
	default:
		e.logDebugEvent("cache_revalidate", "other_status", "no_cache_change", host, keyHash, "cache revalidation status not handled")
		e.setCacheStatusHeader(resp, cacheStatusMiss)
		return resp, true, nil
	}
}

func (e *Engine) handleRevalidate304(req *http.Request, snap *requestSnapshot, origin Origin, decision requestDecision, id objectIdentity, oldMeta storedMetadata, resp *http.Response, in freshnessInput, host, keyHash string) (*http.Response, bool, error) {
	logReval := func(reason string) {
		e.logDebugEvent("cache_revalidate", "304", reason, host, keyHash, "cache revalidation 304 outcome")
	}
	if resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err := req.Context().Err(); err != nil {
		logReval("request_canceled")
		return nil, true, err
	}
	st := e.currentStore()
	if st == nil {
		logReval("store_unavailable")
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
		reason := string(result.Reason)
		if reason == "" {
			reason = "revalidate_rejected"
		}
		logReval(reason)
		e.retireOldObject(id, oldMeta.Generation)
		return e.fallbackUnconditional(req, snap, origin, decision, host, keyHash)
	}

	respReader, entry, err := st.openObjectEntry(req.Context(), id)
	if err != nil {
		if respReader != nil {
			_ = respReader.Close()
		}
		if oldObjectOpenIsCorrupt(err) {
			logReval("old_object_corrupt")
			return e.fallbackAfterCorruptOldObject(req, snap, origin, decision, id, oldMeta.Generation, host, keyHash)
		}
		logReval("old_object_unavailable")
		return e.staleOrUnavailable(req, snap, origin, decision, id, host, keyHash)
	}
	if entry.Generation != oldMeta.Generation || entry.BodyLength != oldMeta.BodyLength {
		if respReader != nil {
			_ = respReader.Close()
		}
		if entry.Generation == oldMeta.Generation && entry.BodyLength != oldMeta.BodyLength {
			logReval("old_object_corrupt")
			return e.fallbackAfterCorruptOldObject(req, snap, origin, decision, id, oldMeta.Generation, host, keyHash)
		}
		logReval("generation_changed")
		return e.staleOrUnavailable(req, snap, origin, decision, id, host, keyHash)
	}
	sw, copyReader, err := st.beginRefreshStream(req.Context(), id, oldMeta, result.Merged, e.cfg.MaxObjectSize, storeDurability(e.cfg.Durability))
	if err != nil {
		_ = respReader.Close()
		writeResult, writeReason := classifyWriteError(err)
		e.logDebugEvent("cache_write", writeResult, writeReason, host, keyHash, "revalidation refresh write rejected")
		if ctxErr := req.Context().Err(); ctxErr != nil {
			logReval("request_canceled")
			return nil, true, ctxErr
		}
		if errors.Is(err, errGenerationStale) {
			logReval("generation_changed")
			return e.staleOrUnavailable(req, snap, origin, decision, id, host, keyHash)
		}
		logReval("refresh_failed")
		e.retireOldObject(id, oldMeta.Generation)
		return e.fallbackUnconditional(req, snap, origin, decision, host, keyHash)
	}
	sw.setObserver(e.writeObserver(host, keyHash))
	if _, copyErr := io.Copy(sw, copyReader); copyErr != nil {
		sw.abortWithOutcome("aborted", "refresh_copy_failed")
		_ = copyReader.Close()
		_ = respReader.Close()
		if ctxErr := req.Context().Err(); ctxErr != nil {
			logReval("request_canceled")
			return nil, true, ctxErr
		}
		logReval("refresh_failed")
		e.retireOldObject(id, oldMeta.Generation)
		return e.fallbackUnconditional(req, snap, origin, decision, host, keyHash)
	}
	_ = copyReader.Close()
	if finishErr := sw.finish(req.Context(), -1, true); finishErr != nil {
		if ctxErr := req.Context().Err(); ctxErr != nil {
			_ = respReader.Close()
			logReval("request_canceled")
			return nil, true, ctxErr
		}
		if errors.Is(finishErr, errGenerationStale) {
			_ = respReader.Close()
			logReval("generation_changed")
			return e.staleOrUnavailable(req, snap, origin, decision, id, host, keyHash)
		}
		if sw.verified && e.oldGenerationStillCurrent(st, id, oldMeta.Generation) {
			outcome, retireErr := e.retireVerifiedOldObject(st, id, oldMeta.Generation)
			if outcome == retireOutcomeNoop && errors.Is(retireErr, errGenerationStale) {
				_ = respReader.Close()
				logReval("generation_changed")
				return e.staleOrUnavailable(req, snap, origin, decision, id, host, keyHash)
			}
			logReval("revalidated")
			return e.revalidatedStoredResponse(req, respReader, result), true, nil
		}
		_ = respReader.Close()
		outcome, retireErr := e.retireVerifiedOldObject(st, id, oldMeta.Generation)
		if outcome == retireOutcomeNoop && errors.Is(retireErr, errGenerationStale) {
			logReval("generation_changed")
			return e.staleOrUnavailable(req, snap, origin, decision, id, host, keyHash)
		}
		logReval("refresh_failed")
		return e.fallbackUnconditional(req, snap, origin, decision, host, keyHash)
	}
	logReval("revalidated")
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
	resp, err := e.forwardMiss(fallbackReq, origin, decision, fallbackReq, requestTime, host, keyHash, cacheStatusMiss, nil)
	return resp, true, err
}

func (e *Engine) oldGenerationStillCurrent(st *store, id objectIdentity, generation uint64) bool {
	st.mu.RLock()
	defer st.mu.RUnlock()
	entry, ok := st.index.lookup(id)
	return ok && entry.Generation == generation
}

func (e *Engine) revalidatedStoredResponse(req *http.Request, reader *objectReader, result revalidate304Result) *http.Response {
	resp := &http.Response{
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
	e.setCacheStatusHeader(resp, cacheStatusHit)
	return resp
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

func (e *Engine) handleRevalidate200(req *http.Request, snap *requestSnapshot, decision requestDecision, id objectIdentity, oldMeta storedMetadata, resp *http.Response, in freshnessInput, host, keyHash string) (*http.Response, bool, error) {
	if err := req.Context().Err(); err != nil {
		return nil, true, err
	}
	e.setCacheStatusHeader(resp, cacheStatusMiss)
	logNotStored := func(reason string) {
		e.logDebugEvent("cache_response_not_stored", "not_stored", reason, host, keyHash, "revalidation response not stored")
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
		logNotStored("internal_error")
		return resp, true, nil
	}
	storable := st != nil && p.snapshot.ready() &&
		p.snapshot.statusCode != http.StatusNoContent &&
		storageEligibilityFor(p.admission, p.freshness).Storable
	if !storable {
		reason := notStoredPipelineReason(p)
		switch {
		case st == nil:
			reason = "store_unavailable"
		case reason == "" && p.snapshot.statusCode == http.StatusNoContent:
			reason = "status_no_content"
		case reason == "":
			reason = "not_storable"
		}
		logNotStored(reason)
		e.retireOldObject(id, oldMeta.Generation)
		return resp, true, nil
	}
	variant, ok := p.variant.usableKey()
	if !ok {
		logNotStored("variant_unusable")
		e.retireOldObject(id, oldMeta.Generation)
		return resp, true, nil
	}
	base, ok := decision.cacheKey()
	if !ok {
		logNotStored("cache_key_unavailable")
		e.retireOldObject(id, oldMeta.Generation)
		return resp, true, nil
	}
	newID := newObjectIdentity(base.hash, variant.hash)
	meta, err := metadataFromSnapshot(p.snapshot, newID, 1, 1, zerosHash, e.nowTime())
	if err != nil {
		logNotStored("metadata_invalid")
		return resp, true, nil
	}
	applyAbsoluteFreshness(&meta, p.freshness, decision, e.cfg.Defaults, in)
	sw, err := st.beginRevalidate200Stream(req.Context(), newID, oldMeta.Generation, meta, e.cfg.MaxObjectSize, storeDurability(e.cfg.Durability))
	if err != nil {
		result, reason := classifyWriteError(err)
		e.logDebugEvent("cache_write", result, reason, host, keyHash, "revalidation cache write rejected")
		return resp, true, nil
	}
	sw.setObserver(e.writeObserver(host, keyHash))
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
