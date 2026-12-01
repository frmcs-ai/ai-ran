// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package logger

import (
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// Policy is a source emission policy, not a query/display filter. The closest
// module override wins; OFF at the component level also disables overrides.
type Policy struct {
	Level   string            `json:"level"`
	Modules map[string]string `json:"modules"`
}

type compiledPolicy struct {
	global slog.Level
	levels map[string]slog.Level
	policy Policy
}

// Runtime is shared by every child logger. Immutable snapshots make updates
// race-free without locking the packet/record emission path.
type Runtime struct {
	current atomic.Pointer[compiledPolicy]
	mu      sync.Mutex
	modules map[string]struct{}
	publish func(Policy) error
}

func NewRuntime(policy Policy, modules []string, publish func(Policy) error) (*Runtime, error) {
	r := &Runtime{modules: map[string]struct{}{}, publish: publish}
	p, err := compilePolicy(policy)
	if err != nil {
		return nil, err
	}
	r.current.Store(p)
	for name := range p.policy.Modules {
		r.register(name)
	}
	for _, name := range modules {
		r.register(name)
	}
	return r, nil
}

func compilePolicy(p Policy) (*compiledPolicy, error) {
	global, err := parseLevel(p.Level)
	if err != nil {
		return nil, err
	}
	levels, err := buildModuleLevels(p.Modules)
	if err != nil {
		return nil, err
	}
	canonical := Policy{Level: levelName(global), Modules: map[string]string{}}
	for name, level := range levels {
		canonical.Modules[name] = levelName(level)
	}
	return &compiledPolicy{global: global, levels: levels, policy: canonical}, nil
}

func levelName(l slog.Level) string {
	if l == 100 {
		return "OFF"
	}
	return l.String()
}

func (r *Runtime) register(name string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for name = strings.ToLower(strings.TrimSpace(name)); name != ""; {
		r.modules[name] = struct{}{}
		cut := strings.LastIndexByte(name, '.')
		if cut < 0 {
			break
		}
		name = name[:cut]
	}
}

func (r *Runtime) Modules() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.modules))
	for m := range r.modules {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

func (r *Runtime) Policy() Policy {
	p := r.current.Load().policy
	out := Policy{Level: p.Level, Modules: map[string]string{}}
	for k, v := range p.Modules {
		out.Modules[k] = v
	}
	return out
}

func (r *Runtime) Validate(p Policy) error {
	cp, err := compilePolicy(p)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for name := range cp.levels {
		if _, ok := r.modules[name]; !ok {
			return fmt.Errorf("unknown source module %q", name)
		}
	}
	return nil
}

// Apply publishes only after complete validation. An external engine callback
// must either publish its complete policy atomically or leave it unchanged.
func (r *Runtime) Apply(p Policy) error {
	if err := r.Validate(p); err != nil {
		return err
	}
	cp, err := compilePolicy(p)
	if err != nil {
		return err
	}
	if r.publish != nil {
		if err := r.publish(cp.policy); err != nil {
			return err
		}
	}
	r.current.Store(cp)
	return nil
}

func (r *Runtime) threshold(module string) slog.Level {
	p := r.current.Load()
	if p.global == 100 {
		return p.global
	}
	if l, ok := configuredModuleLevel(p.levels, module); ok {
		return l
	}
	return p.global
}

// RuntimeOf is deliberately explicit: adapters without a controllable source
// engine return nil instead of advertising a control they cannot enforce.
func RuntimeOf(l Logger) *Runtime {
	if s, ok := l.(*slogAdapter); ok {
		return s.runtime
	}
	return nil
}

// AcceptedSource forwards records already gated by a separately controlled
// native engine. It bypasses only the Go threshold, never the configured sinks.
// Use only at the native callback boundary, not for ordinary Go log sites.
func AcceptedSource(l Logger) (Logger, error) {
	s, ok := l.(*slogAdapter)
	if !ok || s.accepted == nil {
		return nil, fmt.Errorf("logger has no native source sink")
	}
	return &slogAdapter{l: s.accepted.With("logging_engine", "c"), accepted: s.accepted}, nil
}
