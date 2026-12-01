// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"context"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

// Probe configured tools only. Listing interfaces is not a successful capture;
// native protocol registration is not evidence of coverage for a particular PDU.
func (m *Manager) handleDecoders(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	if !m.cfg.Enabled {
		http.Error(w, "packet diagnostics disabled by local policy", 409)
		return
	}
	if !m.decodeMu.TryLock() {
		http.Error(w, "component decoder busy", 429)
		return
	}
	defer m.decodeMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), m.cfg.DecodeTimeout)
	defer cancel()
	probe := func(path string, args ...string) map[string]any {
		output := limitedBuffer{limit: m.cfg.DecodeMaxBytes}
		stderr := limitedBuffer{limit: m.cfg.DecodeMaxBytes}
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Stdout = &output
		cmd.Stderr = &stderr
		err := cmd.Run()
		message := ""
		if err != nil {
			message = fmt.Sprintf("%v: %s", err, strings.TrimSpace(stderr.String()))
		}
		if output.exceeded || stderr.exceeded {
			message = "probe output exceeds configured decode_max_bytes"
		}
		return map[string]any{"ok": message == "", "output": output.String(), "error": message}
	}
	hashes := []map[string]any{}
	for _, decoder := range m.cfg.Dissectors {
		actual, err := fileSHA256(decoder.Path)
		hashes = append(hashes, map[string]any{"name": decoder.Name, "expected": decoder.SHA256, "actual": actual, "matches": err == nil && actual == decoder.SHA256})
	}
	tools := map[string]any{"tshark": probe(m.cfg.TSharkPath, "--version"), "native_protocols": probe(m.cfg.TSharkPath, "-G", "protocols"), "capture_interfaces": probe(m.cfg.DumpcapPath, "-D")}
	validation := map[string]DecoderValidation{}
	for _, stream := range m.cfg.Streams {
		validation[stream.Name] = m.validateDecoder(ctx, stream)
	}
	writeCaptureJSON(w, map[string]any{"checked_at": time.Now().UTC(), "tools": tools, "dissectors": hashes, "validation": validation, "capture_privileges": "not proven by interface enumeration", "wire_compatibility": "only configured fixture assertions are validated; no standards-conformance claim"})
}
