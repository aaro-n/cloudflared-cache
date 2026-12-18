package cache

import "strings"

// RedactLogValue reports whether an environment key is a cache configuration
// source whose value must not be written to logs (CFG6-03 / design §6.2 / D56).
// Every TUNNEL_CACHE_* key is sensitive, including sampling and future keys;
// other keys are left to cloudflared's existing secret handling.
//
// It never reads the environment, mutates its input or emits logs. On a match
// it returns the canonical placeholder and true; otherwise it returns "" and
// false so the caller keeps the original value.
func RedactLogValue(key string) (value string, ok bool) {
	if strings.HasPrefix(key, "TUNNEL_CACHE_") {
		return redactedLogValue, true
	}
	return "", false
}

const redactedLogValue = "*****"
