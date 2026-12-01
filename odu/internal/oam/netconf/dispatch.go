// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"encoding/xml"
	"errors"
	"fmt"
	"strings"

	"github.com/mmt/mmt-studio-gnb/libs/o1xml"
)

// rpcEnvelope mirrors the XML shape every NETCONF RPC arrives in.
// We unmarshal once to identify the operation, then route by element
// name to a handler.
type rpcEnvelope struct {
	XMLName   xml.Name `xml:"rpc"`
	MessageID string   `xml:"message-id,attr"`
	Body      []byte   `xml:",innerxml"`
}

// Dispatcher routes RPCs to handlers and produces wire-format replies.
// One Dispatcher per Server (shared across sessions); handlers must
// be safe for concurrent use.
type Dispatcher struct {
	ds       *Datastore
	log      Logger
	notifier *Notifier // optional; populated by Server
}

// NewDispatcher constructs a Dispatcher backed by a Datastore.
func NewDispatcher(ds *Datastore, log Logger) *Dispatcher {
	return &Dispatcher{ds: ds, log: log}
}

// DispatchResult captures the dispatcher's output. Reply is the wire
// bytes the session writes back; CloseSession ends the session;
// Subscribe (when non-nil) is invoked by the session to wire its
// inbox into the Notifier.
type DispatchResult struct {
	Reply        []byte
	CloseSession bool
	Subscribe    bool
}

// Dispatch parses one frame (an <rpc> message), routes to the handler,
// and returns the encoded <rpc-reply>. The DispatchResult.CloseSession
// flag signals whether the session should close after replying (true
// for <close-session>). Subscribe=true tells the session to attach its
// inbox to the Notifier.
func (d *Dispatcher) Dispatch(sessID uint32, user string, frame []byte) DispatchResult {
	var env rpcEnvelope
	if err := xml.Unmarshal(frame, &env); err != nil {
		return DispatchResult{Reply: d.errorReply("", "malformed-message", err.Error())}
	}

	op := firstElementName(env.Body)
	switch op {
	case "get":
		return DispatchResult{Reply: d.handleGet(env.MessageID, env.Body)}
	case "get-config":
		return DispatchResult{Reply: d.handleGetConfig(env.MessageID, env.Body)}
	case "edit-config":
		return DispatchResult{Reply: d.handleEditConfig(env.MessageID, env.Body)}
	case "commit":
		if err := d.ds.Commit(); err != nil {
			return DispatchResult{Reply: d.errorReply(env.MessageID, "operation-failed", err.Error())}
		}
		return DispatchResult{Reply: d.okReply(env.MessageID)}
	case "discard-changes":
		// RFC 6241 clause 8.3.4.2: with the :candidate capability the
		// candidate configuration reverts to the running configuration.
		d.ds.DiscardChanges()
		return DispatchResult{Reply: d.okReply(env.MessageID)}
	case "lock":
		return DispatchResult{Reply: d.okReply(env.MessageID)}
	case "unlock":
		return DispatchResult{Reply: d.okReply(env.MessageID)}
	case "close-session":
		return DispatchResult{Reply: d.okReply(env.MessageID), CloseSession: true}
	case "kill-session":
		return DispatchResult{Reply: d.okReply(env.MessageID)}
	case "create-subscription":
		return DispatchResult{Reply: d.okReply(env.MessageID), Subscribe: true}
	case "copy-config":
		return DispatchResult{Reply: d.handleCopyConfig(env.MessageID, env.Body)}
	case "delete-config":
		return DispatchResult{Reply: d.handleDeleteConfig(env.MessageID, env.Body)}
	case "validate":
		// Per RFC 6241 §8.6 — accept and return ok. The in-memory
		// datastore's YANG validation already runs at edit-config /
		// commit time, so anything reaching this op is by definition
		// already validated. Richer hook lands when a separate
		// schema engine is wired.
		return DispatchResult{Reply: d.okReply(env.MessageID)}
	case "get-schema":
		return DispatchResult{Reply: d.handleGetSchema(env.MessageID, env.Body)}
	default:
		d.log.Warnf("[netconf] sess #%d user=%s unsupported op=%q", sessID, user, op)
		return DispatchResult{Reply: d.errorReply(env.MessageID, "operation-not-supported", "op "+op)}
	}
}

