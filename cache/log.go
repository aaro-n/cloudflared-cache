package cache

import (
	"net/http"
)

// logDecision emits one structured decision log. It never logs query strings,
// cookies, authorization headers, bodies, or the full request path.
func (e *Engine) logDecision(host, result string, reason decisionReason, keyHash string) {
	logHost := host
	if e.cfg.RedactHost {
		logHost = "[redacted]"
	}
	event := e.log.Debug().
		Str("event", "cache_request").
		Str("result", result).
		Str("reason", string(reason)).
		Str("host", logHost)
	if keyHash != "" {
		event = event.Str("cache_key_hash", keyHash)
	}
	event.Msg("cache decision")
}

// requestHostForLog returns a validated host name for bypass logs. Invalid or
// unbounded Host values are omitted instead of being echoed verbatim.
func requestHostForLog(req *http.Request) string {
	if req == nil {
		return ""
	}
	raw := req.Host
	if raw == "" && req.URL != nil {
		raw = req.URL.Host
	}
	if raw == "" {
		return ""
	}
	host, _, _, err := splitAuthority(raw)
	if err != nil {
		return ""
	}
	return host
}
