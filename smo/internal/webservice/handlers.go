// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/go-chi/chi/v5"

	vnflcm "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/dms"
	"github.com/mmt/mmt-studio-gnb/smo/internal/nfo"
	"github.com/mmt/mmt-studio-gnb/smo/internal/nonrtric"
	"github.com/mmt/mmt-studio-gnb/smo/internal/rapp"
)

// handleOverview — / : tiles + recent alarms.
func (s *Server) handleOverview(w http.ResponseWriter, _ *http.Request) {
	ctx := pongo2.Context{
		"tiles":  s.overviewTiles(),
		"alarms": s.recentAlarms(10),
	}
	s.render(w, "overview.html", "overview", ctx)
}

type overviewTile struct {
	Label string
	Value any
	Hint  string
	Class string // css class for accent colour ("ok", "warn", "crit")
}

func (s *Server) overviewTiles() []overviewTile {
	t := []overviewTile{}
	if s.deps.OAM != nil {
		alarms := s.deps.OAM.Alarms()
		crit := 0
		for _, a := range alarms {
			if a.Severity == "critical" {
				crit++
			}
		}
		cls := "ok"
		if crit > 0 {
			cls = "crit"
		}
		t = append(t, overviewTile{Label: "Active alarms", Value: len(alarms), Hint: "critical: " + strconv.Itoa(crit), Class: cls})
	}
	if s.deps.NonRTRIC != nil {
		t = append(t, overviewTile{Label: "Intents", Value: len(s.deps.NonRTRIC.Intents()), Class: "info"})
	}
	if s.deps.A1 != nil {
		t = append(t, overviewTile{Label: "EI types offered", Value: len(s.deps.A1.EITypes()), Class: "info"})
		t = append(t, overviewTile{Label: "EI jobs", Value: len(s.deps.A1.EIJobs()), Class: "info"})
	}
	if s.deps.A1 != nil {
		hm := s.deps.A1.HealthSnapshot()
		up := 0
		for _, h := range hm {
			if h.OK {
				up++
			}
		}
		cls := "ok"
		if up < len(hm) {
			cls = "warn"
		}
		t = append(t, overviewTile{Label: "Near-RT RICs", Value: len(hm), Hint: "reachable: " + strconv.Itoa(up), Class: cls})
	}
	if s.deps.O1 != nil {
		names := s.deps.O1.ListTargetNames()
		conn := 0
		for _, n := range names {
			if tv, ok := s.deps.O1.GetTarget(n); ok && tv.Connected {
				conn++
			}
		}
		cls := "ok"
		if conn < len(names) {
			cls = "warn"
		}
		t = append(t, overviewTile{Label: "O1 components", Value: len(names), Hint: "topology-projected; connected: " + strconv.Itoa(conn), Class: cls})
	}
	if s.deps.O2 != nil {
		nfs := s.deps.O2.VnfInstances()
		t = append(t, overviewTile{Label: "O-Cloud VNF instances", Value: len(nfs), Class: "info"})
	}
	if s.deps.NFO != nil {
		t = append(t, overviewTile{Label: "NFO desired", Value: len(s.deps.NFO.Snapshot()), Class: "info"})
	}
	if s.deps.RApp != nil {
		t = append(t, overviewTile{Label: "rApps", Value: len(s.deps.RApp.List()), Class: "info"})
	}
	return t
}

func (s *Server) recentAlarms(n int) []map[string]any {
	if s.deps.OAM == nil {
		return nil
	}
	src := s.deps.OAM.Alarms()
	sort.Slice(src, func(i, j int) bool { return src[i].LastAt.After(src[j].LastAt) })
	if n > len(src) {
		n = len(src)
	}
	out := make([]map[string]any, 0, n)
	for i := 0; i < n; i++ {
		a := src[i]
		out = append(out, map[string]any{
			"source":   a.Source,
			"type":     a.EventType,
			"severity": a.Severity,
			"cause":    a.Cause,
			"count":    a.Count,
			"first_at": a.FirstAt.Format(time.RFC3339),
			"last_at":  a.LastAt.Format(time.RFC3339),
		})
	}
	return out
}

// ───── Inventory ──────────────────────────────────────────────────

