// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"regexp"
	"strings"
)

// handleCopyConfig implements RFC 6241 §7.3 — copy <source>
// datastore content to <target>. The DU's datastore tracks
// running + candidate; supported transitions:
//
//   running   → candidate   — load candidate from running (revert)
//   candidate → running     — equivalent to commit
//   running   → running     — no-op
//   candidate → candidate   — no-op
//
// The "url" source/target (file://, http://) is out of scope —
// per RFC 6241 §8.7 the URL capability is optional.
func (d *Dispatcher) handleCopyConfig(msgID string, body []byte) []byte {
	src := extractDatastoreName(body, "source")
	tgt := extractDatastoreName(body, "target")
	switch {
	case src == "" || tgt == "":
		return d.errorReply(msgID, "missing-element", "<source>/<target> required")
	case src == "url" || tgt == "url":
		return d.errorReply(msgID, "operation-not-supported", "url capability not advertised")
	case src == tgt:
		return d.okReply(msgID)
	case src == "candidate" && tgt == "running":
		if err := d.ds.Commit(); err != nil {
			return d.errorReply(msgID, "operation-failed", err.Error())
		}
		return d.okReply(msgID)
	case src == "running" && tgt == "candidate":
		// Reset candidate to current running. Datastore has no
		// dedicated "revert" so we serialise running and re-edit
		// candidate with replace semantics.
		if xml, err := d.ds.SerializeRunning(); err == nil {
			_ = d.ds.EditCandidateReplace([]byte(xml))
		}
		return d.okReply(msgID)
	default:
		return d.errorReply(msgID, "operation-not-supported",
			"copy-config "+src+"→"+tgt+" not supported")
	}
}

// handleDeleteConfig implements RFC 6241 §7.4 — delete a target
// datastore. <running> can never be deleted per §7.4 (returns
// operation-failed); <candidate> resets to running.
func (d *Dispatcher) handleDeleteConfig(msgID string, body []byte) []byte {
	tgt := extractDatastoreName(body, "target")
	switch tgt {
	case "":
		return d.errorReply(msgID, "missing-element", "<target> required")
	case "running":
		return d.errorReply(msgID, "operation-failed", "<running> cannot be deleted")
	case "candidate":
		// Reset candidate to running.
		if xml, err := d.ds.SerializeRunning(); err == nil {
			_ = d.ds.EditCandidateReplace([]byte(xml))
		}
		return d.okReply(msgID)
	case "url":
		return d.errorReply(msgID, "operation-not-supported", "url capability not advertised")
	}
	return d.errorReply(msgID, "operation-not-supported", "delete-config <"+tgt+"> unknown")
}

// handleGetSchema implements RFC 6022 §3 — return the YANG
// schema for a named module. The DU's running tree carries
// 3GPP/ORAN modules but the source YANG isn't embedded; we
// reply with a not-found error per RFC 6022 §3 so clients can
// fall back to their own copies.
func (d *Dispatcher) handleGetSchema(msgID string, body []byte) []byte {
	id := extractSimpleChild(body, "identifier")
	if id == "" {
		return d.errorReply(msgID, "missing-element", "<identifier> required")
	}
	return d.errorReply(msgID, "data-not-found",
		"<get-schema> identifier="+id+" not available locally")
}

// extractDatastoreName scans <source>/<target> and returns the
// inner datastore element name ("running", "candidate", or "url").
func extractDatastoreName(body []byte, wrapper string) string {
	re := regexp.MustCompile(`<` + regexp.QuoteMeta(wrapper) + `\s*>\s*<([A-Za-z]+)`)
	m := re.FindStringSubmatch(string(body))
	if len(m) < 2 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(m[1]))
}

// extractSimpleChild returns the text content of <name>X</name>
// from body, namespace-tolerant.
func extractSimpleChild(body []byte, name string) string {
	re := regexp.MustCompile(`<(?:[A-Za-z0-9_-]+:)?` + regexp.QuoteMeta(name) + `>([^<]*)</`)
	m := re.FindStringSubmatch(string(body))
	if len(m) < 2 {
		return ""
	}
	return strings.TrimSpace(m[1])
}
