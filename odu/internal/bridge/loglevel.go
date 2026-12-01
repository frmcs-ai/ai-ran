// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package bridge

/*
#cgo CFLAGS: -I${SRCDIR}/../../c/include
#include <stdlib.h>
#include <stdint.h>
#include "up_api.h"
#include "log_callback.h"
*/
import "C"

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

var (
	cLogMu   sync.RWMutex
	cLogSink logpkg.Logger
)

// SetLogPolicy applies explicit global and per-module policy to the C
// data path and installs the configured Go logger as a second sink. The C
// stderr/file stream is retained; the second sink is what puts MAC/RLC/sched/
// nFAPI/RA records in the shared ODU ring consumed by the SMO. Sorted module
// names make the serialized ABI input stable.
func SetLogPolicy(level, format string, moduleLevels map[string]string, sink logpkg.Logger) bool {
	if sink == nil {
		return false
	}
	normalized := make(map[string]string, len(moduleLevels))
	modules := make([]string, 0, len(moduleLevels))
	for module, moduleLevel := range moduleLevels {
		name := strings.ToLower(strings.TrimSpace(module))
		normalized[name] = moduleLevel
		modules = append(modules, name)
	}
	sort.Strings(modules)
	terms := []string{strings.ToLower(strings.TrimSpace(level))}
	for _, module := range modules {
		if !strings.EqualFold(strings.TrimSpace(level), "OFF") {
			terms = append(terms, module+"="+strings.ToLower(strings.TrimSpace(normalized[module])))
		}
	}
	spec := strings.Join(terms, ",")
	c := C.CString(spec)
	defer C.free(unsafe.Pointer(c))
	formatC := C.CString(strings.ToLower(strings.TrimSpace(format)))
	defer C.free(unsafe.Pointer(formatC))
	if C.l2_set_log_format(formatC) != 0 || C.l2_set_log_spec(c) != 0 {
		return false
	}
	accepted, err := logpkg.AcceptedSource(sink)
	if err != nil {
		return false
	}
	cLogMu.Lock()
	cLogSink = accepted
	cLogMu.Unlock()
	C.bridge_install_go_log_sink()
	return true
}

// NativeLogRuntime updates only the atomic C threshold policy. The callback
// trampoline and output format remain startup-owned and are never reinstalled.
func NativeLogRuntime(level string, modules map[string]string) (*logpkg.Runtime, error) {
	return logpkg.NewRuntime(logpkg.Policy{Level: level, Modules: modules},
		[]string{"common", "mac", "rlc", "sched", "up", "nfapi", "gtp", "ra"},
		func(p logpkg.Policy) error {
			terms := []string{strings.ToLower(p.Level)}
			keys := make([]string, 0, len(p.Modules))
			for k := range p.Modules {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			if p.Level != "OFF" {
				for _, k := range keys {
					terms = append(terms, k+"="+strings.ToLower(p.Modules[k]))
				}
			}
			value := C.CString(strings.Join(terms, ","))
			defer C.free(unsafe.Pointer(value))
			if C.l2_set_log_spec(value) != 0 {
				return fmt.Errorf("C logging engine rejected complete policy")
			}
			return nil
		})
}

//export goGNBLogSink
func goGNBLogSink(level, module, site, message *C.char, occurrence C.uint64_t, rnti C.uint16_t, hasRNTI C.int) {
	forwardCLog(C.GoString(level), C.GoString(module), C.GoString(site), C.GoString(message),
		uint64(occurrence), uint16(rnti), hasRNTI != 0)
}

func forwardCLog(level, module, site, message string, occurrence uint64, hasRNTIValue uint16, hasRNTI bool) {
	cLogMu.RLock()
	base := cLogSink
	cLogMu.RUnlock()
	if base == nil {
		return
	}
	moduleName := strings.ToLower(strings.TrimSpace(module))
	siteName := normalizeLogSite(site)
	child := logpkg.Module(base, moduleName+"."+siteName).With("site", site)
	if occurrence != 0 {
		child = child.With("occurrence", strconv.FormatUint(occurrence, 10))
	}
	if hasRNTI {
		value := hasRNTIValue
		withUE, err := logpkg.WithContext(child, logpkg.EventContext{RNTI: &value})
		if err == nil {
			child = withUE
		} else {
			child.Errorf("[c-log-bridge] rejected RNTI context: %v", err)
		}
	}
	switch strings.ToUpper(level) {
	case "DEBUG":
		child.Debugf("[%s] %s", site, message)
	case "INFO":
		child.Infof("[%s] %s", site, message)
	case "WARN", "WARNING":
		child.Warnf("[%s] %s", site, message)
	case "ERROR":
		child.Errorf("[%s] %s", site, message)
	default:
		child.Errorf("[c-log-bridge] rejected unknown level=%q site=%s message=%s",
			level, site, message)
	}
}

func normalizeLogSite(site string) string {
	var out strings.Builder
	separator := false
	for _, r := range strings.ToLower(strings.TrimSpace(site)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-':
			if separator && out.Len() > 0 && r != '-' && r != '.' {
				out.WriteByte('-')
			}
			out.WriteRune(r)
			separator = false
		case r == '_', r == ' ', r == '/', r == ':':
			separator = true
		}
	}
	if out.Len() == 0 {
		return "unclassified"
	}
	return out.String()
}
