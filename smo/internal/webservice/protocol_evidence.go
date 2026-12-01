// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package webservice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	"github.com/mmt/mmt-studio-gnb/smo/internal/auth"
)

// The sole Messages/MSC evidence boundary. Bodies are immutable encoded values,
// not pointers into a mutable UI or a growing capture. TTL and quotas bound the
// temporary cache. This digest identifies the decoded window, NOT the full PCAP.
type protocolSnapshot struct {
	ID         string              `json:"snapshot_id"`
	SHA256     string              `json:"snapshot_sha256"`
	ExpiresAt  time.Time           `json:"expires_at"`
	Component  string              `json:"component"`
	Trace      runobs.TraceResult  `json:"trace"`
	Connection *connectionEvidence `json:"connection,omitempty"`
}
type evidenceEntry struct {
	body                           []byte
	owner, gnb, component          string
	target                         string
	expires                        time.Time
	connectionID, connectionDigest string
}
type evidenceStore struct {
	mu        sync.Mutex
	entries   map[string]evidenceEntry
	bytes     int64
	slots     chan struct{}
	transport http.RoundTripper
}
type evidenceSelection struct {
	SnapshotID string   `json:"snapshot_id"`
	PacketIDs  []string `json:"packet_ids"`
}

var traceEpochPattern = regexp.MustCompile(`^-?[0-9]{1,19}(\.[0-9]{1,9})?$`)

func evidenceOwner(r *http.Request) string {
	p := auth.PrincipalFromContext(r.Context())
	return p.Method + "\x00" + p.Username
}

func (s *Server) authorizeProtocolEvidence(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	if s.deps.Auth == nil || s.deps.Auth.Mode() == "none" || !auth.PrincipalFromContext(r.Context()).IsAuthenticated() || r.TLS == nil {
		http.Error(w, "protocol evidence requires authenticated HTTPS", http.StatusForbidden)
		return false
	}
	if s.evidence == nil || s.cfg.ProtocolEvidence == nil {
		http.Error(w, "dashboard.protocol_evidence is not configured", http.StatusServiceUnavailable)
		return false
	}
	return true
}

func (store *evidenceStore) expire(now time.Time) {
	for id, entry := range store.entries {
		if !now.Before(entry.expires) {
			store.bytes -= int64(len(entry.body))
			delete(store.entries, id)
		}
	}
}

