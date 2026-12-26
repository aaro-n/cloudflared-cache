package cache

// Setup is the minimal integration seam cloudflared calls during tunnel
// configuration. It implements D55 (Cache Best-Effort): every cache-specific
// failure disables only the cache and emits one WARN. It never returns an error
// that could abort tunnel startup, and it does not touch cloudflared's own
// configuration path. Living in this package keeps the seam testable without
// adding upstream test files (which the patch boundary forbids).

import (
	"context"
	"errors"
	"io/fs"
	"runtime"
	"strings"

	"github.com/rs/zerolog"
	"gopkg.in/yaml.v3"
)

// DisabledReason is the stable, non-sensitive reason the cache was disabled.
// Values are the D55 enum; they never carry configuration values or paths.
type DisabledReason string

const (
	DisabledConfigUnreadable  DisabledReason = "config_unreadable"
	DisabledConfigInvalid     DisabledReason = "config_invalid"
	DisabledConfigConflict    DisabledReason = "config_conflict"
	DisabledConfigTooLarge    DisabledReason = "config_too_large"
	DisabledConfigUnsupported DisabledReason = "config_unsupported"
	DisabledStoreInitFailed   DisabledReason = "store_init_failed"
)

// SetupResult is the outcome of cache setup for the tunnel integration layer.
//
// The three runtime states stay distinct:
//   - not requested: Requested=false, Engine=nil;
//   - valid but disabled: Requested=true, Engine!=nil, Disabled=="";
//   - initialization failed: Requested=true, Engine=nil, Disabled!="".
//
// Engine is never a half-initialized value: a store initialization failure
// yields nil (F7). A valid-but-disabled config keeps a non-nil Engine so the
// sampler can run.
type SetupResult struct {
	Engine    *Engine
	Disabled  DisabledReason
	Requested bool
	Config    Config
}

// SetupSources carries the cloudflared-side inputs that the cache package
// cannot discover itself. MainCacheNode points at Configuration.Cache; a nil
// pointer or Kind==0 means the main config has no cache node. CLICacheConfig is
// the raw --cache-config value; SelectConfigFile applies trimming and falls
// back to CLOUDFLARED_CACHE_CONFIG.
type SetupSources struct {
	MainCacheNode  *yaml.Node
	CLICacheConfig string
}

// Setup is the compatibility entry point for callers that only have env
// values. It delegates to SetupWithSources with no main-config node and no CLI
// selector.
func Setup(ctx context.Context, log zerolog.Logger, getenv func(string) string) SetupResult {
	return SetupWithSources(ctx, log, getenv, SetupSources{})
}

// SetupWithSources loads, validates, constructs and opens the cache engine from
// the main-config cache node, the stage-A selected standalone file and the env
// field layer. It is called once from cloudflared's prepareTunnelConfig. Any
// cache-specific failure is downgraded to a WARN plus disabled cache;
// cloudflared keeps running.
//
// Sources are parsed in main -> standalone -> cross-source CFG-004 -> env order
// and merged only after every source succeeds, so a lower-priority error is
// never hidden by a higher-priority value. Source strings in logs are static
// names only.
func SetupWithSources(ctx context.Context, log zerolog.Logger, getenv func(string) string, src SetupSources) SetupResult {
	return setupWithPlatform(runtime.GOOS, ctx, log, getenv, src)
}

