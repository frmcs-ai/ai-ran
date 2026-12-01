// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package logger

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
)

// Per-module log level filtering.
//
// 3GPP / O-RAN signalling is chatty — F1AP at INFO drowns out
// every other subsystem in a busy cell. Operators tune noise per
// protocol through the component's log_module_levels map.
//
// Modules without an override fall back to the global level.
// Module names are matched case-insensitively.
//
// Per-module gating is done in a slog.Handler wrapper so the
// runtime cost is one map lookup per record (no allocations).

// ModuleLevels parses an "f1ap=debug,ngap=warn" style string
// into the map shape Config expects.
func ParseModuleLevels(spec string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		eq := strings.IndexByte(part, '=')
		if eq <= 0 {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(part[:eq]))
		lvl := strings.TrimSpace(part[eq+1:])
		if name == "" || lvl == "" {
			continue
		}
		out[name] = lvl
	}
	return out
}

// moduleHandler is the slog.Handler that consults per-module
// levels before delegating. The module name attached via
// .With("module", name) is captured at WithAttrs time and stored
// on the handler — slog records don't otherwise expose
// handler-attached attrs to downstream handlers.
type moduleHandler struct {
	inner   slog.Handler
	runtime *Runtime
	// module is the captured "module" attribute from a parent
	// With() chain. Empty when the logger isn't module-tagged.
	module string
}

// configuredModuleLevel resolves an exact hierarchical module first, then
// walks its parents. Thus a configured `rrc: DEBUG` policy controls
// `rrc.ccch`, `rrc.dcch`, and `rrc.fsm` unless one is explicitly overridden.
func configuredModuleLevel(levels map[string]slog.Level, module string) (slog.Level, bool) {
	for candidate := strings.ToLower(module); candidate != ""; {
		if level, ok := levels[candidate]; ok {
			return level, true
		}
		cut := strings.LastIndexByte(candidate, '.')
		if cut < 0 {
			break
		}
		candidate = candidate[:cut]
	}
	return 0, false
}

// Enabled returns true when the record's level is at or above
// either the module-specific level (if this handler is tagged
// with a module) or the global level otherwise.
func (h *moduleHandler) Enabled(ctx context.Context, lvl slog.Level) bool {
	want := h.runtime.threshold(h.module)
	if lvl < want {
		return false
	}
	return h.inner.Enabled(ctx, lvl)
}

// Handle filters by module + level (Enabled already did the
// cheap gate; we re-check here in case Enabled was bypassed) then
// delegates. Also scans record-level attrs for a per-call
// module= override which is rare but supported.
func (h *moduleHandler) Handle(ctx context.Context, r slog.Record) error {
	module := h.module
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "module" {
			module = strings.ToLower(a.Value.String())
			return false
		}
		return true
	})
	want := h.runtime.threshold(module)
	if r.Level < want {
		return nil
	}
	return h.inner.Handle(ctx, r)
}

// WithAttrs captures the "module" attribute if present so the
// per-module level can be looked up at Enabled / Handle time
// without re-scanning record attrs every call.
func (h *moduleHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	module := h.module
	for _, a := range attrs {
		if a.Key == "module" {
			module = strings.ToLower(a.Value.String())
			break
		}
	}
	if module != h.module {
		h.runtime.register(module)
	}
	return &moduleHandler{
		inner:   h.inner.WithAttrs(attrs),
		runtime: h.runtime,
		module:  module,
	}
}

func (h *moduleHandler) WithGroup(name string) slog.Handler {
	return &moduleHandler{
		inner:   h.inner.WithGroup(name),
		runtime: h.runtime,
		module:  h.module,
	}
}

// buildModuleLevels validates explicit per-module policy.
func buildModuleLevels(cfgMap map[string]string) (map[string]slog.Level, error) {
	out := map[string]slog.Level{}
	for k, v := range cfgMap {
		name := strings.ToLower(strings.TrimSpace(k))
		if name == "" {
			return nil, fmt.Errorf("logger: module level contains an empty module name")
		}
		level, err := parseLevel(v)
		if err != nil {
			return nil, fmt.Errorf("logger: module %q: %w", name, err)
		}
		out[name] = level
	}
	return out, nil
}

// Module returns a child logger annotated with module=name. The
// returned logger's records are gated by the module-specific
// level (if configured) instead of the global level. Calls
// without a configured module-level fall back to the global.
//
// Use this once per subsystem (e.g. in the package's New() /
// init wiring) and pass the result down. Repeated With("module",
// X) calls work too but Module() makes the intent explicit.
func Module(parent Logger, name string) Logger {
	if name == "" {
		return parent
	}
	module := strings.ToLower(strings.TrimSpace(name))
	layer := module
	if cut := strings.IndexByte(layer, '.'); cut >= 0 {
		layer = layer[:cut]
	}
	return parent.With(AttrLayer, layer, "module", module)
}

// ---- Test seam: expose the handler chain so external tests
// (logger_test.go) can inspect the per-module gating. Production
// code never calls these.

// loggerLevelsMu protects the once-set levels map for tests that
// construct multiple New() instances in parallel.
var loggerLevelsMu sync.Mutex
