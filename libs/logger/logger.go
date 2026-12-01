// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package logger is the shared structured-logging facade for the
// mmt-studio-gnb stack. Every component (ODU, OCU-CP/UP, RIC, SMO)
// constructs one Logger at startup and threads it through its
// subsystems. The interface matches the printf-style shape every
// subsystem already expects (Infof / Warnf / Errorf / Debugf), so it
// drops in without rewriting call sites.
//
// Two explicitly configured output formats are supported: "text" and
// "json". Component identity, level, format, module overrides, and file
// policy are supplied by Config; the logger does not read environment
// variables or manufacture operational defaults.
package logger

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
)

// Logger is the printf-style facade used everywhere in the codebase.
// Subsystems accept this minimal contract and don't depend on slog
// directly; that keeps swaps to other backends (zap, zerolog) cheap.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
	Debugf(format string, args ...any)
	// With returns a child logger annotated with the supplied key/value
	// pairs. Used to attach per-subsystem context (e.g. "module=f1ap").
	With(kv ...any) Logger
}

// Config drives New(). Required operational values are validated.
type Config struct {
	// Service is the component identity emitted on every record.
	Service string
	// Level — "DEBUG" / "INFO" / "WARN" / "ERROR" / "OFF".
	Level string
	// Format is "text" or "json".
	Format string
	// Out is the writer to log to. Defaults to os.Stderr.
	Out io.Writer
	// ModuleLevels — per-module log-level overrides keyed by the
	// module name attached via logger.Module(parent, name) or
	// .With("module", name). Names matched case-insensitively.
	// Records without a "module" attribute fall back to Level.
	//
	// Example: {"f1ap":"WARN", "ngap":"DEBUG", "pdcp":"ERROR"}
	//
	ModuleLevels map[string]string
	// ExtraHandlers are slog.Handlers that receive every record
	// in parallel with the primary stderr text/JSON handler. Use
	// for capturing logs to a dashboard ring buffer, sending to
	// an audit trail, or fanning to a remote sink. Records pass
	// through the module-level gate first; only enabled records
	// reach the extra handlers.
	ExtraHandlers []slog.Handler
	// FileLog enables a per-binary rotating log file (e.g.
	// /var/log/gnb/ocu-cp/ocu-cp.log). Records fan to the file
	// alongside stderr + extra handlers. Empty Path disables.
	FileLog FileLogConfig
}

// New constructs a Logger from explicit Config. When the
// returned LoggerWithSink shape is needed (to expose Clear /
// Path / Size to a dashboard), use NewWithFile().
func New(cfg Config) Logger {
	l, _, err := NewWithFile(cfg)
	if err != nil {
		panic(err)
	}
	return l
}