func (s *Server) handleInventoryOCloud(w http.ResponseWriter, _ *http.Request) {
	var nfs []map[string]any
	var ims []map[string]any
	if s.deps.O2 != nil {
		for _, d := range s.deps.O2.VnfInstances() {
			nfs = append(nfs, vnfInstanceRow(d))
		}
		for _, r := range s.deps.O2.IMSResources() {
			ims = append(ims, map[string]any{
				"id":   r.ID,
				"kind": r.Kind,
				"pool": r.Pool,
			})
		}
	}
	s.render(w, "inventory_o_cloud.html", "inventory-o-cloud", pongo2.Context{
		"deployments": nfs,
		"resources":   ims,
	})
}

func (s *Server) handleInventoryManaged(w http.ResponseWriter, _ *http.Request) {
	var rows []map[string]any
	if s.deps.O1 != nil {
		names := s.deps.O1.ListTargetNames()
		sort.Strings(names)
		for _, n := range names {
			tv, ok := s.deps.O1.GetTarget(n)
			if !ok {
				continue
			}
			rows = append(rows, map[string]any{
				"name":      tv.Name,
				"addr":      tv.Addr,
				"connected": tv.Connected,
				"caps":      tv.Caps,
			})
		}
	}
	s.render(w, "inventory_managed.html", "inventory-managed", pongo2.Context{"targets": rows})
}

func (s *Server) handleInventoryRICs(w http.ResponseWriter, _ *http.Request) {
	var rows []map[string]any
	if s.deps.A1 != nil {
		for url, h := range s.deps.A1.HealthSnapshot() {
			rows = append(rows, map[string]any{
				"url":         url,
				"reachable":   h.OK,
				"last_status": "",
				"last_check":  h.LastSeenOK.Format(time.RFC3339),
				"last_error":  h.LastSeenErr,
			})
		}
		sort.Slice(rows, func(i, j int) bool {
			return rows[i]["url"].(string) < rows[j]["url"].(string)
		})
	}
	s.render(w, "inventory_rics.html", "inventory-rics", pongo2.Context{"rics": rows})
}

// ───── Non-RT RIC ─────────────────────────────────────────────────

func (s *Server) handleIntents(w http.ResponseWriter, _ *http.Request) {
	var rows []map[string]any
	if s.deps.NonRTRIC != nil {
		ins := s.deps.NonRTRIC.Intents()
		sort.Slice(ins, func(i, j int) bool { return ins[i].CreatedAt.After(ins[j].CreatedAt) })
		for _, in := range ins {
			rows = append(rows, intentToRow(in))
		}
	}
	s.render(w, "intents.html", "nonrtric-intents", pongo2.Context{"intents": rows})
}

