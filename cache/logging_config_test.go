package cache

// CFG-010 logging config: parsing, layer priority, validation and engine
// logger resolution. Canary coverage for every output channel lives in
// logging_canary_test.go.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func TestLoggingDefaultsInherit(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Logging.Level != LogLevelInherit || cfg.Logging.Output != LogOutputInherit || cfg.Logging.Format != LogFormatInherit || cfg.Logging.File != "" {
		t.Fatalf("logging defaults = %+v", cfg.Logging)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default logging must validate: %v", err)
	}
	var buf bytes.Buffer
	log, closer := resolveEngineLogger(cfg, zerolog.New(&buf).Level(zerolog.DebugLevel))
	if closer != nil {
		t.Fatal("inherit must not open a log file")
	}
	log.Debug().Msg("cfg010-inherit-debug")
	if !strings.Contains(buf.String(), "cfg010-inherit-debug") {
		t.Fatalf("inherit must keep the injected writer: %s", buf.String())
	}
	if !strings.Contains(buf.String(), `"component":"cache"`) {
		t.Fatalf("engine logger must be component-tagged: %s", buf.String())
	}
}

func TestLoggingValidateRules(t *testing.T) {
	cases := []struct {
		name  string
		lc    LoggingConfig
		field string
	}{
		{"bad level", LoggingConfig{Level: "loud"}, "logging.level"},
		{"bad output", LoggingConfig{Output: "syslog"}, "logging.output"},
		{"bad format", LoggingConfig{Format: "xml"}, "logging.format"},
		{"file output without path", LoggingConfig{Output: LogOutputFile}, "logging.file"},
		{"file set without file output", LoggingConfig{Output: LogOutputStdout, File: "/tmp/a.log"}, "logging.file"},
		{"explicit format with inherited output", LoggingConfig{Format: LogFormatJSON}, "logging.format"},
		{"text format with inherited output", LoggingConfig{Format: LogFormatText}, "logging.format"},
	}
	for _, tc := range cases {
		cfg := DefaultConfig()
		cfg.Logging = tc.lc
		err := cfg.Validate()
		if err == nil {
			t.Fatalf("%s: expected validation error", tc.name)
		}
		if !strings.Contains(err.Error(), "CFG-010") {
			t.Fatalf("%s: error must carry CFG-010: %v", tc.name, err)
		}
		if field := configErrorField(err); field != tc.field {
			t.Fatalf("%s: field=%q want %q (err=%v)", tc.name, field, tc.field, err)
		}
	}
	// Valid combinations must not produce CFG-010 errors on a disabled config.
	for _, lc := range []LoggingConfig{
		{Level: LogLevelDebug, Output: LogOutputFile, File: "/tmp/x.log", Format: LogFormatJSON},
		{Level: LogLevelWarn},
		{Output: LogOutputStderr},
		{Output: LogOutputFile, File: "/tmp/x.log", Format: LogFormatText},
	} {
		cfg := DefaultConfig()
		cfg.Logging = lc
		if err := cfg.Validate(); err != nil {
			t.Fatalf("valid logging %+v rejected: %v", lc, err)
		}
	}
}

func TestLoggingClassifiedConfigInvalid(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Logging = LoggingConfig{Level: "loud"}
	err := cfg.Validate()
	reason, ok := ClassifyConfigError(err)
	if !ok || reason != DisabledConfigInvalid {
		t.Fatalf("classify = %q ok=%v", reason, ok)
	}
}

