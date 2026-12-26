package cache

// P3-2.1: map a cache config error to the static field name reported in the
// disable WARN. Matching is anchored: only the first error segment is
// considered, its requirement-code prefix is stripped, and the remaining text
// must start with a known, fixed prefix. User-supplied values appear later in
// the message, so they can never change the result, and only static field names
// are ever returned.

import "strings"

// configFieldPrefixes is an ordered whitelist of anchored prefixes. More
// specific prefixes must appear before broader ones that share a prefix.
var configFieldPrefixes = []struct {
	prefix string
	field  string
}{
	// --- Environment variables (full key followed by ": "). ---
	{"TUNNEL_CACHE_MAX_OBJECT_SIZE: ", "max_object_size"},
	{"TUNNEL_CACHE_MAX_SIZE: ", "max_size"},
	{"TUNNEL_CACHE_MIN_FREE_BYTES: ", "min_free_bytes"},
	{"TUNNEL_CACHE_MEMORY_INDEX_BUDGET: ", "memory_index_budget"},
	{"TUNNEL_CACHE_DEFAULT_TTL: ", "defaults.ttl"},
	{"TUNNEL_CACHE_DEFAULT_GRACE: ", "defaults.grace"},
	{"TUNNEL_CACHE_DEFAULT_KEEP: ", "defaults.keep"},
	{"TUNNEL_CACHE_PROBE_SCAN_INTERVAL: ", "probe.scan_interval"},
	{"TUNNEL_CACHE_PROBE_MIN_INTERVAL: ", "probe.min_interval"},
	{"TUNNEL_CACHE_PROBE_MAX_INTERVAL: ", "probe.max_interval"},
	{"TUNNEL_CACHE_PROBE_TIMEOUT: ", "probe.timeout"},
	{"TUNNEL_CACHE_PROBE_BACKOFF_MIN: ", "probe.backoff"},
	{"TUNNEL_CACHE_PROBE_BACKOFF_MAX: ", "probe.backoff"},
	{"TUNNEL_CACHE_NOT_FOUND_RECHECK: ", "probe.not_found_recheck"},
	{"TUNNEL_CACHE_NOT_FOUND_CONFIRMATIONS: ", "probe.not_found_confirmations"},
	{"TUNNEL_CACHE_PROBE_CONCURRENCY: ", "probe.concurrency"},
	{"TUNNEL_CACHE_PROBE_RATE: ", "probe.rate"},
	{"TUNNEL_CACHE_PROBE_MAX_DOWNLOAD: ", "probe.max_download"},
	{"TUNNEL_CACHE_PROBE_ENABLED: ", "probe.enabled"},
	{"TUNNEL_CACHE_SERVE_STALE_ON_ERROR: ", "stale.serve_on_origin_error"},
	{"TUNNEL_CACHE_ALLOW_STALE_ON_500: ", "stale.allow_500"},
	{"TUNNEL_CACHE_MAX_STALE: ", "stale.max_stale"},
	{"TUNNEL_CACHE_ADMIN_ENABLED: ", "admin.enabled"},
	{"TUNNEL_CACHE_METRICS: ", "metrics"},
	{"TUNNEL_CACHE_X_CACHE_HEADER: ", "x_cache_header"},
	{"TUNNEL_CACHE_STATUS_HEADER: ", "status_header"},
	{"TUNNEL_CACHE_REDACT_HOST: ", "redact_host"},
	{"TUNNEL_CACHE_ENABLED: ", "enabled"},
	// Simple-mode rule variables.
	{"TUNNEL_CACHE_TTL: ", "rules.ttl"},
	{"TUNNEL_CACHE_GRACE: ", "rules.grace"},
	{"TUNNEL_CACHE_KEEP: ", "rules.keep"},
	{"TUNNEL_CACHE_IGNORE_NO_CACHE: ", "rules.ignore_origin_no_cache"},
	{"TUNNEL_CACHE_ANONYMOUS_ONLY: ", "rules.anonymous_only"},

	// --- YAML field paths (CFG-005). ---
	{"defaults.ttl: ", "defaults.ttl"},
	{"defaults.grace: ", "defaults.grace"},
	{"defaults.keep: ", "defaults.keep"},
	{"stale.max_stale: ", "stale.max_stale"},
	{"max_object_size: ", "max_object_size"},
	{"max_size: ", "max_size"},
	{"min_free_bytes: ", "min_free_bytes"},
	{"memory_index_budget: ", "memory_index_budget"},
	{"probe: scan_interval", "probe.scan_interval"},
	{"probe: min_interval", "probe.min_interval"},
	{"probe: max_interval", "probe.max_interval"},
	{"probe: timeout", "probe.timeout"},
	{"probe: rate", "probe.rate"},
	{"probe: max_download_bytes", "probe.max_download"},
	{"probe: failure_backoff", "probe.backoff"},
	{"probe: not_found_recheck", "probe.not_found_recheck"},
	{"probe: ", "probe"},

	// --- Validate messages (CFG-005). ---
	{"invalid durability ", "durability"},
	{"max_object_size ", "max_object_size"},
	{"max_size ", "max_size"},
	{"min_free_bytes ", "min_free_bytes"},
	{"memory_index_budget ", "memory_index_budget"},
	{"default ttl ", "defaults.ttl"},
	{"default grace ", "defaults.grace"},
	{"default keep ", "defaults.keep"},
	{"max_stale ", "stale.max_stale"},
	{"probe.enabled", "probe.enabled"},
	{"probe scheduler ", "probe.scheduler"},
	{"probe min_interval/max_interval ", "probe"},
	{"probe min_interval ", "probe.min_interval"},
	{"probe max_interval ", "probe.max_interval"},
	{"probe concurrency ", "probe.concurrency"},
	{"probe scan_interval ", "probe.scan_interval"},
	{"probe max_download ", "probe.max_download"},
	{"probe rate ", "probe.rate"},
	{"probe timeout ", "probe.timeout"},
	{"probe backoff_min ", "probe.backoff"},
	{"probe backoff_max ", "probe.backoff"},
	{"probe backoff ", "probe.backoff"},
	{"not_found_confirmations ", "probe.not_found_confirmations"},
	{"not_found_recheck ", "probe.not_found_recheck"},
	{"cache enabled but no rules", "rules"},
	{"duplicate rule name ", "rules"},
	{"rule ", "rules"},

	// --- Rules parsing (CFG-003/CFG-008). ---
	{"invalid rules JSON", "rules"},
	{"rule #", "rules"},
	{"rules file is ", "rules"},
	{"inline rules are ", "rules"},
	{"simple mode requires ", "rules"},

	// --- Logging (CFG-010). ---
	{"CLOUDFLARED_CACHE_LOG_LEVEL: ", "logging.level"},
	{"CLOUDFLARED_CACHE_LOG_OUTPUT: ", "logging.output"},
	{"CLOUDFLARED_CACHE_LOG_FILE: ", "logging.file"},
	{"CLOUDFLARED_CACHE_LOG_FORMAT: ", "logging.format"},
	{"logging.level ", "logging.level"},
	{"logging.output=file requires", "logging.file"},
	{"logging.output ", "logging.output"},
	{"logging.file ", "logging.file"},
	{"logging.format ", "logging.format"},

	// --- Sites directory (CFG-011). ---
	{"read sites directory", "sites_directory"},
	{"read sites file", "sites_directory"},
	{"sites entry ", "sites_directory"},
	{"sites file is ", "rules"},
	{"sites file must ", "rules"},
	{"sites_directory ", "sites_directory"},

	// --- Admin (ADMIN-001). ---
	{"admin listen ", "admin.listen"},
	{"admin token_file ", "admin.token_file"},
}

// configErrorField returns the static field name for err, or "" when the first
// error segment is not a recognized, unambiguous config-error form.
func configErrorField(err error) string {
	if err == nil {
		return ""
	}
	seg := stripRequirementCode(firstErrorSegment(err.Error()))
	for _, m := range configFieldPrefixes {
		if strings.HasPrefix(seg, m.prefix) {
			return m.field
		}
	}
	return ""
}

// firstErrorSegment returns the text before the first "; " separator, which is
// the separator used when several config errors are joined into one message.
func firstErrorSegment(msg string) string {
	if i := strings.Index(msg, "; "); i >= 0 {
		return msg[:i]
	}
	return msg
}

// stripRequirementCode removes a leading requirement code such as "CFG-005: "
// or "ADMIN-001: ". Only a short code at the very start is stripped.
func stripRequirementCode(seg string) string {
	if !strings.HasPrefix(seg, "CFG-") && !strings.HasPrefix(seg, "ADMIN-") {
		return seg
	}
	i := strings.Index(seg, ": ")
	if i <= 0 || i > 16 {
		return seg
	}
	return seg[i+2:]
}
