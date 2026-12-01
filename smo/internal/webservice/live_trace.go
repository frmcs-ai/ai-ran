// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

// Live trace is the operator-facing protocol view of one gNB: the interfaces
// its components bind, one Enable/Disable switch each, and a single running
// message window fed from the components' own recordings. It reuses the
// capture owners' existing surfaces (worker-backed dumpcap streams, bounded
// tshark decode windows, the run catalog and the original-PCAP download);
// nothing is captured or stored centrally. The forensic workspace with its
// recording library, evidence snapshots and fixture gates stays available
// behind "Advanced" (/gnb/{id}/protocols).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/go-chi/chi/v5"

	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	"github.com/mmt/mmt-studio-gnb/smo/internal/audit"
	"github.com/mmt/mmt-studio-gnb/smo/internal/auth"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

// liveInterface is one configured capture stream of one gNB component as the
// page lists it. Interface and Peer come from the connection catalog when it
// binds the stream; otherwise the stream keeps its policy name.
type liveInterface struct {
	Component     string `json:"component"`
	Role          string `json:"role"`
	Stream        string `json:"stream"`
	Interface     string `json:"interface"`
	Peer          string `json:"peer,omitempty"`
	CaptureFilter string `json:"capture_filter"`
	Coverage      string `json:"coverage,omitempty"`
	State         string `json:"state"`
	RunID         string `json:"run_id,omitempty"`
	Revision      uint64 `json:"revision,omitempty"`
	Capture       string `json:"capture,omitempty"`
	Error         string `json:"error,omitempty"`
	Download      string `json:"download,omitempty"`
	// Endpoints are the component's own description of the stream's
	// transport sides (runobs.Endpoint); they name the Source/Destination
	// columns.
	Endpoints []runobs.Endpoint `json:"endpoints,omitempty"`
}