// NewWithFile is the variant that also returns the FileSink so
// the caller can expose Clear() + Path() + Size() to a dashboard.
// Returns a nil sink when FileLog.Path is empty.
func NewWithFile(cfg Config) (Logger, *FileSink, error) {
	if cfg.Out == nil {
		cfg.Out = os.Stderr
	}
	if strings.TrimSpace(cfg.Service) == "" {
		return nil, nil, fmt.Errorf("logger: service is required")
	}
	_, err := parseLevel(cfg.Level)
	if err != nil {
		return nil, nil, err
	}
	format := strings.ToLower(strings.TrimSpace(cfg.Format))
	if format != "text" && format != "json" {
		return nil, nil, fmt.Errorf("logger: format must be text or json")
	}
	// Inner handler's floor is the most permissive level we'll
	// ever emit at — slog.Level{Debug} so per-module DEBUG
	// overrides aren't suppressed by the inner gate. The real
	// global+module gating happens in moduleHandler.Handle.
	opts := &slog.HandlerOptions{Level: slog.LevelDebug}
	var h slog.Handler
	if format == "json" {
		h = slog.NewJSONHandler(cfg.Out, opts)
	} else {
		h = slog.NewTextHandler(cfg.Out, opts)
	}
	// Open the rotating file sink if configured. A nil sink + nil
	// err means "no file logging" — both arms below tolerate it.
	if cfg.FileLog.Path != "" && (cfg.FileLog.MaxBytes <= 0 || cfg.FileLog.MaxBackups == 0 || cfg.FileLog.MaxBackups < -1) {
		return nil, nil, fmt.Errorf("logger: configured file sink requires max_bytes > 0 and max_backups > 0 or -1")
	}
	fileSink, err := openFileSink(cfg.FileLog)
	if err != nil {
		return nil, nil, fmt.Errorf("logger: configured file sink: %w", err)
	}
	// Fan to extra handlers (e.g. dashboard ring buffer + file)
	// before the module gate so they see only records that
	// would have been emitted anyway.
	extras := append([]slog.Handler{}, cfg.ExtraHandlers...)
	if fileSink != nil {
		var fileH slog.Handler
		if cfg.FileLog.JSON || format == "json" {
			fileH = slog.NewJSONHandler(fileSink, opts)
		} else {
			fileH = slog.NewTextHandler(fileSink, opts)
		}
		extras = append(extras, fileH)
	}
	if len(extras) > 0 {
		all := append([]slog.Handler{h}, extras...)
		h = MultiHandler(all...)
	}
	// Wrap with the module-aware handler. Always — when no
	// module levels are configured, the wrapper just gates on
	// the global level (cheap, no allocations, no behaviour
	// change vs the pre-wrap path).
	runtime, err := NewRuntime(Policy{Level: cfg.Level, Modules: cfg.ModuleLevels}, nil, nil)
	if err != nil {
		if fileSink != nil {
			_ = fileSink.Close()
		}
		return nil, nil, err
	}
	accepted := slog.New(h).With("service", cfg.Service, AttrLayer, "runtime", "module", "runtime")
	h = &moduleHandler{inner: h, runtime: runtime}
	// Every record has an explicit module. Subsystems replace "runtime" with
	// their code-owned module taxonomy through Module/With; unclassified
	// records do not leak into the observability contract with an empty module.
	logger := slog.New(h).With("service", cfg.Service, AttrLayer, "runtime", "module", "runtime")
	return &slogAdapter{l: logger, runtime: runtime, accepted: accepted}, fileSink, nil
}

// Discard returns a Logger that silently drops every message. Useful
// for tests where logging output is noise.
func Discard() Logger { return &slogAdapter{l: slog.New(discardHandler{})} }

type slogAdapter struct {
	l        *slog.Logger
	runtime  *Runtime
	accepted *slog.Logger
}

func (s *slogAdapter) Infof(format string, args ...any) {
	if s.l.Enabled(context.Background(), slog.LevelInfo) {
		s.l.Info(fmt.Sprintf(format, args...))
	}
}
func (s *slogAdapter) Warnf(format string, args ...any) {
	if s.l.Enabled(context.Background(), slog.LevelWarn) {
		s.l.Warn(fmt.Sprintf(format, args...))
	}
}
func (s *slogAdapter) Errorf(format string, args ...any) {
	if s.l.Enabled(context.Background(), slog.LevelError) {
		s.l.Error(fmt.Sprintf(format, args...))
	}
}
func (s *slogAdapter) Debugf(format string, args ...any) {
	if s.l.Enabled(context.Background(), slog.LevelDebug) {
		s.l.Debug(fmt.Sprintf(format, args...))
	}
}
func (s *slogAdapter) With(kv ...any) Logger {
	var accepted *slog.Logger
	if s.accepted != nil {
		accepted = s.accepted.With(kv...)
	}
	return &slogAdapter{l: s.l.With(kv...), runtime: s.runtime, accepted: accepted}
}

func parseLevel(name string) (slog.Level, error) {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "DEBUG":
		return slog.LevelDebug, nil
	case "INFO":
		return slog.LevelInfo, nil
	case "WARN", "WARNING":
		return slog.LevelWarn, nil
	case "ERROR":
		return slog.LevelError, nil
	case "OFF":
		// slog has no OFF constant. A threshold above every standard record
		// level makes the existing handler gate suppress all records without
		// adding a second, hidden enable flag.
		return slog.Level(100), nil
	default:
		return 0, fmt.Errorf("logger: level %q must be DEBUG, INFO, WARN, WARNING, ERROR, or OFF", name)
	}
}

// discardHandler implements slog.Handler with no-ops for Discard().
type discardHandler struct{}

func (discardHandler) Enabled(context.Context, slog.Level) bool  { return false }
func (discardHandler) Handle(context.Context, slog.Record) error { return nil }
func (discardHandler) WithAttrs(attrs []slog.Attr) slog.Handler  { return discardHandler{} }
func (discardHandler) WithGroup(name string) slog.Handler        { return discardHandler{} }
