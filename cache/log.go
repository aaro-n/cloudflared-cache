package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
)

// logDecision emits one structured decision log. It never logs query strings,
// cookies, authorization headers, bodies, or the full request path.
func (e *Engine) logDecision(req *http.Request, result, reason string) {
	host := req.Host
	path := ""
	if req.URL != nil {
		if host == "" {
			host = req.URL.Host
		}
		path = req.URL.Path
	}
	hash := cacheKeyHash(req.Method, host, path)
	logHost := host
	if e.cfg.RedactHost {
		logHost = "[redacted]"
	}
	e.log.Debug().
		Str("event", "cache_request").
		Str("result", result).
		Str("reason", reason).
		Str("method", req.Method).
		Str("host", logHost).
		Str("cache_key_hash", hash).
		Msg("cache decision")
}

func cacheKeyHash(method, host, path string) string {
	sum := sha256.Sum256([]byte(method + "|" + host + "|" + path))
	return hex.EncodeToString(sum[:8])
}