// livePacket is the compact row the SSE stream sends for one captured frame.
// The full decoded tree is fetched on demand for the inspector.
type livePacket struct {
	ID          string `json:"id"`
	Component   string `json:"component"`
	Stream      string `json:"stream"`
	Interface   string `json:"interface"`
	RunID       string `json:"run_id"`
	Capture     string `json:"capture"`
	Frame       string `json:"frame"`
	Epoch       string `json:"epoch"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	// SourceName/DestinationName are "<component or peer> · <layer>" from the
	// component's endpoint description, "" when no endpoint matches.
	SourceName      string   `json:"source_name,omitempty"`
	DestinationName string   `json:"destination_name,omitempty"`
	Protocols       []string `json:"protocols"`
	// MacSfnSlot is the SFN/slot a MAC request targets (DL_TTI, UL_TTI,
	// UL_DCI, TX_DATA); AirSfnSlot is the over-the-air slot: a PHY message's
	// own SFN/slot, or for a MAC request the latest SLOT.indication seen
	// before it on the same recording. Both are decoded values only.
	MacSfnSlot   string   `json:"mac_sfn_slot,omitempty"`
	AirSfnSlot   string   `json:"air_sfn_slot,omitempty"`
	Messages     []string `json:"messages"`
	Filters      []string `json:"filters"`
	Transport    []string `json:"transport"`
	Summary      string   `json:"summary"`
	Bytes        string   `json:"bytes"`
	DecodeStatus string   `json:"decode_status"`
}

type liveComponent struct {
	component topology.Component
	target    *url.URL
}

// liveComponents lists the gNB's components that expose a maintenance console
// the SMO may reach for this gNB scope (shared RIC consoles are addressed
// without a gNB scope and stay on the Advanced workspace).
func (s *Server) liveComponents(gnbID string) ([]liveComponent, int) {
	if s.deps.Topology == nil {
		return nil, http.StatusServiceUnavailable
	}
	doc := s.deps.Topology.Snapshot()
	if err := doc.Validate(); err != nil {
		return nil, http.StatusServiceUnavailable
	}
	var selected *topology.GNB
	for i := range doc.GNBs {
		if doc.GNBs[i].ID == gnbID {
			selected = &doc.GNBs[i]
			break
		}
	}
	if selected == nil {
		return nil, http.StatusNotFound
	}
	out := []liveComponent{}
	for _, c := range doc.Components {
		if !gnbReferencesComponent(*selected, c.ID) || c.Role == topology.RoleRIC {
			continue
		}
		target, status := s.resolveLocalConfigTarget(gnbID, c.ID)
		if status != http.StatusOK {
			continue
		}
		out = append(out, liveComponent{component: c, target: target})
	}
	return out, http.StatusOK
}

// liveBinding names the interface and peer of a component stream from the
// configured connection catalog, or falls back to the stream name.
func (s *Server) liveBinding(gnbID, component, stream string) (string, string) {
	for _, connection := range s.cfg.ProtocolConnections {
		if connection.GNB != gnbID {
			continue
		}
		if _, ok := connection.Binding(component, stream); !ok {
			continue
		}
		peer := ""
		for _, endpoint := range connection.Endpoints {
			if endpoint.Name() != component {
				peer = endpoint.Name()
			}
		}
		return connection.Interface, peer
	}
	return strings.ToUpper(stream), ""
}

// nfRequest performs one bounded request against a component console. GET
// requests carry no credentials; control requests carry the lease cookies and
// CSRF header the caller obtained. Redirects are never followed.
func (s *Server) nfRequest(ctx context.Context, method string, target *url.URL, path string, query url.Values, form url.Values, gnbID string, cookies []*http.Cookie, csrf string) (int, []byte, []*http.Cookie, error) {
	if s.localConfigTransport == nil || s.cfg.ProtocolEvidence == nil {
		return 0, nil, nil, errors.New("component console transport is not configured")
	}
	u := *target
	u.Path += path
	if len(query) > 0 {
		u.RawQuery = query.Encode()
	}
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	ctx, cancel := context.WithTimeout(ctx, s.cfg.ProtocolEvidence.FetchTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return 0, nil, nil, err
	}
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	request.Header.Set("X-MMT-Capture-GNB", gnbID)
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	if csrf != "" {
		request.Header.Set("X-CSRF-Token", csrf)
	}
	response, err := s.localConfigTransport.RoundTrip(request)
	if err != nil {
		return 0, nil, nil, err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, s.cfg.ProtocolEvidence.MaxSnapshotBytes+1))
	if err != nil {
		return response.StatusCode, nil, nil, err
	}
	if int64(len(raw)) > s.cfg.ProtocolEvidence.MaxSnapshotBytes {
		return response.StatusCode, nil, nil, errors.New("component response exceeds the configured evidence bound")
	}
	return response.StatusCode, raw, response.Cookies(), nil
}

type nfStatus struct {
	Policy  runobs.PolicyView      `json:"policy"`
	Session *runobs.CaptureSession `json:"session"`
}

func (s *Server) nfCaptureStatus(ctx context.Context, target *url.URL, gnbID string) (nfStatus, error) {
	code, raw, _, err := s.nfRequest(ctx, http.MethodGet, target, "capture/api/v1/status", nil, nil, gnbID, nil, "")
	if err != nil {
		return nfStatus{}, err
	}
	if code != http.StatusOK {
		return nfStatus{}, fmt.Errorf("capture status HTTP %d: %s", code, strings.TrimSpace(string(raw)))
	}
	var status nfStatus
	if err := json.Unmarshal(raw, &status); err != nil {
		return nfStatus{}, fmt.Errorf("capture status: %w", err)
	}
	return status, nil
}

// liveInterfaces reads every component's capture policy and session and
// projects them onto the page's interface rows.
func (s *Server) liveInterfaces(ctx context.Context, gnbID string, components []liveComponent) []liveInterface {
	rows := []liveInterface{}
	for _, lc := range components {
		c := lc.component
		status, err := s.nfCaptureStatus(ctx, lc.target, gnbID)
		if err != nil {
			rows = append(rows, liveInterface{Component: c.ID, Role: string(c.Role), State: "unavailable", Error: err.Error()})
			continue
		}
		for _, stream := range status.Policy.Streams {
			iface, peer := s.liveBinding(gnbID, c.ID, stream.Name)
			row := liveInterface{Component: c.ID, Role: string(c.Role), Stream: stream.Name, Interface: iface, Peer: peer,
				CaptureFilter: stream.CaptureFilter, Coverage: stream.Coverage, State: "off", Endpoints: stream.Endpoints}
			if session := status.Session; session != nil && session.GNBID == gnbID && liveRunOpen(session) {
				row.RunID, row.Revision = session.RunID, session.Revision
				for _, st := range session.Streams {
					if st.Name != stream.Name {
						continue
					}
					switch st.Status {
					case "running":
						row.State = "capturing"
					case "starting", "stopping":
						row.State = st.Status
					default:
						if st.Error != "" {
							row.State, row.Error = "error", st.Error
						}
					}
					row.Capture = st.CurrentFile
					if st.CurrentFile != "" {
						row.Download = localConfigProxyPath(gnbID, c.ID) + "capture/api/v1/artifact?" + url.Values{"run_id": {session.RunID}, "stream": {stream.Name}, "capture": {st.CurrentFile}}.Encode()
					}
				}
			}
			rows = append(rows, row)
		}
	}
	return rows
}

// liveRunOpen reports whether the session is an open run further stream
// controls must join (the capture owner allows one open run per component).
func liveRunOpen(session *runobs.CaptureSession) bool {
	switch session.Status {
	case "running", "starting", "stopping", "degraded", "idle":
		return session.EndedAt == nil
	}
	return false
}

// liveLease takes the component's maintenance lease on the operator's behalf
// with the credential the canonical topology names for its console, for just
// long enough to issue the control requests, and returns the release.
func (s *Server) liveLease(ctx context.Context, lc liveComponent, gnbID, operator, reason string) ([]*http.Cookie, string, func(), error) {
	file := lc.component.LocalOperator.MaintenanceCredentialFile
	if file == "" {
		return nil, "", nil, errors.New("the canonical topology names no maintenance credential for " + lc.component.ID)
	}
	credential, err := os.ReadFile(file)
	if err != nil {
		return nil, "", nil, fmt.Errorf("maintenance credential for %s unavailable", lc.component.ID)
	}
	// The lease only has to outlive the control calls it authorizes.
	duration := 2 * s.cfg.ProtocolEvidence.FetchTimeout
	form := url.Values{"credential": {strings.TrimSpace(string(credential))}, "operator": {operator}, "reason": {reason}, "duration": {duration.String()}}
	code, raw, cookies, err := s.nfRequest(ctx, http.MethodPost, lc.target, "lease", nil, form, gnbID, nil, "")
	if err != nil {
		return nil, "", nil, err
	}
	if code >= http.StatusBadRequest {
		return nil, "", nil, fmt.Errorf("%s refused the maintenance lease (HTTP %d): %s", lc.component.ID, code, strings.TrimSpace(string(raw)))
	}
	csrf := ""
	for _, cookie := range cookies {
		if cookie.Name == "mmt_local_config_csrf" {
			csrf = cookie.Value
		}
	}
	if csrf == "" {
		return nil, "", nil, errors.New(lc.component.ID + " granted no maintenance lease")
	}
	release := func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), s.cfg.ProtocolEvidence.FetchTimeout)
		defer cancel()
		_, _, _, _ = s.nfRequest(releaseCtx, http.MethodPost, lc.target, "release", nil, url.Values{"_csrf": {csrf}}, gnbID, cookies, csrf)
	}
	return cookies, csrf, release, nil
}

// liveControl enables or disables one stream on one component: it joins the
// component's open run or starts a fresh one, and closes the run when the
// last stream is disabled so the next Enable starts clean.
func (s *Server) liveControl(ctx context.Context, lc liveComponent, gnbID, operator, action, stream string) (*runobs.CaptureSession, error) {
	status, err := s.nfCaptureStatus(ctx, lc.target, gnbID)
	if err != nil {
		return nil, err
	}
	known := false
	for _, st := range status.Policy.Streams {
		known = known || st.Name == stream
	}
	if !known {
		return nil, fmt.Errorf("%s has no capture stream %q", lc.component.ID, stream)
	}
	run, revision := "", uint64(0)
	if session := status.Session; session != nil && liveRunOpen(session) {
		if session.GNBID != gnbID {
			return nil, fmt.Errorf("%s is recording for gNB %s; stop that run first", lc.component.ID, session.GNBID)
		}
		run, revision = session.RunID, session.Revision
	}
	if action == "enable" && run == "" {
		run = "live-" + gnbID + "-" + strconv.FormatInt(time.Now().UTC().Unix(), 10)
	}
	if action == "disable" && run == "" {
		return status.Session, nil
	}
	cookies, csrf, release, err := s.liveLease(ctx, lc, gnbID, operator, "live trace: "+action+" "+stream)
	if err != nil {
		return nil, err
	}
	defer release()
	control := func(path string, form url.Values) (*runobs.CaptureSession, error) {
		code, raw, _, err := s.nfRequest(ctx, http.MethodPost, lc.target, path, nil, form, gnbID, cookies, csrf)
		if err != nil {
			return nil, err
		}
		if code != http.StatusOK {
			return nil, fmt.Errorf("%s refused %s (HTTP %d): %s", lc.component.ID, path, code, strings.TrimSpace(string(raw)))
		}
		var session runobs.CaptureSession
		if err := json.Unmarshal(raw, &session); err != nil {
			return nil, fmt.Errorf("capture control reply: %w", err)
		}
		return &session, nil
	}
	form := url.Values{"scope": {"streams"}, "run_id": {run}, "gnb_id": {gnbID}, "revision": {strconv.FormatUint(revision, 10)}, "stream": {stream}}
	if action == "enable" {
		return control("capture/api/v1/start", form)
	}
	session, err := control("capture/api/v1/stop", form)
	if err != nil {
		return nil, err
	}
	for _, st := range session.Streams {
		if st.Status == "running" || st.Status == "starting" {
			return session, nil
		}
	}
	// Nothing records any more: close the run so the next Enable starts a
	// fresh one instead of a new generation of this one.
	return control("capture/api/v1/stop", url.Values{"scope": {"source"}, "run_id": {run}, "gnb_id": {gnbID}, "revision": {strconv.FormatUint(session.Revision, 10)}})
}

// ───── HTTP ────────────────────────────────────────────────────────────

func (s *Server) handleLiveTracePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	gnbID := chi.URLParam(r, "id")
	components, status := s.liveComponents(gnbID)
	if status != http.StatusOK {
		if status == http.StatusNotFound {
			http.NotFound(w, r)
		} else {
			http.Error(w, "canonical topology unavailable", status)
		}
		return
	}
	names := make([]string, 0, len(components))
	for _, lc := range components {
		names = append(names, lc.component.ID)
	}
	authorized := s.deps.Auth != nil && s.deps.Auth.Mode() != "none" && auth.PrincipalFromContext(r.Context()).IsAuthenticated() && r.TLS != nil
	ctx := pongo2.Context{"gnb_id": gnbID, "gnb_tab": "trace", "trace_components": names, "trace_authorized": authorized,
		"trace_configured": s.cfg.ProtocolEvidence != nil && s.cfg.ObservabilityRefreshInterval > 0,
		"trace_poll_ms":    s.cfg.ObservabilityRefreshInterval.Milliseconds(), "trace_advanced": "/gnb/" + url.PathEscape(gnbID) + "/protocols"}
	if s.cfg.ProtocolEvidence != nil {
		ctx["trace_max_rows"] = s.cfg.ProtocolEvidence.MaxPackets
	}
	s.render(w, "live_trace.html", "gnb", ctx)
}

// authorizeLiveTrace mirrors the evidence boundary: authenticated HTTPS, the
// configured evidence policy and a poll interval to tail with.
func (s *Server) authorizeLiveTrace(w http.ResponseWriter, r *http.Request) bool {
	if !s.authorizeProtocolEvidence(w, r) {
		return false
	}
	if s.cfg.ObservabilityRefreshInterval <= 0 {
		http.Error(w, "dashboard observability refresh interval is not configured", http.StatusServiceUnavailable)
		return false
	}
	return true
}

func (s *Server) handleLiveTraceInterfaces(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeLiveTrace(w, r) {
		return
	}
	gnbID := chi.URLParam(r, "id")
	components, status := s.liveComponents(gnbID)
	if status != http.StatusOK {
		http.Error(w, "gNB components unavailable", status)
		return
	}
	writeJSON(w, map[string]any{"gnb_id": gnbID, "interfaces": s.liveInterfaces(r.Context(), gnbID, components)})
}

func (s *Server) handleLiveTraceControl(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeLiveTrace(w, r) {
		return
	}
	if r.Header.Get("X-Protocol-Trace") != "1" {
		http.Error(w, "same-origin trace request required", http.StatusForbidden)
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "https://"+r.Host {
		http.Error(w, "cross-origin request denied", http.StatusForbidden)
		return
	}
	gnbID, componentID, stream, action := chi.URLParam(r, "id"), chi.URLParam(r, "componentID"), chi.URLParam(r, "stream"), chi.URLParam(r, "action")
	if action != "enable" && action != "disable" {
		http.Error(w, "action must be enable or disable", http.StatusBadRequest)
		return
	}
	components, status := s.liveComponents(gnbID)
	if status != http.StatusOK {
		http.Error(w, "gNB components unavailable", status)
		return
	}
	var selected *liveComponent
	for i := range components {
		if components[i].component.ID == componentID {
			selected = &components[i]
		}
	}
	if selected == nil {
		http.NotFound(w, r)
		return
	}
	principal := auth.PrincipalFromContext(r.Context())
	session, err := s.liveControl(r.Context(), *selected, gnbID, principal.Username, action, stream)
	event := audit.Event{Actor: principal.Username, Subsystem: "protocol-trace", Action: action, Resource: "gnb:" + gnbID + "/" + componentID + "/" + stream, Status: "ok",
		Message: "live trace " + action + " through the component's maintenance lease"}
	if err != nil {
		event.Status, event.Error = "error", err.Error()
	}
	s.audit(event)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, map[string]any{"session": session})
}

// handleLiveTracePacket returns one fully decoded frame for the inspector.
func (s *Server) handleLiveTracePacket(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeLiveTrace(w, r) {
		return
	}
	gnbID := chi.URLParam(r, "id")
	q := r.URL.Query()
	frame, err := strconv.ParseUint(q.Get("frame"), 10, 32)
	if err != nil || frame == 0 || q.Get("component") == "" || q.Get("stream") == "" || q.Get("run_id") == "" || q.Get("capture") == "" {
		http.Error(w, "component, stream, run_id, capture and frame are required", http.StatusBadRequest)
		return
	}
	target, status := s.resolveLocalConfigTarget(gnbID, q.Get("component"))
	if status != http.StatusOK {
		http.Error(w, "capture source unavailable", status)
		return
	}
	query := url.Values{"run_id": {q.Get("run_id")}, "stream": {q.Get("stream")}, "capture": {q.Get("capture")},
		"start_frame": {strconv.FormatUint(frame, 10)}, "display_filter": {"frame.number == " + strconv.FormatUint(frame, 10)}}
	trace, err := s.liveFetch(r.Context(), q.Get("component"), target, gnbID, query)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	var packet *runobs.Packet
	for i := range trace.Packets {
		if trace.Packets[i].Frame == strconv.FormatUint(frame, 10) {
			runobs.DescribePacket(&trace.Packets[i])
			packet = &trace.Packets[i]
		}
	}
	if packet == nil {
		http.Error(w, "frame not found in the recording", http.StatusNotFound)
		return
	}
	// Wireshark's packet-details lines (PDML) for the same frame, so the
	// pane reads exactly as Wireshark and every line maps to its bytes.
	query.Set("frame", strconv.FormatUint(frame, 10))
	query.Del("start_frame")
	query.Del("display_filter")
	var detail *runobs.PacketDetail
	detailErr := ""
	code, raw, err := s.liveDecode(r.Context(), q.Get("component"), target, "capture/api/v1/detail", query, gnbID)
	switch {
	case err != nil:
		detailErr = err.Error()
	case code != http.StatusOK:
		detailErr = fmt.Sprintf("component detail rejected (%d): %s", code, strings.TrimSpace(string(raw)))
	default:
		var d runobs.PacketDetail
		if json.Unmarshal(raw, &d) == nil && d.SchemaVersion == runobs.DetailSchemaVersion {
			detail = &d
		} else {
			detailErr = "component detail schema mismatch"
		}
	}
	writeJSON(w, map[string]any{"packet": packet, "detail": detail, "detail_error": detailErr})
}

// liveFetch decodes one bounded window from a component recording.
func (s *Server) liveFetch(ctx context.Context, component string, target *url.URL, gnbID string, query url.Values) (*runobs.TraceResult, error) {
	select {
	case s.evidence.slots <- struct{}{}:
		defer func() { <-s.evidence.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	code, raw, err := s.liveDecode(ctx, component, target, "capture/api/v1/trace", query, gnbID)
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("component trace rejected (%d): %s", code, strings.TrimSpace(string(raw)))
	}
	var trace runobs.TraceResult
	if err := json.Unmarshal(raw, &trace); err != nil || trace.SchemaVersion != runobs.TraceSchemaVersion || trace.Packets == nil {
		return nil, errors.New("component trace schema mismatch")
	}
	return &trace, nil
}

// liveDecodeLock serializes this SMO's decode requests to one component:
// the capture owner decodes one window at a time and answers "busy" to a
// second request, so the tail and the inspector must not overlap.
func (s *Server) liveDecodeLock(component string) *sync.Mutex {
	lock, _ := s.liveLocks.LoadOrStore(component, &sync.Mutex{})
	return lock.(*sync.Mutex)
}

// liveDecode performs one bounded decode request against a component under
// its lock, retrying a "busy" answer (another operator's decode) until the
// fetch timeout, pausing a fraction of the tail interval between attempts.
func (s *Server) liveDecode(ctx context.Context, component string, target *url.URL, path string, query url.Values, gnbID string) (int, []byte, error) {
	lock := s.liveDecodeLock(component)
	lock.Lock()
	defer lock.Unlock()
	ctx, cancel := context.WithTimeout(ctx, s.cfg.ProtocolEvidence.FetchTimeout)
	defer cancel()
	pause := s.cfg.ObservabilityRefreshInterval / 10
	for {
		code, raw, _, err := s.nfRequest(ctx, http.MethodGet, target, path, query, nil, gnbID, nil, "")
		if err != nil || code != http.StatusUnprocessableEntity || !strings.Contains(string(raw), "busy") {
			return code, raw, err
		}
		select {
		case <-ctx.Done():
			return code, raw, nil
		case <-time.After(pause):
		}
	}
}

type liveCursor struct {
	capture string
	next    uint64
	// window is the frame count requested per tick: the component's policy
	// window until a fetch overflows the decode byte bound, then halved
	// until it fits, doubled again after successes up to the policy window.
	window uint64
	// lastAir is the SFN/slot of the latest SLOT.indication forwarded from
	// this recording: the over-the-air time of the MAC requests after it.
	lastAir string
}

// handleLiveTraceStream tails every capturing stream of the gNB over SSE.
// Each tick reads the components' capture state, then the new frames of each
// current recording from its cursor onward, and forwards compact rows. A
// display filter is applied by the components' tshark, so a filter change
// is a new stream that starts again from the first frame.
func (s *Server) handleLiveTraceStream(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeLiveTrace(w, r) {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported by underlying writer", http.StatusInternalServerError)
		return
	}
	gnbID := chi.URLParam(r, "id")
	components, status := s.liveComponents(gnbID)
	if status != http.StatusOK {
		http.Error(w, "gNB components unavailable", status)
		return
	}
	displayFilter := r.URL.Query().Get("display_filter")
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func(event string, value any) {
		body, err := json.Marshal(value)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, body)
		flusher.Flush()
	}
	_, _ = fmt.Fprint(w, ": live trace\n\n")
	flusher.Flush()
	cursors := map[string]*liveCursor{}
	notApplicable := map[string]bool{}
	ticker := time.NewTicker(s.cfg.ObservabilityRefreshInterval)
	defer ticker.Stop()
	for {
		rows := s.liveInterfaces(r.Context(), gnbID, components)
		send("interfaces", rows)
		var tick []livePacket
		for _, row := range rows {
			if row.State != "capturing" || row.Capture == "" {
				continue
			}
			key := row.Component + "/" + row.Stream
			cursor := cursors[key]
			if cursor == nil || cursor.capture != row.Capture {
				cursor = &liveCursor{capture: row.Capture, next: 1}
				cursors[key] = cursor
			}
			var target *url.URL
			for _, lc := range components {
				if lc.component.ID == row.Component {
					target = lc.target
				}
			}
			if target == nil {
				continue
			}
			query := url.Values{"run_id": {row.RunID}, "stream": {row.Stream}, "capture": {row.Capture}, "start_frame": {strconv.FormatUint(cursor.next, 10)}}
			if displayFilter != "" {
				query.Set("display_filter", displayFilter)
			}
			if cursor.window > 0 {
				query.Set("max_frames", strconv.FormatUint(cursor.window, 10))
			}
			trace, err := s.liveFetch(r.Context(), row.Component, target, gnbID, query)
			if err != nil {
				if r.Context().Err() != nil {
					return
				}
				if strings.Contains(err.Error(), "exceeds configured bounds") {
					// Too many bytes for one window on this stream (slot-rate
					// nFAPI, large frames): ask for half as many frames next tick.
					if cursor.window == 0 {
						cursor.window = uint64(s.cfg.ProtocolEvidence.MaxPackets)
					}
					if cursor.window > 1 {
						cursor.window /= 2
					}
					continue
				}
				// A display filter naming a protocol this stream's decoder
				// profile does not register (e.g. the nFAPI Lua protocols on
				// an NG-C stream) selects nothing on this interface; say so
				// once instead of reporting it as a failure every tick.
				if displayFilter != "" && strings.Contains(err.Error(), "neither a field nor a protocol name") {
					if !notApplicable[key] {
						notApplicable[key] = true
						send("note", map[string]string{"component": row.Component, "stream": row.Stream, "interface": row.Interface,
							"note": "filter names a protocol this interface's decoder profile does not register; no frames selected here"})
					}
					continue
				}
				send("error", map[string]string{"component": row.Component, "stream": row.Stream, "error": err.Error()})
				continue
			}
			if cursor.window > 0 && uint64(len(trace.Packets)) >= cursor.window && cursor.window < uint64(trace.PacketLimit) {
				cursor.window *= 2 // a full window fitted: try a larger one
			}
			for i := range trace.Packets {
				p := &trace.Packets[i]
				runobs.DescribePacket(p)
				frame, _ := strconv.ParseUint(p.Frame, 10, 64)
				if frame >= cursor.next {
					cursor.next = frame + 1
				}
				sourceName, destinationName := endpointNames(row, p.Source, p.Destination)
				macSlot, airSlot := radioTimes(p.Fields, &cursor.lastAir)
				tick = append(tick, livePacket{ID: p.ID, Component: row.Component, Stream: row.Stream, Interface: row.Interface, RunID: row.RunID, Capture: row.Capture,
					Frame: p.Frame, Epoch: p.Epoch, Source: p.Source, Destination: p.Destination, SourceName: sourceName, DestinationName: destinationName, Protocols: p.Protocols, MacSfnSlot: macSlot, AirSfnSlot: airSlot,
					Messages: messageNames(p.Messages), Filters: messageFilters(p.Messages), Transport: messageNames(p.TransportMessages), Summary: p.Summary, Bytes: p.Bytes, DecodeStatus: p.DecodeStatus})
			}
			// A display filter that hides every frame of the window leaves the
			// cursor in place: the component reports no frame count, so the
			// next tick rereads the same bounded window and picks up what
			// arrived after it.
		}
		// One tick, all interfaces, in capture-time order: the components'
		// clocks are one host's here; across hosts this is arrival order at
		// each recorder, not an established alignment.
		if len(tick) > 0 {
			sort.SliceStable(tick, func(i, j int) bool { return epochLess(tick[i].Epoch, tick[j].Epoch) })
			send("packets", tick)
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}

// epochLess orders decimal epoch strings numerically; unparsable values sort last.
func epochLess(a, b string) bool {
	fa, errA := strconv.ParseFloat(a, 64)
	fb, errB := strconv.ParseFloat(b, 64)
	if errA != nil || errB != nil {
		return errA == nil && errB != nil
	}
	return fa < fb
}

func messageNames(messages []runobs.ProtocolMessage) []string {
	out := make([]string, 0, len(messages))
	for _, m := range messages {
		out = append(out, m.Protocol+" · "+m.Name)
	}
	return out
}

// endpointMatch finds the endpoint whose address is the frame's address:
// "ip:port" exactly, or "ip" (kernel-picked / any port) by host. Returns -1
// when none matches.
func endpointMatch(endpoints []runobs.Endpoint, address string) int {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	for i, ep := range endpoints {
		if ep.Address != "" && ep.Address == address {
			return i
		}
	}
	for i, ep := range endpoints {
		if ep.Address == "" {
			continue
		}
		epHost, epPort, err := net.SplitHostPort(ep.Address)
		if err != nil {
			epHost, epPort = ep.Address, "0"
		}
		if epHost == host && (epPort == "0" || epPort == "") {
			return i
		}
	}
	return -1
}

// endpointNames labels a frame's source and destination with the component's
// endpoint description: a matched address gets its endpoint; an unmatched
// side gets the endpoint of the other side (the peer's kernel-picked port)
// when that is unambiguous; otherwise "". The label is
// "<component> · <layer>" for the component's own side and
// "<peer> · <layer>" (the catalog's peer, or "peer") for the other.
func endpointNames(row liveInterface, source, destination string) (string, string) {
	if len(row.Endpoints) == 0 {
		return "", ""
	}
	label := func(i int) string {
		if i < 0 {
			return ""
		}
		ep := row.Endpoints[i]
		who := row.Peer
		if ep.Local {
			who = row.Component
		} else if who == "" {
			who = "peer"
		}
		if ep.Layer == "" {
			return who
		}
		return who + " · " + ep.Layer
	}
	src, dst := endpointMatch(row.Endpoints, source), endpointMatch(row.Endpoints, destination)
	other := func(matched int) int {
		if matched < 0 {
			return -1
		}
		found := -1
		for i, ep := range row.Endpoints {
			if i == matched || ep.Local == row.Endpoints[matched].Local {
				continue
			}
			if found >= 0 {
				return -1 // ambiguous (several peers)
			}
			found = i
		}
		return found
	}
	if src < 0 {
		src = other(dst)
	}
	if dst < 0 {
		dst = other(src)
	}
	if src == dst {
		return label(src), ""
	}
	return label(src), label(dst)
}

// macRequests are the nFAPI P7 messages the MAC sends for a future slot:
// their SFN/slot is the MAC's target, not the air time.
var macRequests = map[string]bool{"DL_TTI.request": true, "UL_TTI.request": true, "UL_DCI.request": true, "TX_DATA.request": true}

// radioTimes splits a frame's radio time into the MAC's target slot and the
// over-the-air slot. A SLOT.indication is the PHY's current slot and becomes
// lastAir; a MAC request carries its target and takes lastAir as its air
// time (empty until a SLOT.indication was seen in this tail, so a filter that
// hides SLOT.indication leaves it empty); every other message (RX_DATA, CRC,
// UCI, RACH, TIMING_INFO, ERROR.indication) reports the slot it happened in.
func radioTimes(fields map[string][]string, lastAir *string) (mac, air string) {
	own := sfnSlot(fields)
	if own == "" {
		return "", ""
	}
	name := ""
	if v := fields["oai_l1_p7.message_name"]; len(v) > 0 {
		name = v[0]
	}
	switch {
	case name == "SLOT.indication":
		*lastAir = own
		return "", own
	case macRequests[name]:
		return own, *lastAir
	default:
		return "", own
	}
}

// sfnSlotFields are the decoded field pairs that carry a frame's radio time,
// in the order they are tried: the SCF FAPI P7 body (DL_TTI/UL_TTI/UL_DCI/
// TX_DATA/SLOT/RX_DATA/CRC/UCI/RACH carry SFN and Slot), the nFAPI
// ERROR.indication, and TIMING_INFO's last SFN/slot seen by the PNF.
var sfnSlotFields = [][2]string{{"sfn_slot.SFN", "sfn_slot.Slot"}, {"oai_l1_p5.sfn", "oai_l1_p5.slot"}, {"oai_l1_p7.last_sfn", "oai_l1_p7.last_slot"}}

// sfnSlot renders "sfn/slot" from the decoded fields of one frame, or "" when
// the frame carries no radio time (transport, signalling without one).
func sfnSlot(fields map[string][]string) string {
	for _, pair := range sfnSlotFields {
		sfn, slot := fields[pair[0]], fields[pair[1]]
		if len(sfn) > 0 && len(slot) > 0 && sfn[0] != "" && slot[0] != "" {
			return sfn[0] + "/" + slot[0]
		}
	}
	return ""
}

// messageFilters turns each observed message into the Wireshark display
// filter that selects it: a `<proto>.message_name` field compares to the name
// (the OAI nFAPI dissectors), any other message field is its own presence
// filter (`f1ap.F1SetupRequest_element`). Labels stay the decoder's names; no
// procedure code is inferred here.
func messageFilters(messages []runobs.ProtocolMessage) []string {
	out := make([]string, 0, len(messages))
	seen := map[string]bool{}
	for _, m := range messages {
		if m.Field == "" {
			continue
		}
		filter := m.Field
		if strings.HasSuffix(m.Field, ".message_name") {
			filter = m.Field + ` == "` + strings.ReplaceAll(m.Name, `"`, `\"`) + `"`
		}
		if !seen[filter] {
			seen[filter] = true
			out = append(out, filter)
		}
	}
	return out
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(value)
}