// handleIntentCreate registers one intent: an A1TD policy type
// identifier and the PolicyObject the A1-P Producers validate against
// that type's schema.
func (s *Server) handleIntentCreate(w http.ResponseWriter, r *http.Request) {
	if s.deps.NonRTRIC == nil {
		http.Error(w, "Non-RT RIC disabled", http.StatusServiceUnavailable)
		return
	}
	id := strings.TrimSpace(r.FormValue("id"))
	policyType := strings.TrimSpace(r.FormValue("policy_type_id"))
	paramsRaw := strings.TrimSpace(r.FormValue("params"))
	if id == "" || policyType == "" || paramsRaw == "" {
		http.Error(w, "id, policy_type_id and the policy object are required", http.StatusBadRequest)
		return
	}
	var params map[string]any
	if err := json.Unmarshal([]byte(paramsRaw), &params); err != nil {
		http.Error(w, "the policy object must be a JSON object: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.deps.NonRTRIC.PutIntent(nonrtric.Intent{ID: id, PolicyType: policyType, Params: params, CreatedAt: time.Now()}); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/nonrtric/intents", http.StatusSeeOther)
}

func (s *Server) handleIntentDelete(w http.ResponseWriter, r *http.Request) {
	if s.deps.NonRTRIC == nil {
		http.Error(w, "Non-RT RIC disabled", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
	defer cancel()
	if err := s.deps.NonRTRIC.DeleteIntent(ctx, chi.URLParam(r, "id")); err != nil {
		http.Error(w, "delete: "+err.Error(), http.StatusBadGateway)
		return
	}
	http.Redirect(w, r, "/nonrtric/intents", http.StatusSeeOther)
}

func intentToRow(in nonrtric.Intent) map[string]any {
	pb, _ := json.Marshal(in.Params)
	return map[string]any{
		"id":             in.ID,
		"policy_type_id": in.PolicyType,
		"policy_id":      in.PolicyID(),
		"params":         string(pb),
		"created_at":     in.CreatedAt.Format(time.RFC3339),
	}
}

// handlePolicies renders one row per (intent, RIC) with the last
// PolicyStatusObject observed for the policy and the last PUT error.
func (s *Server) handlePolicies(w http.ResponseWriter, _ *http.Request) {
	var rows []map[string]any
	if s.deps.NonRTRIC != nil {
		for _, p := range s.deps.NonRTRIC.Policies() {
			status := p.EnforceStatus
			if status == "" {
				status = "pending"
			}
			statusAt := ""
			if !p.StatusAt.IsZero() {
				statusAt = p.StatusAt.Format(time.RFC3339)
			}
			rows = append(rows, map[string]any{
				"intent_id":      p.IntentID,
				"ric":            p.RICURL,
				"policy_type_id": p.TypeID,
				"policy_id":      p.PolicyID,
				"status":         status,
				"reason":         p.EnforceReason,
				"status_at":      statusAt,
				"fails":          p.ConsecutiveFails,
				"push_error":     p.PushError,
			})
		}
	}
	s.render(w, "policies.html", "nonrtric-policies", pongo2.Context{"rows": rows})
}

// handlePolicyTypes renders the policy types each RIC offers (A1AP
// clauses 5.2.3.2/5.2.3.3) with their schemas, read fresh.
func (s *Server) handlePolicyTypes(w http.ResponseWriter, r *http.Request) {
	var rows []map[string]any
	if s.deps.NonRTRIC != nil {
		ctx, cancel := context.WithTimeout(r.Context(), s.cfg.ShortRequestTimeout)
		defer cancel()
		for _, t := range s.deps.NonRTRIC.PolicyTypesPerRIC(ctx) {
			rows = append(rows, map[string]any{
				"ric":            t.RICURL,
				"policy_type_id": t.TypeID,
				"schema_id":      t.SchemaID,
				"policy_schema":  t.PolicySchema,
				"status_schema":  t.StatusSchema,
				"reachable":      t.Reachable,
				"error":          t.Error,
			})
		}
	}
	s.render(w, "policytypes.html", "nonrtric-policytypes", pongo2.Context{"rows": rows})
}

// handleEI renders the A1-EI Producer: the EI types this Non-RT RIC
// offers and the EI jobs the Near-RT RICs created.
func (s *Server) handleEI(w http.ResponseWriter, _ *http.Request) {
	var types []map[string]any
	var jobs []map[string]any
	if s.deps.A1 != nil {
		for _, id := range s.deps.A1.EITypes() {
			types = append(types, map[string]any{"id": id})
		}
		for _, j := range s.deps.A1.EIJobs() {
			lastResult := ""
			if !j.LastResultAt.IsZero() {
				lastResult = j.LastResultAt.Format(time.RFC3339)
			}
			jobs = append(jobs, map[string]any{
				"id":                  j.ID,
				"ei_type_id":          j.TypeID,
				"job_definition":      string(j.Definition),
				"job_result_uri":      j.ResultURI,
				"status_notification": j.StatusNotificationURI,
				"status":              j.Status,
				"created_at":          j.CreatedAt.Format(time.RFC3339),
				"last_result_at":      lastResult,
				"last_result_error":   j.LastResultErr,
			})
		}
	}
	s.render(w, "ei.html", "nonrtric-ei", pongo2.Context{"types": types, "jobs": jobs})
}

// ───── rApps + NFO ─────────────────────────────────────────────────

func (s *Server) handleRApps(w http.ResponseWriter, _ *http.Request) {
	var rows []map[string]any
	var recent []map[string]any
	var services []string
	if s.deps.RApp != nil {
		for _, r := range s.deps.RApp.List() {
			rows = append(rows, map[string]any{
				"id":         r.ID,
				"name":       r.Name,
				"services":   r.Services,
				"events":     r.Events,
				"dropped":    r.Dropped,
				"created_at": r.CreatedAt.Format(time.RFC3339),
			})
		}
		sort.Slice(rows, func(i, j int) bool {
			return rows[i]["name"].(string) < rows[j]["name"].(string)
		})
		evs := s.deps.RApp.RecentEvents(20)
		// newest first
		for i := len(evs) - 1; i >= 0; i-- {
			e := evs[i]
			recent = append(recent, map[string]any{
				"at":          e.At.Format(time.RFC3339),
				"service":     e.Event.Service,
				"type":        e.Event.Type,
				"body":        string(e.Event.Body),
				"subscribers": e.Subscribers,
			})
		}
		services = s.deps.RApp.Services()
	}
	s.render(w, "rapps.html", "rapps", pongo2.Context{
		"rapps":    rows,
		"recent":   recent,
		"services": services,
	})
}

// handleRAppRegister — POST /rapps/register: register a new rApp
// using the form fields. Services arrive as a comma-separated string
// in `services`. Returns 303 back to /rapps.
func (s *Server) handleRAppRegister(w http.ResponseWriter, r *http.Request) {
	if s.deps.RApp == nil {
		http.Error(w, "rApp Hub disabled", http.StatusServiceUnavailable)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	raw := r.FormValue("services")
	var services []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			services = append(services, p)
		}
	}
	id, _ := s.deps.RApp.Register(name, services, 0)
	s.log.Infof("[ws] registered rApp %d (%s) via dashboard", id, name)
	http.Redirect(w, r, "/rapps/", http.StatusSeeOther)
}

// handleRAppPublish — POST /rapps/publish: emit one test event so
// operators can verify the fan-out without standing up a producer.
func (s *Server) handleRAppPublish(w http.ResponseWriter, r *http.Request) {
	if s.deps.RApp == nil {
		http.Error(w, "rApp Hub disabled", http.StatusServiceUnavailable)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	svc := strings.TrimSpace(r.FormValue("service"))
	typ := strings.TrimSpace(r.FormValue("type"))
	body := []byte(r.FormValue("body"))
	if svc == "" || typ == "" {
		http.Error(w, "service and type required", http.StatusBadRequest)
		return
	}
	s.deps.RApp.Publish(rapp.Event{Service: svc, Type: typ, Body: body})
	http.Redirect(w, r, "/rapps/", http.StatusSeeOther)
}

func (s *Server) handleRAppUnregister(w http.ResponseWriter, r *http.Request) {
	if s.deps.RApp == nil {
		http.Error(w, "rApp Hub disabled", http.StatusServiceUnavailable)
		return
	}
	idStr := chi.URLParam(r, "id")
	id, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	s.deps.RApp.Unregister(rapp.RAppID(id))
	http.Redirect(w, r, "/rapps/", http.StatusSeeOther)
}

func (s *Server) handleRAppRevoke(w http.ResponseWriter, r *http.Request) {
	if s.deps.RApp == nil {
		http.Error(w, "rApp Hub disabled", http.StatusServiceUnavailable)
		return
	}
	token := chi.URLParam(r, "token")
	s.deps.RApp.RevokeToken(token)
	http.Redirect(w, r, "/rapps/", http.StatusSeeOther)
}

// handleNFO renders desired + observed side-by-side so operators
// see the gap the reconciler is trying to close.
func (s *Server) handleNFO(w http.ResponseWriter, _ *http.Request) {
	var desired, observed []map[string]any
	if s.deps.NFO != nil {
		// Build a map of observed entries keyed by Name so each
		// desired row can be joined with its current state.
		observedByName := map[string]vnflcm.VnfInstance{}
		for _, d := range s.deps.NFO.Snapshot() {
			row := vnfInstanceRow(d)
			observedByName[row["name"].(string)] = d
			observed = append(observed, row)
		}
		for _, d := range s.deps.NFO.DesiredList() {
			ob, hasObs := observedByName[d.Name]
			row := map[string]any{
				"name":           d.Name,
				"vnfd_id":        d.VnfdID,
				"role":           d.Role,
				"deployment_mgr": d.DeploymentManagerID,
				"observed":       hasObs,
				"observed_id":    "",
				"observed_vnfd":  "",
			}
			if hasObs {
				row["observed_id"] = ob.Id
				row["observed_vnfd"] = ob.VnfdId
			}
			desired = append(desired, row)
		}
		sort.Slice(desired, func(i, j int) bool {
			return desired[i]["name"].(string) < desired[j]["name"].(string)
		})
		sort.Slice(observed, func(i, j int) bool {
			return observed[i]["name"].(string) < observed[j]["name"].(string)
		})
	}
	s.render(w, "nfo.html", "nfo", pongo2.Context{
		"desired":  desired,
		"observed": observed,
	})
}

// handleNFODeclare — POST /nfo/declare: register a Desired entry.
func (s *Server) handleNFODeclare(w http.ResponseWriter, r *http.Request) {
	if s.deps.NFO == nil {
		http.Error(w, "NFO disabled", http.StatusServiceUnavailable)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d := nfo.Desired{
		Name:                strings.TrimSpace(r.FormValue("name")),
		VnfdID:              strings.TrimSpace(r.FormValue("vnfd_id")),
		DeploymentManagerID: strings.TrimSpace(r.FormValue("deployment_manager")),
		Role:                strings.TrimSpace(r.FormValue("role")),
	}
	if d.Name == "" || d.VnfdID == "" {
		http.Error(w, "name and vnfd_id required", http.StatusBadRequest)
		return
	}
	s.deps.NFO.PutDesired(d)
	http.Redirect(w, r, "/nfo/", http.StatusSeeOther)
}

func (s *Server) handleNFODelete(w http.ResponseWriter, r *http.Request) {
	if s.deps.NFO == nil {
		http.Error(w, "NFO disabled", http.StatusServiceUnavailable)
		return
	}
	name := chi.URLParam(r, "name")
	s.deps.NFO.DeleteDesired(name)
	http.Redirect(w, r, "/nfo/", http.StatusSeeOther)
}

// ───── PM / FM / Logs / Config / Audit ─────────────────────────────

func (s *Server) handlePM(w http.ResponseWriter, _ *http.Request) {
	var rows []map[string]any
	var summary map[string]any
	if s.deps.OAM != nil {
		now := time.Now()
		totalSamples := 0
		activeRecent := 0
		for _, k := range s.deps.OAM.KPIs() {
			latest, prev := 0.0, 0.0
			latestAt := ""
			var minV, maxV, sumV float64
			vals := make([]float64, 0, len(k.Samples))
			for i, sm := range k.Samples {
				vals = append(vals, sm.Value)
				if i == 0 {
					minV, maxV = sm.Value, sm.Value
				} else {
					if sm.Value < minV {
						minV = sm.Value
					}
					if sm.Value > maxV {
						maxV = sm.Value
					}
				}
				sumV += sm.Value
			}
			if n := len(k.Samples); n > 0 {
				latest = k.Samples[n-1].Value
				latestAt = k.Samples[n-1].At.Format(time.RFC3339)
				if n >= 2 {
					prev = k.Samples[n-2].Value
				} else {
					prev = latest
				}
				if !k.Samples[n-1].At.Before(now.Add(-5 * time.Minute)) {
					activeRecent++
				}
			}
			delta := latest - prev
			avg := 0.0
			if len(vals) > 0 {
				avg = sumV / float64(len(vals))
			}
			rows = append(rows, map[string]any{
				"name":      k.Name,
				"latest":    formatNum(latest),
				"latest_at": latestAt,
				"samples":   len(k.Samples),
				"min":       formatNum(minV),
				"max":       formatNum(maxV),
				"avg":       formatNum(avg),
				"delta":     formatDelta(delta),
				"delta_pos": delta > 0,
				"delta_neg": delta < 0,
				"spark":     sparkline(vals),
			})
			totalSamples += len(k.Samples)
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i]["name"].(string) < rows[j]["name"].(string) })
		summary = map[string]any{
			"total":         len(rows),
			"samples_total": totalSamples,
			"active":        activeRecent,
			"snapped_at":    now.Format("15:04:05"),
		}
	}
	s.render(w, "pm.html", "pm", pongo2.Context{"kpis": rows, "summary": summary})
}

// formatNum trims trailing zeros so 12.000 → "12", 12.5 → "12.5".
func formatNum(v float64) string {
	if v == float64(int64(v)) {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', 2, 64)
}

func formatDelta(d float64) string {
	if d > 0 {
		return "+" + formatNum(d)
	}
	return formatNum(d)
}

// sparkline renders a unicode bar-glyph chart of `vals` (last 20).
func sparkline(vals []float64) string {
	const glyphs = "▁▂▃▄▅▆▇█"
	if len(vals) == 0 {
		return ""
	}
	tail := vals
	if len(tail) > 20 {
		tail = tail[len(tail)-20:]
	}
	minV, maxV := tail[0], tail[0]
	for _, v := range tail {
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	gl := []rune(glyphs)
	if maxV == minV {
		return strings.Repeat(string(gl[3]), len(tail))
	}
	var sb strings.Builder
	for _, v := range tail {
		idx := int(float64(len(gl)-1) * (v - minV) / (maxV - minV))
		if idx < 0 {
			idx = 0
		}
		if idx >= len(gl) {
			idx = len(gl) - 1
		}
		sb.WriteRune(gl[idx])
	}
	return sb.String()
}

func (s *Server) handleFM(w http.ResponseWriter, r *http.Request) {
	sev := r.URL.Query().Get("severity")
	var rows []map[string]any
	if s.deps.OAM != nil {
		for _, a := range s.deps.OAM.Alarms() {
			if sev != "" && a.Severity != sev {
				continue
			}
			rows = append(rows, map[string]any{
				"source":   a.Source,
				"type":     a.EventType,
				"severity": a.Severity,
				"cause":    a.Cause,
				"count":    a.Count,
				"first_at": a.FirstAt.Format(time.RFC3339),
				"last_at":  a.LastAt.Format(time.RFC3339),
			})
		}
		sort.Slice(rows, func(i, j int) bool {
			return rows[i]["last_at"].(string) > rows[j]["last_at"].(string)
		})
	}
	s.render(w, "fm.html", "fm", pongo2.Context{
		"alarms":     rows,
		"filter":     sev,
		"severities": []string{"", "critical", "major", "minor", "warning", "cleared"},
	})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	limit := s.cfg.LogDefaultEntries
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= s.cfg.LogMaxEntries {
			limit = n
		}
	}
	filterLayer := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("layer")))
	filterModule := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("module")))
	filterLevel := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("level")))
	filterGNBID := strings.TrimSpace(r.URL.Query().Get("gnb_id"))
	filterRunID := strings.TrimSpace(r.URL.Query().Get("run_id"))
	filterUE := strings.TrimSpace(r.URL.Query().Get("ue"))
	filterCorrelation := strings.TrimSpace(r.URL.Query().Get("correlation_id"))
	filterQuery := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	var rows []map[string]any
	layerSet := map[string]struct{}{}
	moduleSet := map[string]struct{}{}
	if s.deps.Logs != nil {
		for _, e := range s.deps.Logs.Tail(s.cfg.LogMaxEntries, time.Time{}) {
			layerSet[strings.ToLower(e.Layer)] = struct{}{}
			if filterLayer == "" || strings.EqualFold(e.Layer, filterLayer) {
				moduleSet[strings.ToLower(e.Module)] = struct{}{}
			}
			if filterLayer != "" && !strings.EqualFold(e.Layer, filterLayer) {
				continue
			}
			if filterModule != "" && !strings.EqualFold(e.Module, filterModule) {
				continue
			}
			if filterLevel != "" && e.Level != filterLevel {
				continue
			}
			if filterGNBID != "" && !strings.EqualFold(e.GNBID, filterGNBID) {
				continue
			}
			if filterRunID != "" && !strings.EqualFold(e.RunID, filterRunID) {
				continue
			}
			if filterUE != "" && !strings.EqualFold(e.UEID, filterUE) && !strings.EqualFold(e.RNTI, filterUE) &&
				!strings.EqualFold(e.RANUENGAPID, filterUE) && !strings.EqualFold(e.CUUEF1APID, filterUE) && !strings.EqualFold(e.DUUEF1APID, filterUE) {
				continue
			}
			if filterCorrelation != "" && !strings.EqualFold(e.CorrelationID, filterCorrelation) {
				continue
			}
			if filterQuery != "" && !strings.Contains(strings.ToLower(strings.Join([]string{
				e.Message, e.Service, e.Layer, e.Module, e.GNBID, e.RunID, e.CorrelationID, e.UEID, e.RNTI,
			}, " ")), filterQuery) {
				continue
			}
			rows = append(rows, map[string]any{
				"at": e.At.Format(time.RFC3339), "level": e.Level, "service": e.Service, "layer": e.Layer, "module": e.Module,
				"gnb_id": e.GNBID, "run_id": e.RunID, "correlation_id": e.CorrelationID,
				"cell_id": e.CellID, "ue_id": e.UEID, "rnti": e.RNTI,
				"ran_ue_ngap_id": e.RANUENGAPID, "cu_ue_f1ap_id": e.CUUEF1APID, "du_ue_f1ap_id": e.DUUEF1APID,
				"pdu_session_id": e.PDUSessionID, "srb_id": e.SRBID, "drb_id": e.DRBID, "message": e.Message,
			})
		}
	}
	if len(rows) > limit {
		rows = rows[:limit]
	}
	layers := make([]string, 0, len(layerSet))
	for layer := range layerSet {
		if layer != "" {
			layers = append(layers, layer)
		}
	}
	sort.Strings(layers)
	modules := make([]string, 0, len(moduleSet))
	for m := range moduleSet {
		modules = append(modules, m)
	}
	sort.Strings(modules)

	ctx := pongo2.Context{
		"entries":           rows,
		"local_config_name": s.deps.LocalConfigName,
		"limit":             limit,
		"filterLayer":       filterLayer,
		"filterModule":      filterModule,
		"filterLevel":       filterLevel,
		"filterGNBID":       filterGNBID,
		"filterRunID":       filterRunID,
		"filterUE":          filterUE,
		"filterCorrelation": filterCorrelation,
		"filterQuery":       filterQuery,
		"layers":            layers,
		"modules":           modules,
	}
	if s.deps.LogFile != nil {
		ctx["file_path"] = s.deps.LogFile.Path()
		ctx["file_size"] = s.deps.LogFile.Size()
	}
	s.render(w, "logs.html", "logs", ctx)
}