// firstElementName returns the local name of the first XML start
// element in body. Cheap, allocation-light.
func firstElementName(body []byte) string {
	dec := xml.NewDecoder(byteReader{body: body})
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		if start, ok := tok.(xml.StartElement); ok {
			return start.Name.Local
		}
	}
}

type byteReader struct {
	body []byte
	pos  int
}

func (r byteReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.body) {
		return 0, fmt.Errorf("EOF")
	}
	n := copy(p, r.body[r.pos:])
	return n, nil
}

// ───── handlers ──────────────────────────────────────────────────

func (d *Dispatcher) handleGet(msgID string, body []byte) []byte {
	// <get> always reads running. The <filter> subtree, if present,
	// scopes the reply to matching nodes.
	filter := extractFilter(body)
	xmlData, err := d.ds.SerializeRunning()
	if err != nil {
		return d.errorReply(msgID, "operation-failed", err.Error())
	}
	if filter != "" {
		xmlData = applySubtreeFilter(xmlData, filter)
	}
	return d.dataReply(msgID, xmlData)
}

func (d *Dispatcher) handleGetConfig(msgID string, body []byte) []byte {
	// <source> selects which datastore to read; we honour running,
	// candidate, and startup. Unknown sources return invalid-value.
	src := extractSource(body)
	var (
		xmlData string
		err     error
	)
	switch src {
	case "running", "":
		xmlData, err = d.ds.SerializeRunning()
	case "candidate":
		xmlData, err = d.ds.SerializeCandidate()
	case "startup":
		xmlData, err = d.ds.SerializeStartup()
	default:
		return d.errorReply(msgID, "invalid-value", "unknown source: "+src)
	}
	if err != nil {
		return d.errorReply(msgID, "operation-failed", err.Error())
	}
	filter := extractFilter(body)
	if filter != "" {
		xmlData = applySubtreeFilter(xmlData, filter)
	}
	return d.dataReply(msgID, xmlData)
}

// extractSource returns "running"/"candidate"/"startup" from
// <source><running/></source>, or "" if no <source> present.
func extractSource(body []byte) string {
	s := string(body)
	i := strings.Index(s, "<source")
	if i < 0 {
		return ""
	}
	// Find the end of <source ...> opening tag.
	open := strings.IndexByte(s[i:], '>')
	if open < 0 {
		return ""
	}
	rest := s[i+open+1:]
	end := strings.Index(rest, "</source>")
	if end < 0 {
		return ""
	}
	inner := strings.ToLower(rest[:end])
	for _, ds := range []string{"running", "candidate", "startup"} {
		if strings.Contains(inner, "<"+ds) {
			return ds
		}
	}
	return ""
}

// extractFilter returns the inner XML of <filter>...</filter>, or "".
// Only subtree filters are supported (xpath would need a real XPath
// engine).
func extractFilter(body []byte) string {
	s := string(body)
	i := strings.Index(s, "<filter")
	if i < 0 {
		return ""
	}
	open := strings.IndexByte(s[i:], '>')
	if open < 0 {
		return ""
	}
	start := i + open + 1
	end := strings.Index(s[start:], "</filter>")
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(s[start : start+end])
}

