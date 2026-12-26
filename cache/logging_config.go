package cache

// CFG-010: independent cache logging (level / output / file / format).
//
// The engine logger is derived from the injected cloudflared logger per the
// resolved LoggingConfig. Inheritance keeps the injected logger untouched
// except for an optional level threshold; explicit outputs build a standalone
// zerolog logger. Every failure degrades to the inherited logger with one
// static WARN and never disables the cache or the tunnel (D55).
//
// Two cloudflared facts shape the semantics (docs/review/log-sites-config-design.md §1):
//   - cloudflared filters log events at the writer level (resilientMultiWriter),
//     so a debug-level cache sub-logger on the inherited output is silently
//     filtered when cloudflared runs at info; this combination emits a WARN.
//   - the injected logger's writer is unexported, so an inherited stream
//     cannot be reformatted; an explicit format therefore requires an
//     explicit output (CFG-010 validation error).

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rs/zerolog"
)

// LoggingLevel is the cache logging level selector.
type LoggingLevel string

const (
	LogLevelInherit LoggingLevel = "inherit"
	LogLevelDebug   LoggingLevel = "debug"
	LogLevelInfo    LoggingLevel = "info"
	LogLevelWarn    LoggingLevel = "warn"
	LogLevelError   LoggingLevel = "error"
)

// LoggingOutput is the cache log destination selector.
type LoggingOutput string

const (
	LogOutputInherit LoggingOutput = "inherit"
	LogOutputStdout  LoggingOutput = "stdout"
	LogOutputStderr  LoggingOutput = "stderr"
	LogOutputFile    LoggingOutput = "file"
)

// LoggingFormat is the cache log format selector.
type LoggingFormat string

const (
	LogFormatInherit LoggingFormat = "inherit"
	LogFormatText    LoggingFormat = "text"
	LogFormatJSON    LoggingFormat = "json"
)

// LoggingConfig controls the engine logger. Set markers record explicit user
// settings (D55/PD-07 style) so layer merges keep per-field independence.
type LoggingConfig struct {
	Level  LoggingLevel
	Output LoggingOutput
	File   string
	Format LoggingFormat

	LevelSet  bool
	OutputSet bool
	FileSet   bool
	FormatSet bool
}

// normalized returns the config with unset (empty) selectors treated as
// inherit. Partial struct literals leave zero values; they must behave
// exactly like inherit everywhere.
func (lc LoggingConfig) normalized() LoggingConfig {
	out := lc
	if out.Level == "" {
		out.Level = LogLevelInherit
	}
	if out.Output == "" {
		out.Output = LogOutputInherit
	}
	if out.Format == "" {
		out.Format = LogFormatInherit
	}
	return out
}

// validateLogging returns the CFG-010 validation errors for one logging
// config. Value forms are checked here so YAML (which passes strings through
// like Durability) and env (which lowercases like TUNNEL_CACHE_DURABILITY)
// share one strict gate.
func validateLogging(config LoggingConfig) []string {
	lc := config.normalized()
	var errs []string
	switch lc.Level {
	case LogLevelInherit, LogLevelDebug, LogLevelInfo, LogLevelWarn, LogLevelError:
	default:
		errs = append(errs, fmt.Sprintf("CFG-010: logging.level %q not allowed (want inherit|debug|info|warn|error)", string(lc.Level)))
	}
	switch lc.Output {
	case LogOutputInherit, LogOutputStdout, LogOutputStderr, LogOutputFile:
	default:
		errs = append(errs, fmt.Sprintf("CFG-010: logging.output %q not allowed (want inherit|stdout|stderr|file)", string(lc.Output)))
	}
	switch lc.Format {
	case LogFormatInherit, LogFormatText, LogFormatJSON:
	default:
		errs = append(errs, fmt.Sprintf("CFG-010: logging.format %q not allowed (want inherit|text|json)", string(lc.Format)))
	}
	if lc.Output == LogOutputFile && strings.TrimSpace(lc.File) == "" {
		errs = append(errs, "CFG-010: logging.output=file requires logging.file")
	}
	if strings.TrimSpace(lc.File) != "" && lc.Output != LogOutputFile {
		errs = append(errs, "CFG-010: logging.file is set but logging.output is not file")
	}
	if (lc.Format == LogFormatText || lc.Format == LogFormatJSON) && lc.Output == LogOutputInherit {
		errs = append(errs, fmt.Sprintf("CFG-010: logging.format %q requires an explicit output (file|stdout|stderr)", string(lc.Format)))
	}
	return errs
}