// setupWithPlatform is the testable implementation of SetupWithSources. The
// platform gate runs after parsing and validation (D1: config errors take
// priority over unsupported-feature classification) and before constructing
// or opening the store, so non-Linux never touches statfs or disk state.
func setupWithPlatform(goos string, ctx context.Context, log zerolog.Logger, getenv func(string) string, src SetupSources) SetupResult {
	mainPresent := src.MainCacheNode != nil && src.MainCacheNode.Kind != 0
	standalonePath, standaloneSelected := SelectConfigFile(src.CLICacheConfig, getenv("CLOUDFLARED_CACHE_CONFIG"))
	sources := setupSourcesList(mainPresent, standaloneSelected, hasCacheEnvSource(getenv))

	if !requestedWithSources(mainPresent, standaloneSelected, getenv) {
		return SetupResult{}
	}

	cfg := DefaultConfig()

	mainLayer, err := ParseYAMLNodeLayer(src.MainCacheNode)
	if err != nil {
		return setupConfigError(log, cfg, sources, err, "cache disabled: configuration error")
	}

	var standaloneLayer ConfigLayer
	if standaloneSelected {
		standaloneLayer, err = LoadStandaloneFile(standalonePath)
		if err != nil {
			return setupConfigError(log, cfg, sources, err, "cache disabled: configuration error")
		}
		// The standalone read/parse succeeded; only now can the source-level
		// CFG-004 conflict be reported, before any env parsing.
		if err := checkCrossSourceConflict(standaloneSelected, envRuleSources(getenv)); err != nil {
			return setupConfigError(log, cfg, sources, err, "cache disabled: configuration error")
		}
	}

	envLayer, warnings, err := FromEnvLayer(getenv)
	if err != nil {
		return setupConfigError(log, cfg, sources, err, "cache disabled: configuration error")
	}

	if err := applyLayer(&cfg, mainLayer); err != nil {
		return setupConfigError(log, cfg, sources, err, "cache disabled: invalid configuration")
	}
	if standaloneSelected {
		if err := applyLayer(&cfg, standaloneLayer); err != nil {
			return setupConfigError(log, cfg, sources, err, "cache disabled: invalid configuration")
		}
	}
	if err := applyLayer(&cfg, envLayer); err != nil {
		return setupConfigError(log, cfg, sources, err, "cache disabled: invalid configuration")
	}
	cfg.Warnings = append(cfg.Warnings, warnings...)

	// CFG-011: site rules load after every layer has merged (sites rules get
	// the lowest first-match priority) and before validation, so site file
	// errors are plain cache configuration errors (D55).
	if cfg.SitesDirectory != "" {
		siteRules, err := loadSiteRules(cfg.SitesDirectory)
		if err != nil {
			return setupConfigError(log, cfg, sources, err, "cache disabled: configuration error")
		}
		cfg.Rules = append(cfg.Rules, siteRules...)
	}

	// D1: parse/validation errors take priority over unsupported-feature
	// classification, so a real configuration error is never masked.
	if err := cfg.Validate(); err != nil {
		return setupConfigError(log, cfg, sources, err, "cache disabled: invalid configuration")
	}

	// D52/D57: non-Linux platforms are disabled after validation and before
	// Engine/Open, so statfs and store are never touched while config errors
	// still keep their D1 priority. The tunnel continues in passthrough (D55).
	if res, disabled := setupPlatformGate(goos, log, sources); disabled {
		res.Config = cfg
		return res
	}

	// D55/PD-07: after a successful parse, an explicit request for an
	// unimplemented feature disables the cache. Defaults never trigger this.
	if feature, ok := ExplicitUnsupported(cfg); ok {
		logCacheUnsupported(log, feature, sources)
		return SetupResult{Disabled: DisabledConfigUnsupported, Requested: true, Config: cfg}
	}

	engine, err := New(cfg, log)
	if err != nil {
		return setupConfigError(log, cfg, sources, err, "cache disabled: invalid configuration")
	}
	for _, w := range cfg.Warnings {
		log.Warn().Str("component", "cache").Msg(w)
	}

	if cfg.Enabled {
		if openErr := engine.Open(ctx); openErr != nil {
			// Never inject a half-initialized engine (F7): drop it and fall back
			// to cloudflared's passthrough behavior.
			logStoreInitFailed(log, sources)
			return SetupResult{Disabled: DisabledStoreInitFailed, Requested: true, Config: cfg}
		}
	}

	logCacheLoaded(log, cfg, sources)
	return SetupResult{Engine: engine, Requested: true, Config: cfg}
}

// setupConfigError logs one static D55 WARN and returns a disabled result.
func setupConfigError(log zerolog.Logger, cfg Config, sources string, err error, msg string) SetupResult {
	reason := classifyOrInvalid(err)
	logCacheDisabled(log, reason, sources, configErrorField(err), msg)
	return SetupResult{Disabled: reason, Requested: true, Config: cfg}
}

// setupSourcesList returns the fixed-order static source names that actually
// participated: main,standalone,env. It never carries paths or values.
func setupSourcesList(mainPresent, standaloneSelected, envSource bool) string {
	parts := make([]string, 0, 3)
	if mainPresent {
		parts = append(parts, "main")
	}
	if standaloneSelected {
		parts = append(parts, "standalone")
	}
	if envSource {
		parts = append(parts, "env")
	}
	return strings.Join(parts, ",")
}

func logCacheDisabled(log zerolog.Logger, reason DisabledReason, sources, field, msg string) {
	event := log.Warn().
		Str("component", "cache").
		Str("event", "cache_disabled").
		Str("reason", string(reason))
	if sources != "" {
		event = event.Str("sources", sources)
	}
	if field != "" {
		event = event.Str("field", field)
	}
	event.Msg(msg)
}

