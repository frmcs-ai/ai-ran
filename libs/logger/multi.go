// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package logger

import (
	"context"
	"log/slog"
)

// MultiHandler returns a slog.Handler that fans every record out
// to each of the inner handlers. Used to tee logs to both stderr
// (text/JSON) AND a dashboard ring buffer at the same time.
//
// Enabled returns true if any inner handler is enabled — so
// a record reaches Handle even when only one sink wants it; each
// handler's own Enabled check filters at its leaf.
func MultiHandler(handlers ...slog.Handler) slog.Handler {
	if len(handlers) == 0 {
		return discardHandler{}
	}
	if len(handlers) == 1 {
		return handlers[0]
	}
	hs := make([]slog.Handler, 0, len(handlers))
	for _, h := range handlers {
		if h != nil {
			hs = append(hs, h)
		}
	}
	return &multiHandler{inner: hs}
}

type multiHandler struct{ inner []slog.Handler }

func (m *multiHandler) Enabled(ctx context.Context, lvl slog.Level) bool {
	for _, h := range m.inner {
		if h.Enabled(ctx, lvl) {
			return true
		}
	}
	return false
}

func (m *multiHandler) Handle(ctx context.Context, r slog.Record) error {
	for _, h := range m.inner {
		if h.Enabled(ctx, r.Level) {
			_ = h.Handle(ctx, r.Clone())
		}
	}
	return nil
}

func (m *multiHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	out := make([]slog.Handler, len(m.inner))
	for i, h := range m.inner {
		out[i] = h.WithAttrs(attrs)
	}
	return &multiHandler{inner: out}
}

func (m *multiHandler) WithGroup(name string) slog.Handler {
	out := make([]slog.Handler, len(m.inner))
	for i, h := range m.inner {
		out[i] = h.WithGroup(name)
	}
	return &multiHandler{inner: out}
}