func TestLoggingYAMLLayerParses(t *testing.T) {
	data := []byte("cache:\n  logging:\n    level: debug\n    output: file\n    file: /var/log/cc/cache.log\n    format: json\n")
	layer, err := ParseStandaloneFileLayer(data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !layer.Logging.Level.Set || layer.Logging.Level.Value != LogLevelDebug {
		t.Fatalf("level = %+v", layer.Logging.Level)
	}
	if !layer.Logging.Output.Set || layer.Logging.Output.Value != LogOutputFile {
		t.Fatalf("output = %+v", layer.Logging.Output)
	}
	if !layer.Logging.File.Set || layer.Logging.File.Value != "/var/log/cc/cache.log" {
		t.Fatalf("file = %+v", layer.Logging.File)
	}
	if !layer.Logging.Format.Set || layer.Logging.Format.Value != LogFormatJSON {
		t.Fatalf("format = %+v", layer.Logging.Format)
	}
	if _, err := ParseStandaloneFileLayer([]byte("cache:\n  logging:\n    lvl: debug\n")); err == nil {
		t.Fatal("unknown logging key must be rejected")
	}
	if _, err := ParseStandaloneFileLayer([]byte("cache:\n  logging:\n    Level: debug\n")); err == nil {
		t.Fatal("non-canonical key case must be rejected")
	}
	if _, err := ParseStandaloneFileLayer([]byte("cache:\n  logging:\n    level:\n")); err == nil {
		t.Fatal("null logging value must be rejected")
	}
}

func TestLoggingEnvLayerPerField(t *testing.T) {
	env := map[string]string{"CLOUDFLARED_CACHE_LOG_LEVEL": "DEBUG"}
	layer, _, err := FromEnvLayer(envMap(env))
	if err != nil {
		t.Fatalf("env layer: %v", err)
	}
	if !layer.Logging.Level.Set || layer.Logging.Level.Value != LogLevelDebug {
		t.Fatalf("level = %+v (want lowercased debug)", layer.Logging.Level)
	}
	if layer.Logging.Output.Set || layer.Logging.File.Set || layer.Logging.Format.Set {
		t.Fatalf("unset fields must stay unset: %+v", layer.Logging)
	}

	// Whitespace-only values are unset; file keeps its trimmed value.
	env = map[string]string{
		"CLOUDFLARED_CACHE_LOG_LEVEL":  "  ",
		"CLOUDFLARED_CACHE_LOG_OUTPUT": "stderr",
		"CLOUDFLARED_CACHE_LOG_FILE":   "/tmp/cc.log",
	}
	layer, _, err = FromEnvLayer(envMap(env))
	if err != nil {
		t.Fatalf("env layer: %v", err)
	}
	if layer.Logging.Level.Set {
		t.Fatal("whitespace-only value must be unset")
	}
	if !layer.Logging.Output.Set || layer.Logging.Output.Value != LogOutputStderr {
		t.Fatalf("output = %+v", layer.Logging.Output)
	}
	if !layer.Logging.File.Set || layer.Logging.File.Value != "/tmp/cc.log" {
		t.Fatalf("file = %+v", layer.Logging.File)
	}
}

func TestLoggingEnvOverridesYAMLPerField(t *testing.T) {
	main, err := ParseStandaloneFileLayer([]byte(
		"cache:\n  logging:\n    level: info\n    output: file\n    file: /tmp/a.log\n    format: json\n"))
	if err != nil {
		t.Fatalf("yaml: %v", err)
	}
	env, _, err := FromEnvLayer(envMap(map[string]string{"CLOUDFLARED_CACHE_LOG_LEVEL": "warn"}))
	if err != nil {
		t.Fatalf("env: %v", err)
	}
	cfg := DefaultConfig()
	if err := applyLayer(&cfg, main); err != nil {
		t.Fatalf("apply main: %v", err)
	}
	if err := applyLayer(&cfg, env); err != nil {
		t.Fatalf("apply env: %v", err)
	}
	if cfg.Logging.Level != LogLevelWarn {
		t.Fatalf("env must override its own field: level=%q", cfg.Logging.Level)
	}
	if cfg.Logging.Output != LogOutputFile || cfg.Logging.File != "/tmp/a.log" || cfg.Logging.Format != LogFormatJSON {
		t.Fatalf("env must not touch other fields: %+v", cfg.Logging)
	}
	if !cfg.Logging.LevelSet || !cfg.Logging.OutputSet || !cfg.Logging.FileSet || !cfg.Logging.FormatSet {
		t.Fatalf("explicit-setting markers: %+v", cfg.Logging)
	}
}

func TestLogVarsAreNotRequestSource(t *testing.T) {
	getenv := envMap(map[string]string{"CLOUDFLARED_CACHE_LOG_LEVEL": "debug"})
	if Requested(getenv) {
		t.Fatal("logging overlay alone must not request the cache")
	}
	if hasCacheEnvSource(getenv) || hasNonEnabledCacheEnvSetting(getenv) {
		t.Fatal("logging overlay must not count as a cache env source")
	}
}

func TestResolveEngineLoggerInheritLevelRaise(t *testing.T) {
	var buf bytes.Buffer
	injected := zerolog.New(&buf).Level(zerolog.DebugLevel)
	cfg := DefaultConfig()
	cfg.Logging = LoggingConfig{Level: LogLevelWarn}
	log, closer := resolveEngineLogger(cfg, injected)
	if closer != nil {
		t.Fatal("inherit must not open files")
	}
	log.Debug().Msg("cfg010-suppressed")
	log.Warn().Msg("cfg010-passed")
	out := buf.String()
	if strings.Contains(out, "cfg010-suppressed") {
		t.Fatalf("warn level must suppress debug: %s", out)
	}
	if !strings.Contains(out, "cfg010-passed") {
		t.Fatalf("warn event missing: %s", out)
	}
}

func TestResolveEngineLoggerDebugInheritWarnsOnce(t *testing.T) {
	var buf bytes.Buffer
	injected := zerolog.New(&buf).Level(zerolog.DebugLevel)
	cfg := DefaultConfig()
	cfg.Logging = LoggingConfig{Level: LogLevelDebug}
	_, _ = resolveEngineLogger(cfg, injected)
	if !strings.Contains(buf.String(), "filtered by the inherited writer") {
		t.Fatalf("static warn missing: %s", buf.String())
	}
	buf.Reset()
	_, _ = resolveEngineLogger(cfg, injected)
	if strings.Count(buf.String(), "filtered by the inherited writer") != 1 {
		t.Fatalf("second construction must warn exactly once again: %s", buf.String())
	}
}

func TestResolveEngineLoggerFileOutputJSON(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	path := filepath.Join(t.TempDir(), "sub", "cache.log")
	cfg := DefaultConfig()
	cfg.Logging = LoggingConfig{Level: LogLevelDebug, Output: LogOutputFile, File: path, Format: LogFormatJSON}
	var injected bytes.Buffer
	log, closer := resolveEngineLogger(cfg, zerolog.New(&injected))
	if closer == nil {
		t.Fatal("file output must return a closer")
	}
	log.Info().Msg("cfg010-file-line")
	if err := closer.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if !strings.Contains(string(data), "cfg010-file-line") {
		t.Fatalf("file log missing event: %s", data)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var evt map[string]any
		if err := json.Unmarshal([]byte(line), &evt); err != nil {
			t.Fatalf("json format must emit one JSON object per line: %q: %v", line, err)
		}
		if evt["component"] != "cache" {
			t.Fatalf("file log must carry the cache component: %s", line)
		}
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("log file mode = %v err=%v", info.Mode().Perm(), err)
	}
}

func TestResolveEngineLoggerFileFallback(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.Logging = LoggingConfig{Output: LogOutputFile, File: filepath.Join(blocker, "cache.log")}
	var injected bytes.Buffer
	log, closer := resolveEngineLogger(cfg, zerolog.New(&injected).Level(zerolog.DebugLevel))
	if closer != nil {
		t.Fatal("failed file init must not return a closer")
	}
	log.Debug().Msg("cfg010-fallback-line")
	out := injected.String()
	if !strings.Contains(out, "cache file logging unavailable") {
		t.Fatalf("static fallback warn missing: %s", out)
	}
	if strings.Contains(out, "blocker") || strings.Contains(out, "cache.log") {
		t.Fatalf("fallback warn leaked the path: %s", out)
	}
	if !strings.Contains(out, "cfg010-fallback-line") {
		t.Fatalf("fallback must keep logging through the injected logger: %s", out)
	}
}

func TestResolveEngineLoggerFormatText(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	path := filepath.Join(t.TempDir(), "cache.log")
	cfg := DefaultConfig()
	cfg.Logging = LoggingConfig{Level: LogLevelDebug, Output: LogOutputFile, File: path, Format: LogFormatText}
	log, closer := resolveEngineLogger(cfg, zerolog.New(&bytes.Buffer{}))
	defer func() { _ = closer.Close() }()
	log.Info().Msg("cfg010-text-line")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	out := string(data)
	if !strings.Contains(out, "cfg010-text-line") || !strings.Contains(out, "INF") {
		t.Fatalf("text format missing markers: %s", out)
	}
	if strings.Contains(out, `"level":"info"`) {
		t.Fatalf("text format must not emit JSON: %s", out)
	}
}

func TestEngineCloseClosesLogFile(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	path := filepath.Join(t.TempDir(), "cache.log")
	cfg := d55EnabledConfig(t.TempDir())
	cfg.Logging = LoggingConfig{Level: LogLevelDebug, Output: LogOutputFile, File: path, Format: LogFormatJSON}
	eng, err := New(cfg, zerolog.New(&bytes.Buffer{}).Level(zerolog.DebugLevel))
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	f, ok := eng.logCloser.(*os.File)
	if !ok {
		t.Fatalf("logCloser = %T", eng.logCloser)
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := f.Stat(); err == nil {
		t.Fatal("engine close must close the log file")
	} else if !errors.Is(err, os.ErrClosed) {
		t.Fatalf("unexpected stat error: %v", err)
	}
}
