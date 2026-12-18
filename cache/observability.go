package cache

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/rs/zerolog"
)

// Cache status header values. The header is a diagnostic signal only; it never
// carries paths, keys or origin provenance beyond the three static states.
const (
	cacheStatusHeaderName = "X-Cloudflared-Cache"
	cacheStatusHit        = "HIT"
	cacheStatusMiss       = "MISS"
	cacheStatusBypass     = "BYPASS"
)

// setCacheStatusHeader removes any origin-supplied X-Cloudflared-Cache value
// (case-insensitively and including multiple fields) and, when status is
// non-empty and diagnostics are enabled, writes the cache layer's own value.
// Passing an empty status cleans the forged header without emitting one; this
// is used when StatusHeader=false so disabling the header never disables cache.
func (e *Engine) setCacheStatusHeader(resp *http.Response, status string) {
	if e == nil || resp == nil {
		return
	}
	removeHeaderCaseInsensitive(resp.Header, cacheStatusHeaderName)
	if status == "" || !e.cfg.StatusHeader {
		return
	}
	if resp.Header == nil {
		resp.Header = make(http.Header)
	}
	resp.Header.Set(cacheStatusHeaderName, status)
}

func removeHeaderCaseInsensitive(h http.Header, name string) {
	if h == nil {
		return
	}
	for key := range h {
		if strings.EqualFold(key, name) {
			delete(h, key)
		}
	}
}

// fillLogEvent attaches the static diagnostic fields shared by cache lifecycle
// and request logs. host is redacted when configured; values must be static
// enums, never paths, header values or raw errors.
func (e *Engine) logStoreReady(st *store) {
	if e == nil || st == nil {
		return
	}
	report := st.recoveryStats()
	e.log.Info().
		Str("event", "cache_store_ready").
		Int("objects", st.objectCount()).
		Int("removed_metadata", report.RemovedMetadata).
		Int("removed_bodies", report.RemovedBodies).
		Int("removed_temp", report.RemovedTemp).
		Int("removed_trash", report.RemovedTrash).
		Int("cleanup_failures", report.CleanupFailures).
		Bool("writable", st.writableState()).
		Msg("cache store ready")
}

func (e *Engine) logStorageState(writable bool, reason string) {
	if e == nil {
		return
	}
	if writable {
		e.log.Info().
			Str("event", "cache_storage_state").
			Str("state", "writable").
			Str("reason", reason).
			Msg("cache storage writable")
		return
	}
	e.log.Warn().
		Str("event", "cache_storage_state").
		Str("state", "read_only").
		Str("reason", reason).
		Msg("cache storage not writable")
}

func (e *Engine) logCloseSummary(samplerUsed bool, samplerErr error, storeUsed bool, storeErr error, err error) {
	if e == nil {
		return
	}
	samplerState := "not_started"
	if samplerUsed {
		samplerState = closeState(samplerErr)
	}
	storeState := "not_started"
	if storeUsed {
		storeState = closeState(storeErr)
	}
	result := "ok"
	reason := "closed"
	if err != nil {
		result = "incomplete"
		switch {
		case errors.Is(samplerErr, context.DeadlineExceeded) || errors.Is(storeErr, context.DeadlineExceeded):
			reason = "timeout"
		case errors.Is(samplerErr, context.Canceled) || errors.Is(storeErr, context.Canceled):
			reason = "canceled"
		default:
			reason = "error"
		}
	}
	ev := e.log.Info()
	if err != nil {
		ev = e.log.Warn()
	}
	ev.Str("event", "cache_close").
		Str("result", result).
		Str("reason", reason).
		Str("sampler_state", samplerState).
		Str("store_state", storeState).
		Msg("cache engine closed")
}

func (e *Engine) fillLogEvent(ev *zerolog.Event, event, result, reason, host, keyHash string) *zerolog.Event {
	ev = ev.Str("event", event)
	if result != "" {
		ev = ev.Str("result", result)
	}
	if reason != "" {
		ev = ev.Str("reason", reason)
	}
	if host != "" {
		ev = ev.Str("host", e.redactedLogHost(host))
	}
	if keyHash != "" {
		ev = ev.Str("cache_key_hash", keyHash)
	}
	return ev
}

func (e *Engine) redactedLogHost(host string) string {
	if e.cfg.RedactHost {
		return "[redacted]"
	}
	return host
}

func (e *Engine) logDebugEvent(event, result, reason, host, keyHash, msg string) {
	e.fillLogEvent(e.log.Debug(), event, result, reason, host, keyHash).Msg(msg)
}

// notStoredPipelineReason maps a rejected response pipeline to a static,
// low-cardinality reason for cache_response_not_stored.
func notStoredPipelineReason(p responsePipeline) string {
	if p.internalError {
		return "internal_error"
	}
	if !p.admission.candidate() {
		if p.admission.reason != "" {
			return string(p.admission.reason)
		}
		return "admission_not_admissible"
	}
	if p.freshness.state == freshnessUndecidable {
		if p.freshness.reason != "" {
			return string(p.freshness.reason)
		}
		return "freshness_undecidable"
	}
	if !p.snapshot.ready() {
		if p.snapshot.reason != "" {
			return string(p.snapshot.reason)
		}
		return "snapshot_not_ready"
	}
	if elig := storageEligibilityFor(p.admission, p.freshness); !elig.Storable {
		if elig.Reason != "" {
			return string(elig.Reason)
		}
		return "not_storable"
	}
	return ""
}

// classifyWriteError converts a store write error into static result/reason
// values. It never returns the error text: filesystem errors can contain local
// paths.
func classifyWriteError(err error) (result, reason string) {
	switch {
	case err == nil:
		return "committed", "ok"
	case errors.Is(err, errCapacityExceeded):
		return "capacity_rejected", "capacity_exceeded"
	case errors.Is(err, errFreeSpaceLow):
		return "capacity_rejected", "free_space_low"
	case errors.Is(err, errStorageUnavailable):
		return "write_failed", "storage_unavailable"
	case isQuotaError(err):
		return "write_failed", "disk_quota"
	case isNoSpaceError(err):
		return "write_failed", "disk_space"
	case errors.Is(err, errStreamClosed):
		return "aborted", "client_closed"
	case errors.Is(err, errStreamTooLarge):
		return "aborted", "object_too_large"
	case errors.Is(err, errStreamLengthMismatch):
		return "aborted", "length_mismatch"
	case errors.Is(err, errStreamTrailer):
		return "aborted", "trailer_present"
	case errors.Is(err, errRefreshBodyMismatch):
		return "aborted", "refresh_body_mismatch"
	case errors.Is(err, errGenerationStale), errors.Is(err, errWriteLeaseReleased):
		return "aborted", "generation_stale"
	case errors.Is(err, errWriteLeaseInvalid):
		return "aborted", "lease_invalid"
	case errors.Is(err, errStoreNotReady), errors.Is(err, errStoreClosed):
		return "write_failed", "store_not_ready"
	case errors.Is(err, context.Canceled):
		return "aborted", "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "aborted", "timeout"
	case errors.Is(err, errDiskCheckFailed):
		return "write_failed", "disk_check_failed"
	default:
		return "write_failed", "write_failed"
	}
}

func (e *Engine) writeObserver(host, keyHash string) func(result, reason string) {
	return func(result, reason string) {
		e.logDebugEvent("cache_write", result, reason, host, keyHash, "cache write outcome")
	}
}

// closeState maps a close component error to a static state label.
func closeState(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "error"
	}
}