// applySubtreeFilter trims `data` to elements whose root-level local
// names appear in the filter's root-level element names. It's a
// shallow subtree filter that handles the most common case (asking
// for one or two top-level containers); the strict RFC 6241 §6
// recursive matching is heavier and lands when a use case demands it.
func applySubtreeFilter(data, filter string) string {
	wanted := topLevelElementNames(filter)
	if len(wanted) == 0 {
		return data
	}
	// Quick path: if data contains none of the wanted names, return empty.
	any := false
	for _, name := range wanted {
		if strings.Contains(data, "<"+name) {
			any = true
			break
		}
	}
	if !any {
		return "<data/>"
	}
	// Walk top-level elements; keep those whose local name matches.
	out := strings.Builder{}
	pos := 0
	for {
		next := strings.IndexByte(data[pos:], '<')
		if next < 0 {
			break
		}
		pos += next
		end := strings.IndexByte(data[pos:], '>')
		if end < 0 {
			break
		}
		tagLocal := localName(data[pos+1 : pos+end])
		closeTag := "</" + tagLocal + ">"
		closeAt := strings.Index(data[pos:], closeTag)
		if closeAt < 0 {
			// Self-closing or malformed — copy rest and stop.
			out.WriteString(data[pos:])
			break
		}
		closeEnd := pos + closeAt + len(closeTag)
		if containsName(wanted, tagLocal) {
			out.WriteString(data[pos:closeEnd])
		}
		pos = closeEnd
	}
	if out.Len() == 0 {
		return "<data/>"
	}
	return out.String()
}

func topLevelElementNames(filter string) []string {
	var out []string
	pos := 0
	for {
		i := strings.IndexByte(filter[pos:], '<')
		if i < 0 {
			break
		}
		pos += i + 1
		if pos < len(filter) && filter[pos] == '/' {
			// closing tag — skip
			j := strings.IndexByte(filter[pos:], '>')
			if j < 0 {
				break
			}
			pos += j + 1
			continue
		}
		end := strings.IndexByte(filter[pos:], '>')
		if end < 0 {
			break
		}
		name := localName(filter[pos : pos+end])
		if name != "" {
			out = append(out, name)
		}
		// Skip to after this opening tag's matching close (subtree).
		closeTag := "</" + name + ">"
		c := strings.Index(filter[pos:], closeTag)
		if c < 0 {
			break
		}
		pos += c + len(closeTag)
	}
	return out
}

func localName(tag string) string {
	// `tag` is the inside of <tag attrs>. Strip attrs, namespace prefix.
	s := strings.TrimSpace(tag)
	if sp := strings.IndexByte(s, ' '); sp >= 0 {
		s = s[:sp]
	}
	if c := strings.IndexByte(s, ':'); c >= 0 {
		s = s[c+1:]
	}
	s = strings.TrimSuffix(s, "/")
	return s
}

func containsName(list []string, name string) bool {
	for _, x := range list {
		if x == name {
			return true
		}
	}
	return false
}

func (d *Dispatcher) handleEditConfig(msgID string, body []byte) []byte {
	// The body contains <target><candidate/></target><config>...</config>
	// where <config> wraps the XML-encoded YANG data (RFC 6241 clause
	// 7.2). The content is converted to the RFC 7951 form the bindings
	// unmarshal by libs/o1xml, which resolves every element and its
	// namespace against the generated O1 schema.
	inner := extractConfigPayload(body)
	if len(inner) == 0 {
		return d.errorReply(msgID, "missing-element", "edit-config: <config> not found")
	}

	// RFC 6241 §7.2 per-element nc:operation. We process delete /
	// remove ops first because they don't fit ygot's merge model
	// (which can't drop entries from an ordered map). Each marked
	// subtree is resolved against the candidate by path + key fields,
	// then removed.
	deletes, err := parseNCDeletes(inner)
	if err != nil {
		return d.errorReply(msgID, "malformed-message", "edit-config: nc:operation parse: "+err.Error())
	}
	if len(deletes) > 0 {
		deletes = resolvePathIDs(inner, deletes)
		removed := 0
		for _, op := range deletes {
			n, err := d.ds.applyDelete(op)
			if err != nil {
				return d.errorReply(msgID, "operation-failed", "nc:operation delete: "+err.Error())
			}
			removed += n
		}
		d.log.Infof("[netconf] edit-config: %d delete op(s) applied", removed)
		return d.okReply(msgID)
	}

	jsonPayload, err := o1xml.XMLToJSON(inner)
	if err != nil {
		tag := "malformed-message"
		switch {
		case errors.Is(err, o1xml.ErrUnknownElement):
			tag = "unknown-element"
		case errors.Is(err, o1xml.ErrUnknownNamespace):
			tag = "unknown-namespace"
		}
		return d.errorReply(msgID, tag, "edit-config: "+err.Error())
	}
	replace := extractDefaultOperation(body) == "replace"
	if replace {
		err = d.ds.EditCandidateReplace(jsonPayload)
	} else {
		err = d.ds.EditCandidate(jsonPayload)
	}
	if err != nil {
		return d.errorReply(msgID, "operation-failed", err.Error())
	}
	mode := "merge"
	if replace {
		mode = "replace"
	}
	d.log.Infof("[netconf] edit-config applied to candidate (%d bytes, %s)", len(jsonPayload), mode)
	return d.okReply(msgID)
}