// logCacheUnsupported logs an explicit request for an unimplemented feature. It
// emits only the static enum name and static source list; never config values,
// paths, or tokens.
func logCacheUnsupported(log zerolog.Logger, feature UnsupportedFeature, sources string) {
	event := log.Warn().
		Str("component", "cache").
		Str("event", "cache_disabled").
		Str("reason", string(DisabledConfigUnsupported)).
		Str("feature", string(feature))
	if sources != "" {
		event = event.Str("sources", sources)
	}
	event.Msg("cache disabled: requested feature is not implemented")
}

// logStoreInitFailed emits the static store failure WARN without the path.
func logStoreInitFailed(log zerolog.Logger, sources string) {
	event := log.Warn().
		Str("component", "cache").
		Str("event", "cache_disabled").
		Str("reason", string(DisabledStoreInitFailed))
	if sources != "" {
		event = event.Str("sources", sources)
	}
	event.Msg("cache disabled: store initialization failed")
}

// logCacheLoaded emits the successful load line with static source names only.
func logCacheLoaded(log zerolog.Logger, cfg Config, sources string) {
	event := log.Info().
		Str("component", "cache").
		Bool("enabled", cfg.Enabled)
	if sources != "" {
		event = event.Str("sources", sources)
	}
	event.Int("rules", len(cfg.Rules)).
		Msg("cache configuration loaded")
}

func classifyOrInvalid(err error) DisabledReason {
	reason, ok := ClassifyConfigError(err)
	if !ok {
		return DisabledConfigInvalid
	}
	return reason
}

// crossSourceConflictText is the single CFG-004 text for a selected standalone
// cache file coexisting with any env rule source (CFG6-12). It carries no path,
// env key, or value.
const crossSourceConflictText = "CFG-004: standalone cache config conflicts with an environment rules source"

// checkCrossSourceConflict reports the cross-source CFG-004 conflict between a
// selected standalone cache file and any env rule source. It is a pure
// source-level predicate: file contents are irrelevant, multiple env sources
// still yield one error, and an unselected standalone source never conflicts.
//
// T-CFG6-6 calls it from Setup after standalone loading succeeds and before the
// env layer is parsed (Q4 priority order).
func checkCrossSourceConflict(standaloneSelected bool, env envRuleSourcesResult) error {
	if !standaloneSelected || (!env.Simple && !env.Inline && !env.RulesFile) {
		return nil
	}
	return errors.New(crossSourceConflictText)
}

// ClassifyConfigError maps a cache configuration error to a D55 reason. It is a
// pure function over the requirement codes the parsers already emit, and it
// does not import any cloudflared package. ok is false for errors that carry no
// recognized cache config code; callers then fall back to config_invalid.
//
// Only the first error segment and its anchored requirement code are used, so a
// rule name or config value containing "CFG-004"/"CFG-008" cannot change the
// reason.
func ClassifyConfigError(err error) (DisabledReason, bool) {
	if err == nil {
		return "", false
	}
	code, rest := splitRequirementCode(firstErrorSegment(err.Error()))
	if isUnreadableConfigError(err, code, rest) {
		return DisabledConfigUnreadable, true
	}
	switch code {
	case "CFG-008":
		return DisabledConfigTooLarge, true
	case "CFG-004":
		return DisabledConfigConflict, true
	case "CFG-007", "CFG-003", "CFG-005", "CFG-009", "CFG-010", "CFG-011", "ADMIN-001":
		return DisabledConfigInvalid, true
	default:
		return "", false
	}
}

// splitRequirementCode separates a leading requirement code ("CFG-005: ") from
// the rest of the first error segment. Only a short code at the very start is
// recognized.
func splitRequirementCode(seg string) (code, rest string) {
	if !strings.HasPrefix(seg, "CFG-") && !strings.HasPrefix(seg, "ADMIN-") {
		return "", seg
	}
	i := strings.Index(seg, ": ")
	if i <= 0 || i > 16 {
		return "", seg
	}
	return seg[:i], seg[i+2:]
}

// isUnreadableConfigError distinguishes "could not read the file" (missing,
// permission, wrong type) from "read but invalid". Both use CFG-007, so the
// wrapped OS error or the anchored "read " action disambiguates.
func isUnreadableConfigError(err error, code, rest string) bool {
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return true
	}
	if code != "CFG-007" && code != "CFG-011" {
		return false
	}
	return strings.HasPrefix(rest, "read ")
}
