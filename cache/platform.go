package cache

import "github.com/rs/zerolog"

// cachePlatformSupported implements D52/D57: the v1 store is Linux-only.
func cachePlatformSupported(goos string) bool {
	return goos == "linux"
}

// setupPlatformGate is the single platform decision point for SetupWithSources.
// It runs after config parsing/validation and before Engine/Open; on non-Linux
// it returns a D55 config_unsupported disable result so cloudflared continues
// in passthrough without touching statfs or the store.
func setupPlatformGate(goos string, log zerolog.Logger, sources string) (SetupResult, bool) {
	if cachePlatformSupported(goos) {
		return SetupResult{}, false
	}
	logCacheUnsupported(log, FeaturePlatformUnsupported, sources)
	return SetupResult{
		Disabled:  DisabledConfigUnsupported,
		Requested: true,
		Config:    DefaultConfig(),
	}, true
}