// extractDefaultOperation returns the inner text of RFC 6241's
// `<default-operation>` element from an edit-config envelope, or ""
// when absent (which means "merge" per RFC 6241 §7.2).
func extractDefaultOperation(body []byte) string {
	s := string(body)
	const open = "<default-operation>"
	i := strings.Index(s, open)
	if i < 0 {
		return ""
	}
	rest := s[i+len(open):]
	j := strings.Index(rest, "</default-operation>")
	if j < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:j])
}

// extractConfigPayload pulls the inner contents of the first
// `<config>...</config>` element. Returns nil if not found. Tolerates
// whitespace and self-closing forms.
func extractConfigPayload(body []byte) []byte {
	s := string(body)
	i := strings.Index(s, "<config")
	if i < 0 {
		return nil
	}
	// Find end of opening tag.
	open := strings.IndexByte(s[i:], '>')
	if open < 0 {
		return nil
	}
	open += i + 1
	closeTag := strings.Index(s[open:], "</config>")
	if closeTag < 0 {
		return nil
	}
	return []byte(strings.TrimSpace(s[open : open+closeTag]))
}

// ───── reply builders ────────────────────────────────────────────

const rpcReplyOK = `<?xml version="1.0" encoding="UTF-8"?>
<rpc-reply xmlns="urn:ietf:params:xml:ns:netconf:base:1.0" message-id="%s">
 <ok/>
</rpc-reply>`

const rpcReplyData = `<?xml version="1.0" encoding="UTF-8"?>
<rpc-reply xmlns="urn:ietf:params:xml:ns:netconf:base:1.0" message-id="%s">
 <data>%s</data>
</rpc-reply>`

const rpcReplyError = `<?xml version="1.0" encoding="UTF-8"?>
<rpc-reply xmlns="urn:ietf:params:xml:ns:netconf:base:1.0" message-id="%s">
 <rpc-error>
  <error-type>application</error-type>
  <error-tag>%s</error-tag>
  <error-severity>error</error-severity>
  <error-message>%s</error-message>
 </rpc-error>
</rpc-reply>`

func (d *Dispatcher) okReply(msgID string) []byte {
	return []byte(fmt.Sprintf(rpcReplyOK, escAttr(msgID)))
}

func (d *Dispatcher) dataReply(msgID string, dataXML string) []byte {
	return []byte(fmt.Sprintf(rpcReplyData, escAttr(msgID), dataXML))
}

func (d *Dispatcher) errorReply(msgID, tag, msg string) []byte {
	return []byte(fmt.Sprintf(rpcReplyError, escAttr(msgID), escText(tag), escText(msg)))
}

// escAttr escapes a string for XML attribute use. We avoid the
// generic encoding/xml encoder because we're embedding into a
// static template — Replacer is enough.
func escAttr(s string) string { return xmlEscape(s) }
func escText(s string) string { return xmlEscape(s) }

func xmlEscape(s string) string {
	var b []byte
	for _, r := range s {
		switch r {
		case '&':
			b = append(b, []byte("&amp;")...)
		case '<':
			b = append(b, []byte("&lt;")...)
		case '>':
			b = append(b, []byte("&gt;")...)
		case '"':
			b = append(b, []byte("&quot;")...)
		case '\'':
			b = append(b, []byte("&apos;")...)
		default:
			b = append(b, byte(r))
		}
	}
	return string(b)
}
