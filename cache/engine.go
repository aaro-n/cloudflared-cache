package cache

import (
	"net/http"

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
}

// New validates the config and creates an engine. Callers should treat an
// error as "disable cache and keep the tunnel running" (LIFE-002).
func New(cfg Config, log zerolog.Logger) (*Engine, error) {
	if err := cfg.Validate(); err != nil {
		return nil, &ConfigError{Err: err}
	}
	return &Engine{cfg: cfg, log: log.With().Str("component", "cache").Logger()}, nil
}

// Enabled reports whether caching is on.
func (e *Engine) Enabled() bool { return e.cfg.Enabled }

// Config returns the resolved configuration.
func (e *Engine) Config() Config { return e.cfg }

// RoundTrip is the single integration point (docs/architecture.md section 3).
// T1 implements the total switch and passthrough; policy/store land in T2+.
func (e *Engine) RoundTrip(req *http.Request, origin Origin) (*http.Response, error) {
	if !e.cfg.Enabled {
		return origin.RoundTrip(req)
	}
	// The skeleton makes no cache decision yet. Log it so an enabled-but-no-op
	// cache is visible instead of silently pretending to cache.
	e.logDecision(req, "bypass", "engine_not_implemented")
	return origin.RoundTrip(req)
}
