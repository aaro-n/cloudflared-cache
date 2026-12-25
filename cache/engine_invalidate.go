package cache

import (
	"context"
	"net/http"
	"time"
)

// cacheUnsafeInvalidateTimeout bounds best-effort target URI invalidation. It
// matches the corruption invalidation budget and is not a hard filesystem
// timeout: os.Remove cannot be interrupted once entered.
const cacheUnsafeInvalidateTimeout = 2 * time.Second

func isSafeRequestMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	default:
		return false
	}
}

func isNonErrorStatus(status int) bool {
	return status >= 200 && status <= 399
}

// invalidateAfterUnsafeRequest implements RFC 9111 section 4.4 for the target
// URI only (PD-06A). Same-origin Location/Content-Location invalidation
// (PD-06B) is intentionally not implemented. The origin response is never
// changed and invalidation failures degrade to logging.
func (e *Engine) invalidateAfterUnsafeRequest(decision requestDecision, resp *http.Response, unsafe bool, host, keyHash string) {
	if resp == nil || !isNonErrorStatus(resp.StatusCode) {
		return
	}
	if !unsafe {
		return
	}
	// Only a valid parsed target URI that reached the method gate is eligible.
	// Unsafe paths and invalid targets never populate a cache entry. The
	// request itself is ineligible for lookup, so read decision.key directly.
	if !decision.keyOK || decision.reason != reasonMethod {
		return
	}
	base := decision.key
	st := e.currentStore()
	if st == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), cacheUnsafeInvalidateTimeout)
	defer cancel()
	if err := st.invalidateBaseKey(ctx, base.hex()); err != nil {
		_, reason := classifyWriteError(err)
		e.fillLogEvent(e.log.Warn(), "cache_invalidate", "failed", reason, host, keyHash).
			Msg("cache target invalidation failed")
		return
	}
	e.logDebugEvent("cache_invalidate", "invalidated", "unsafe_method", host, keyHash, "cache target invalidated")
}