func (s *Server) handleConfig(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "config.html", "config", pongo2.Context{"config": s.deps.ConfigSummary})
}

func (s *Server) handleAudit(w http.ResponseWriter, _ *http.Request) {
	var rows []map[string]any
	if s.deps.OAM != nil {
		recs := s.deps.OAM.AuditRecords()
		sort.Slice(recs, func(i, j int) bool { return recs[i].At.After(recs[j].At) })
		for _, a := range recs {
			rows = append(rows, map[string]any{
				"at":      a.At.Format(time.RFC3339),
				"action":  a.Action,
				"actor":   a.Actor,
				"target":  a.Target,
				"outcome": a.Outcome,
				"detail":  a.Detail,
			})
		}
	}
	s.render(w, "audit.html", "audit", pongo2.Context{"records": rows})
}

// vnfInstanceRow projects a VnfInstance onto the O-Cloud and NFO tables.
func vnfInstanceRow(instance vnflcm.VnfInstance) map[string]any {
	name, description := "", ""
	if instance.VnfInstanceName != nil {
		name = *instance.VnfInstanceName
	}
	if instance.VnfInstanceDescription != nil {
		description = *instance.VnfInstanceDescription
	}
	state := string(instance.InstantiationState)
	if instance.InstantiatedVnfInfo != nil {
		state += " / " + string(instance.InstantiatedVnfInfo.VnfState)
	}
	return map[string]any{
		"id": instance.Id, "name": name, "vnfd_id": instance.VnfdId, "description": description, "state": state,
		"product": instance.VnfProductName + " " + instance.VnfSoftwareVersion,
	}
}