// resolveEngineLogger derives the engine logger from the injected cloudflared
// logger. It never fails: an unusable file output falls back to the inherited
// logger after one static WARN. The returned closer is non-nil only when a log
// file was opened; the caller must close it on engine shutdown.
func resolveEngineLogger(cfg Config, injected zerolog.Logger) (zerolog.Logger, io.Closer) {
	lc := cfg.Logging.normalized()
	if lc.Output == LogOutputInherit {
		log := injected
		switch lc.Level {
		case LogLevelDebug:
			log = log.Level(zerolog.DebugLevel)
		case LogLevelInfo:
			log = log.Level(zerolog.InfoLevel)
		case LogLevelWarn:
			log = log.Level(zerolog.WarnLevel)
		case LogLevelError:
			log = log.Level(zerolog.ErrorLevel)
		}
		log = log.With().Str("component", "cache").Logger()
		if lc.Level == LogLevelDebug {
			// cloudflared filters at the writer level, so debug events on the
			// inherited output are dropped while cloudflared runs at info. The
			// operator asked for debug visibility; tell them why it is missing.
			log.Warn().Msg("cache logging level debug with inherited output: events below cloudflared's log level are filtered by the inherited writer; set cache.logging.output for reliable debug logging")
		}
		return log, nil
	}

	writer, closer, ok := openLoggingWriter(lc, injected)
	if !ok {
		return injected.With().Str("component", "cache").Logger(), nil
	}
	// A standalone stream needs its own threshold: default info (no log storm),
	// default JSON (machine-manageable, matches the structured logging rules).
	level := zerolog.InfoLevel
	switch lc.Level {
	case LogLevelDebug:
		level = zerolog.DebugLevel
	case LogLevelInfo:
		level = zerolog.InfoLevel
	case LogLevelWarn:
		level = zerolog.WarnLevel
	case LogLevelError:
		level = zerolog.ErrorLevel
	}
	var base zerolog.Logger
	if lc.Format == LogFormatText {
		base = zerolog.New(zerolog.ConsoleWriter{Out: writer, NoColor: true, TimeFormat: time.RFC3339})
	} else {
		base = zerolog.New(writer)
	}
	return base.With().Timestamp().Str("component", "cache").Logger().Level(level), closer
}

// openLoggingWriter resolves the writer for an explicit output. File failures
// degrade with one static WARN (no path) and report ok=false.
func openLoggingWriter(lc LoggingConfig, injected zerolog.Logger) (io.Writer, io.Closer, bool) {
	switch lc.Output {
	case LogOutputStdout:
		return os.Stdout, nil, true
	case LogOutputStderr:
		return os.Stderr, nil, true
	case LogOutputFile:
		f, err := openLogFile(lc.File)
		if err != nil {
			fallback := injected.With().Str("component", "cache").Logger()
			fallback.Warn().Msg("cache file logging unavailable, using inherited output")
			return nil, nil, false
		}
		return f, f, true
	default:
		return os.Stderr, nil, true
	}
}

// openLogFile creates or appends the cache log file with cloudflared-compatible
// semantics: parent directories are created 0o750, the file is opened
// O_CREATE|O_APPEND|O_WRONLY 0o640, and symlinks are not specially rejected
// (logrotate copytruncate stays compatible; a log output is written, not
// trusted as config input).
func openLogFile(path string) (*os.File, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return nil, fmt.Errorf("empty log file path")
	}
	if dir := filepath.Dir(trimmed); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, err
		}
	}
	return os.OpenFile(trimmed, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
}
