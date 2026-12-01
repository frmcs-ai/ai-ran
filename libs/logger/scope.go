// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package logger

import (
	"context"
	"log/slog"
)

// WithScope adds a caller-owned, payload-safe runtime description to every
// message, including the message retained by the SMO live tail. describe must
// return only identities/endpoints, never configuration or packet dumps. It is
// evaluated at emission time so a reconnect does not retain the previous peer.
// Structured entity fields and hierarchical module controls remain on parent.
func WithScope(parent Logger, describe func() string) Logger {
	return &scopedLogger{parent: parent, describe: describe}
}

type scopedLogger struct {
	parent   Logger
	describe func() string
}

func (s *slogAdapter) Enabled(level slog.Level) bool {
	return s.l.Enabled(context.Background(), level)
}

func (s *scopedLogger) Enabled(level slog.Level) bool {
	if gate, ok := s.parent.(interface{ Enabled(slog.Level) bool }); ok {
		return gate.Enabled(level)
	}
	// Non-slog test/integration loggers own their own emission gate.
	return true
}

func (s *scopedLogger) emit(level slog.Level, f string, a ...any) {
	if !s.Enabled(level) {
		return
	}
	args := append([]any{s.describe()}, a...)
	switch level {
	case slog.LevelDebug:
		s.parent.Debugf("%s | "+f, args...)
	case slog.LevelInfo:
		s.parent.Infof("%s | "+f, args...)
	case slog.LevelWarn:
		s.parent.Warnf("%s | "+f, args...)
	case slog.LevelError:
		s.parent.Errorf("%s | "+f, args...)
	}
}
func (s *scopedLogger) Debugf(f string, a ...any) { s.emit(slog.LevelDebug, f, a...) }
func (s *scopedLogger) Infof(f string, a ...any)  { s.emit(slog.LevelInfo, f, a...) }
func (s *scopedLogger) Warnf(f string, a ...any)  { s.emit(slog.LevelWarn, f, a...) }
func (s *scopedLogger) Errorf(f string, a ...any) { s.emit(slog.LevelError, f, a...) }
func (s *scopedLogger) With(kv ...any) Logger {
	return WithScope(s.parent.With(kv...), s.describe)
}