func (s *Server) handleProtocolEvidence(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeProtocolEvidence(w, r) {
		return
	}
	gnb, component := chi.URLParam(r, "id"), chi.URLParam(r, "componentID")
	target, status := s.resolveLocalConfigTarget(gnb, component)
	if status != http.StatusOK {
		http.Error(w, "canonical capture source unavailable", status)
		return
	}
	c, store := s.cfg.ProtocolEvidence, s.evidence
	select {
	case store.slots <- struct{}{}:
		defer func() { <-store.slots }()
	default:
		http.Error(w, "protocol evidence fetch busy", http.StatusTooManyRequests)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, "invalid evidence query", http.StatusBadRequest)
		return
	}
	for key, values := range query {
		if (key != "run_id" && key != "stream" && key != "capture" && key != "start_frame" && key != "display_filter" && key != "connection_id") || len(values) != 1 {
			http.Error(w, "unknown or repeated evidence query field", http.StatusBadRequest)
			return
		}
	}
	if query.Get("run_id") == "" || query.Get("stream") == "" || query.Get("capture") == "" {
		http.Error(w, "explicit run, stream and capture required", http.StatusBadRequest)
		return
	}
	var connection *connectionEvidence
	if id := query.Get("connection_id"); id != "" {
		link, binding, err := s.connectionBinding(id, gnb, component, query.Get("stream"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		connection = &connectionEvidence{ID: link.ID, GNB: link.GNB, Interface: link.Interface, Label: link.Label(), SHA256: link.Digest(), DisplayFilter: binding.DisplayFilter}
		filter, err := binding.Filter(query.Get("display_filter"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		query.Set("display_filter", filter)
	}
	query.Del("connection_id") // local decoders know only their stream and effective filter
	ctx, cancel := context.WithTimeout(r.Context(), c.FetchTimeout)
	defer cancel()
	u := *target
	u.Path += "capture/api/v1/trace"
	u.RawQuery = query.Encode()
	upstream, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		http.Error(w, "invalid canonical capture endpoint", http.StatusBadGateway)
		return
	}
	// No browser credentials or arbitrary target headers leave this boundary.
	upstream.Header.Set("X-MMT-Capture-GNB", gnb)
	response, err := store.transport.RoundTrip(upstream) // redirects are never followed
	if err != nil {
		http.Error(w, "component evidence fetch failed or timed out", http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	// Read one overflow byte without overflowing the configured int64 bound.
	raw, err := io.ReadAll(io.LimitReader(response.Body, c.MaxSnapshotBytes))
	var extra [1]byte
	n, endErr := response.Body.Read(extra[:])
	if err != nil || n != 0 || endErr != io.EOF {
		http.Error(w, "component evidence exceeds configured bound or is incomplete", http.StatusBadGateway)
		return
	}
	if response.StatusCode != http.StatusOK {
		http.Error(w, fmt.Sprintf("component trace rejected (%d): %s", response.StatusCode, strings.TrimSpace(string(raw))), http.StatusBadGateway)
		return
	}
	var trace runobs.TraceResult
	if err := json.Unmarshal(raw, &trace); err != nil || trace.SchemaVersion != runobs.TraceSchemaVersion || trace.RunID != query.Get("run_id") || trace.Stream != query.Get("stream") || trace.Capture != query.Get("capture") || trace.Packets == nil || trace.GNBID == "" || (gnb != "" && trace.GNBID != gnb) || trace.PacketLimit <= 0 || trace.PacketLimit > c.MaxPackets || len(trace.Packets) > trace.PacketLimit {
		http.Error(w, "component trace identity, schema or packet bound mismatch", http.StatusBadGateway)
		return
	}
	seen := map[string]bool{}
	switch trace.DecoderValidation.Status {
	case "not-validated", "failed":
	case "fixture-validated":
		if !trace.DecoderValidation.FixtureValidated() {
			http.Error(w, "component validation evidence is incomplete", http.StatusBadGateway)
			return
		}
	default:
		http.Error(w, "component is missing explicit decoder validation status; upgrade the capture owner", http.StatusBadGateway)
		return
	}
	for i := range trace.Packets {
		packet := &trace.Packets[i]
		frame, frameErr := strconv.ParseUint(packet.Frame, 10, 64)
		if frameErr != nil || frame == 0 || packet.ID != trace.RunID+"/"+trace.Stream+"/"+trace.Capture+"#"+packet.Frame || seen[packet.ID] || packet.Evidence != "captured" {
			http.Error(w, "invalid or duplicated packet evidence identity", http.StatusBadGateway)
			return
		}
		seen[packet.ID] = true
		// Normalize message labels from the supplied decoded tree before creating
		// the shared Messages/MSC evidence snapshot; never infer them from ports.
		runobs.DescribePacket(packet)
	}
	// Re-resolve after the fetch: removal or rebinding invalidates the request.
	current, currentStatus := s.resolveLocalConfigTarget(gnb, component)
	if currentStatus != http.StatusOK || current.String() != target.String() {
		http.Error(w, "capture source changed during fetch", http.StatusConflict)
		return
	}
	if connection != nil {
		link, _, err := s.connectionBinding(connection.ID, gnb, component, trace.Stream)
		if err != nil || link.Digest() != connection.SHA256 {
			http.Error(w, "connection changed during fetch", http.StatusConflict)
			return
		}
	}
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		http.Error(w, "cannot issue evidence identity", http.StatusInternalServerError)
		return
	}
	// Bind digest to source identity as well as the decoded window.
	content, err := json.Marshal(struct {
		Component  string              `json:"component"`
		Trace      runobs.TraceResult  `json:"trace"`
		Connection *connectionEvidence `json:"connection,omitempty"`
	}{component, trace, connection})
	if err != nil {
		http.Error(w, "cannot encode evidence", http.StatusBadGateway)
		return
	}
	digest := sha256.Sum256(content)
	snapshot := protocolSnapshot{ID: hex.EncodeToString(token[:]), SHA256: hex.EncodeToString(digest[:]), ExpiresAt: time.Now().UTC().Add(c.TTL), Component: component, Trace: trace, Connection: connection}
	body, err := json.Marshal(snapshot)
	if err != nil || int64(len(body)) > c.MaxSnapshotBytes {
		http.Error(w, "encoded snapshot exceeds configured bound", http.StatusBadGateway)
		return
	}
	store.mu.Lock()
	store.expire(time.Now())
	if len(store.entries) >= c.MaxSnapshots || int64(len(body)) > c.MaxTotalBytes-store.bytes {
		store.mu.Unlock()
		http.Error(w, "evidence cache full; wait for expired windows before refreshing", http.StatusTooManyRequests)
		return
	}
	entry := evidenceEntry{body: body, owner: evidenceOwner(r), gnb: gnb, component: component, target: target.String(), expires: snapshot.ExpiresAt}
	if connection != nil {
		entry.connectionID, entry.connectionDigest = connection.ID, connection.SHA256
	}
	store.entries[snapshot.ID] = entry
	store.bytes += int64(len(body))
	store.mu.Unlock()
	// Expire idle caches too; no subsequent browser request is needed to release
	// retained packet bodies. The timer captures only the opaque ID and store.
	id := snapshot.ID
	time.AfterFunc(time.Until(snapshot.ExpiresAt), func() {
		store.mu.Lock()
		defer store.mu.Unlock()
		if entry, ok := store.entries[id]; ok && !time.Now().Before(entry.expires) {
			store.bytes -= int64(len(entry.body))
			delete(store.entries, id)
		}
	})
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func (s *Server) selectedEvidence(r *http.Request, selection []evidenceSelection, limit int) ([]runobs.MSCMessage, error) {
	if s.evidence == nil || len(selection) == 0 || len(selection) > limit {
		return nil, errors.New("select stored evidence windows first")
	}
	type timedMessage struct {
		message runobs.MSCMessage
		epoch   *big.Rat
	}
	ordered := []timedMessage{}
	seen := map[string]bool{}
	seenSnapshots := map[string]bool{}
	selectionScope := ""
	for _, choice := range selection {
		if seenSnapshots[choice.SnapshotID] {
			return nil, errors.New("duplicate evidence window selection")
		}
		seenSnapshots[choice.SnapshotID] = true
		s.evidence.mu.Lock()
		s.evidence.expire(time.Now())
		entry, ok := s.evidence.entries[choice.SnapshotID]
		s.evidence.mu.Unlock()
		if !ok || entry.owner != evidenceOwner(r) {
			return nil, errors.New("evidence window unavailable or expired; refresh Messages")
		}
		current, status := s.resolveLocalConfigTarget(entry.gnb, entry.component)
		if status != http.StatusOK || current.String() != entry.target {
			return nil, errors.New("evidence source changed; refresh Messages")
		}
		var snapshot protocolSnapshot
		if err := json.Unmarshal(entry.body, &snapshot); err != nil {
			return nil, err
		}
		if len(seenSnapshots) == 1 {
			selectionScope = entry.connectionID
		} else if selectionScope != entry.connectionID {
			return nil, errors.New("MSC selection mixes connection scopes; select observations of one connection")
		}
		if entry.connectionID != "" {
			link, _, err := s.connectionBinding(entry.connectionID, entry.gnb, entry.component, snapshot.Trace.Stream)
			if err != nil || link.Digest() != entry.connectionDigest {
				return nil, errors.New("connection binding changed; refresh Messages")
			}
		}
		// Fixtures establish only the configured assertions, not spec compliance.
		if !snapshot.Trace.DecoderValidation.FixtureValidated() {
			return nil, errors.New("MSC blocked: selected decoder profile has no successful pinned-fixture validation; validate on the component, then refresh Messages")
		}
		packets := map[string]runobs.Packet{}
		for _, packet := range snapshot.Trace.Packets {
			packets[packet.ID] = packet
		}
		if len(choice.PacketIDs) == 0 || len(choice.PacketIDs) > limit-len(ordered) {
			return nil, errors.New("MSC packet selection exceeds configured bound or is empty")
		}
		for _, id := range choice.PacketIDs {
			packet, ok := packets[id]
			identity := snapshot.ID + "/" + id
			observationID := snapshot.Component + "\x00" + packet.ID
			if !ok || seen[observationID] || packet.Source == "" || packet.Destination == "" || packet.DecodeStatus == "malformed" || packet.DecodeStatus == "undissected" {
				return nil, errors.New("unknown, duplicate, malformed, undissected or ambiguous packet selected")
			}
			if !traceEpochPattern.MatchString(packet.Epoch) {
				return nil, errors.New("selected packet has no exact decimal capture timestamp")
			}
			epoch, ok := new(big.Rat).SetString(packet.Epoch)
			if !ok {
				return nil, errors.New("selected packet has no exact capture timestamp")
			}
			seen[observationID] = true
			label := packet.Epoch + " · " + strings.Join(packet.Protocols, "/") + " · " + packet.Summary + " · " + snapshot.Component + " frame " + packet.Frame + " [" + packet.DecodeStatus + "]"
			if snapshot.Connection != nil {
				label = snapshot.Connection.Label + " · " + label
			}
			ordered = append(ordered, timedMessage{runobs.MSCMessage{ID: identity, Source: packet.Source, Destination: packet.Destination, Label: label}, epoch})
		}
	}
	sort.Slice(ordered, func(i, j int) bool {
		if cmp := ordered[i].epoch.Cmp(ordered[j].epoch); cmp != 0 {
			return cmp < 0
		}
		return ordered[i].message.ID < ordered[j].message.ID
	})
	messages := make([]runobs.MSCMessage, len(ordered))
	for i := range ordered {
		messages[i] = ordered[i].message
	}
	return messages, nil
}
