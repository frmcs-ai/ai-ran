// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package a1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/mmt/mmt-studio-gnb/codecs/api/jsonschema/a1td"
	a1ei "github.com/mmt/mmt-studio-gnb/codecs/gen/a1/ei"
)

// EIJob is one enrichment information job an A1-EI Consumer created
// (A1AP clause 5.3.4.3) as this producer holds it. Status is the
// EiJobStatusObject value (A1TD clause 9.1: ENABLED when this producer
// delivers results for the job, DISABLED otherwise); a job starts
// DISABLED because no delivery function is bound to it until one
// enables it.
type EIJob struct {
	ID                    string          `json:"eiJobId"`
	TypeID                string          `json:"eiTypeId"`
	Definition            json.RawMessage `json:"jobDefinition"`
	ResultURI             string          `json:"jobResultUri"`
	StatusNotificationURI string          `json:"jobStatusNotificationUri,omitempty"`
	Status                string          `json:"eiJobStatus"`
	CreatedAt             time.Time       `json:"createdAt"`
	UpdatedAt             time.Time       `json:"updatedAt"`
	LastResultAt          time.Time       `json:"lastResultAt,omitempty"`
	LastResultErr         string          `json:"lastResultError,omitempty"`
}

type eiType struct {
	id                  string
	definitionSchema    map[string]any
	constraintsSchema   map[string]any
	statusSchema        map[string]any
	resultSchema        map[string]any
	definitionValidator *jsonschema.Schema
	resultValidator     *jsonschema.Schema
}

// notifyFn POSTs one JSON body to a consumer-given URI and requires 204.
type notifyFn func(ctx context.Context, uri string, body []byte) error

// EIProducer is the A1-EI Producer (A1AP clause 5.3): it offers the EI
// types it is configured with, holds the EI jobs consumers create, and
// delivers job status notifications and job results to the URIs the
// jobs carry.
type EIProducer struct {
	log       Logger
	notify    notifyFn
	stateFile string

	types map[string]*eiType

	mu   sync.RWMutex
	jobs map[string]*EIJob

	persistMu sync.Mutex
}

func newEIProducer(typeIDs []string, stateFile string, notify notifyFn, log Logger) (*EIProducer, error) {
	p := &EIProducer{log: log, notify: notify, stateFile: stateFile, types: map[string]*eiType{}, jobs: map[string]*EIJob{}}
	if len(typeIDs) == 0 {
		return p, nil
	}
	if stateFile == "" {
		return nil, errors.New("ei_state_file is required when ei_types is not empty")
	}
	commonID, commonRaw, err := a1td.CommonSchema()
	if err != nil {
		return nil, err
	}
	commonDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(commonRaw))
	if err != nil {
		return nil, fmt.Errorf("a1td common schema: %w", err)
	}
	for _, id := range typeIDs {
		definition, constraints, status, result, err := a1td.EISchemas(id)
		if err != nil {
			return nil, err
		}
		t := &eiType{id: id}
		for name, pair := range map[string]struct {
			raw  []byte
			into *map[string]any
		}{"definition": {definition, &t.definitionSchema}, "constraints": {constraints, &t.constraintsSchema}, "status": {status, &t.statusSchema}, "result": {result, &t.resultSchema}} {
			if err := json.Unmarshal(pair.raw, pair.into); err != nil {
				return nil, fmt.Errorf("a1td %s %s schema: %w", id, name, err)
			}
		}
		t.definitionValidator, err = compileWithCommon(commonID, commonDoc, definition, "https://schemas.o-ran.org/jsonschemas/a1td/"+strings.ToLower(id)+"/eijobdefinition")
		if err != nil {
			return nil, fmt.Errorf("a1td %s definition schema: %w", id, err)
		}
		t.resultValidator, err = compileWithCommon(commonID, commonDoc, result, "https://schemas.o-ran.org/jsonschemas/a1td/"+strings.ToLower(id)+"/eijobresult")
		if err != nil {
			return nil, fmt.Errorf("a1td %s result schema: %w", id, err)
		}
		p.types[id] = t
	}
	if err := p.loadState(); err != nil {
		return nil, fmt.Errorf("load ei_state_file: %w", err)
	}
	return p, nil
}

// compileWithCommon compiles one A1TD schema with the common data types
// schema resolvable under its $id. Schemas the document publishes
// without an $id are registered under fallbackID.
func compileWithCommon(commonID string, commonDoc any, raw []byte, fallbackID string) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	id := fallbackID
	if obj, ok := doc.(map[string]any); ok {
		if s, ok := obj["$id"].(string); ok && s != "" {
			id = s
		}
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(commonID, commonDoc); err != nil {
		return nil, err
	}
	if err := compiler.AddResource(id, doc); err != nil {
		return nil, err
	}
	return compiler.Compile(id)
}

// Types returns the offered EI type identifiers, sorted.
func (p *EIProducer) Types() []string {
	ids := make([]string, 0, len(p.types))
	for id := range p.types {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Jobs returns every EI job, sorted by identifier.
func (p *EIProducer) Jobs() []EIJob {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]EIJob, 0, len(p.jobs))
	for _, j := range p.jobs {
		out = append(out, *j)
	}
	sort.Slice(out, func(i, k int) bool { return out[i].ID < out[k].ID })
	return out
}

// SetJobStatus records the EiJobStatusObject value of a job (A1TD
// clause 9.1) as reported by the function delivering its results and,
// when it changed and the job carries a jobStatusNotificationUri, POSTs
// the EiJobStatusObject there (A1AP clause 5.3.4.8).
func (p *EIProducer) SetJobStatus(ctx context.Context, jobID string, status a1ei.EiJobStatusObjectEiJobStatus) error {
	if status != a1ei.ENABLED && status != a1ei.DISABLED {
		return fmt.Errorf("a1: eiJobStatus must be ENABLED or DISABLED, not %q", status)
	}
	p.mu.Lock()
	j, ok := p.jobs[jobID]
	if !ok {
		p.mu.Unlock()
		return fmt.Errorf("a1: EI job %q does not exist", jobID)
	}
	changed := j.Status != string(status)
	j.Status = string(status)
	j.UpdatedAt = time.Now().UTC()
	snapshot := *j
	p.mu.Unlock()
	if !changed {
		return nil
	}
	p.persistAsync()
	if snapshot.StatusNotificationURI == "" {
		return nil
	}
	body, _ := json.Marshal(a1ei.EiJobStatusObject{EiJobStatus: status})
	if err := p.notify(ctx, snapshot.StatusNotificationURI, body); err != nil {
		p.log.Warnf("[a1/ei] job %s status notification: %v", jobID, err)
		return err
	}
	return nil
}

// DeliverResult validates one EiResultObject against the job's type
// result schema and POSTs it to the job's jobResultUri (A1AP clause
// 5.3.5.2).
func (p *EIProducer) DeliverResult(ctx context.Context, jobID string, result json.RawMessage) error {
	p.mu.RLock()
	j, ok := p.jobs[jobID]
	var snapshot EIJob
	if ok {
		snapshot = *j
	}
	p.mu.RUnlock()
	if !ok {
		return fmt.Errorf("a1: EI job %q does not exist", jobID)
	}
	t := p.types[snapshot.TypeID]
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(result))
	if err != nil {
		return fmt.Errorf("a1: EI result is not JSON: %w", err)
	}
	if err := t.resultValidator.Validate(doc); err != nil {
		return fmt.Errorf("a1: EI result is not valid against the %s result schema: %w", snapshot.TypeID, err)
	}
	err = p.notify(ctx, snapshot.ResultURI, result)
	p.mu.Lock()
	if j, ok := p.jobs[jobID]; ok {
		j.LastResultAt = time.Now().UTC()
		j.LastResultErr = ""
		if err != nil {
			j.LastResultErr = err.Error()
		}
	}
	p.mu.Unlock()
	p.persistAsync()
	return err
}

// ───── State ──────────────────────────────────────────────────────

type eiPersisted struct {
	Jobs []EIJob `json:"jobs"`
}

func (p *EIProducer) loadState() error {
	raw, err := os.ReadFile(p.stateFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var st eiPersisted
	if err := json.Unmarshal(raw, &st); err != nil {
		return err
	}
	for i := range st.Jobs {
		j := st.Jobs[i]
		if _, ok := p.types[j.TypeID]; !ok {
			return fmt.Errorf("state carries a job of EI type %q which ei_types no longer lists", j.TypeID)
		}
		if j.Status != string(a1ei.ENABLED) && j.Status != string(a1ei.DISABLED) {
			return fmt.Errorf("job %s: eiJobStatus %q is not ENABLED or DISABLED", j.ID, j.Status)
		}
		p.jobs[j.ID] = &j
	}
	return nil
}

func (p *EIProducer) saveState() error {
	p.persistMu.Lock()
	defer p.persistMu.Unlock()
	raw, err := json.MarshalIndent(eiPersisted{Jobs: p.Jobs()}, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p.stateFile), ".a1-ei-state-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), p.stateFile)
}

func (p *EIProducer) persistAsync() {
	if p.stateFile == "" {
		return
	}
	go func() {
		if err := p.saveState(); err != nil {
			p.log.Warnf("[a1/ei] persist state: %v", err)
		}
	}()
}

// ───── A1-EI v1 resources (a1ei.ServerInterface) ─────────────────

// eiServer adapts the producer to the generated server interface.
type eiServer struct{ m *Manager }

func eiProblem(w http.ResponseWriter, status int, title, detail string) {
	st := float32(status)
	body, _ := json.Marshal(a1ei.ProblemDetails{Title: &title, Status: &st, Detail: &detail})
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func eiJSON(w http.ResponseWriter, code int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

// GetEitypes implements GET /eitypes (A1AP clause 5.3.3.2).
func (s eiServer) GetEitypes(w http.ResponseWriter, _ *http.Request) {
	eiJSON(w, http.StatusOK, s.m.ei.Types())
}

// GetEitypesEiTypeId implements GET /eitypes/{eiTypeId} (clause 5.3.3.3).
func (s eiServer) GetEitypesEiTypeId(w http.ResponseWriter, _ *http.Request, eiTypeId a1ei.EiTypeId) {
	t, ok := s.m.ei.types[eiTypeId]
	if !ok {
		eiProblem(w, http.StatusNotFound, "Not Found", "EI type "+eiTypeId+" is not offered")
		return
	}
	definition, constraints, status, result := a1ei.JsonSchema(t.definitionSchema), a1ei.JsonSchema(t.constraintsSchema), a1ei.JsonSchema(t.statusSchema), a1ei.JsonSchema(t.resultSchema)
	eiJSON(w, http.StatusOK, a1ei.EiTypeObject{EiJobDefinitionSchema: &definition, EiJobConstraintsSchema: &constraints, EiJobStatusSchema: &status, EiJobResultSchema: &result})
}

// GetEijobs implements GET /eijobs (clause 5.3.4.2), optionally
// filtered by eiTypeId.
func (s eiServer) GetEijobs(w http.ResponseWriter, _ *http.Request, params a1ei.GetEijobsParams) {
	if params.EiTypeId != nil {
		if _, ok := s.m.ei.types[*params.EiTypeId]; !ok {
			eiProblem(w, http.StatusNotFound, "Not Found", "EI type "+*params.EiTypeId+" is not offered")
			return
		}
	}
	ids := []string{}
	for _, j := range s.m.ei.Jobs() {
		if params.EiTypeId == nil || j.TypeID == *params.EiTypeId {
			ids = append(ids, j.ID)
		}
	}
	eiJSON(w, http.StatusOK, ids)
}

// PutEijobsEiJobId implements PUT /eijobs/{eiJobId} (clauses 5.3.4.3
// create and 5.3.4.4 update): the job definition must be valid against
// the EI type's job definition schema.
func (s eiServer) PutEijobsEiJobId(w http.ResponseWriter, r *http.Request, eiJobId a1ei.EiJobId) {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		eiProblem(w, http.StatusBadRequest, "Bad Request", "the EI job object must be sent as application/json")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.m.cfg.StatusCallbackMaxBodyBytes))
	if err != nil {
		eiProblem(w, http.StatusBadRequest, "Bad Request", "reading the EI job object: "+err.Error())
		return
	}
	var job a1ei.EiJobObject
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&job); err != nil {
		eiProblem(w, http.StatusBadRequest, "Bad Request", "the EI job object is not valid: "+err.Error())
		return
	}
	t, ok := s.m.ei.types[job.EiTypeId]
	if !ok {
		eiProblem(w, http.StatusNotFound, "Not Found", "EI type "+job.EiTypeId+" is not offered")
		return
	}
	if job.JobResultUri == "" {
		eiProblem(w, http.StatusBadRequest, "Bad Request", "jobResultUri is required")
		return
	}
	definition, err := json.Marshal(job.JobDefinition)
	if err != nil {
		eiProblem(w, http.StatusBadRequest, "Bad Request", "jobDefinition: "+err.Error())
		return
	}
	doc, _ := jsonschema.UnmarshalJSON(bytes.NewReader(definition))
	if err := t.definitionValidator.Validate(doc); err != nil {
		eiProblem(w, http.StatusBadRequest, "Bad Request", "jobDefinition is not valid against the "+job.EiTypeId+" job definition schema: "+err.Error())
		return
	}
	now := time.Now().UTC()
	p := s.m.ei
	p.mu.Lock()
	existing, updating := p.jobs[eiJobId]
	if updating && existing.TypeID != job.EiTypeId {
		p.mu.Unlock()
		eiProblem(w, http.StatusConflict, "Conflict", "EI job "+eiJobId+" exists with EI type "+existing.TypeID)
		return
	}
	j := &EIJob{ID: eiJobId, TypeID: job.EiTypeId, Definition: definition, ResultURI: job.JobResultUri, UpdatedAt: now, Status: string(a1ei.DISABLED), CreatedAt: now}
	if job.JobStatusNotificationUri != nil {
		j.StatusNotificationURI = *job.JobStatusNotificationUri
	}
	if updating {
		j.Status, j.CreatedAt, j.LastResultAt, j.LastResultErr = existing.Status, existing.CreatedAt, existing.LastResultAt, existing.LastResultErr
	}
	p.jobs[eiJobId] = j
	p.mu.Unlock()
	p.persistAsync()
	s.m.log.Infof("[a1/ei] job %s type=%s %s", eiJobId, job.EiTypeId, map[bool]string{true: "updated", false: "created"}[updating])
	if updating {
		eiJSON(w, http.StatusOK, job)
		return
	}
	w.Header().Set("Location", r.URL.Path)
	eiJSON(w, http.StatusCreated, job)
}

// GetEijobsEiJobId implements GET /eijobs/{eiJobId} (clause 5.3.4.5).
func (s eiServer) GetEijobsEiJobId(w http.ResponseWriter, _ *http.Request, eiJobId a1ei.EiJobId) {
	p := s.m.ei
	p.mu.RLock()
	j, ok := p.jobs[eiJobId]
	var out a1ei.EiJobObject
	if ok {
		out = a1ei.EiJobObject{EiTypeId: j.TypeID, JobResultUri: j.ResultURI}
		_ = json.Unmarshal(j.Definition, &out.JobDefinition)
		if j.StatusNotificationURI != "" {
			uri := j.StatusNotificationURI
			out.JobStatusNotificationUri = &uri
		}
	}
	p.mu.RUnlock()
	if !ok {
		eiProblem(w, http.StatusNotFound, "Not Found", "EI job "+eiJobId+" does not exist")
		return
	}
	eiJSON(w, http.StatusOK, out)
}

// DeleteEijobsEiJobId implements DELETE /eijobs/{eiJobId} (clause 5.3.4.6).
func (s eiServer) DeleteEijobsEiJobId(w http.ResponseWriter, _ *http.Request, eiJobId a1ei.EiJobId) {
	p := s.m.ei
	p.mu.Lock()
	_, ok := p.jobs[eiJobId]
	delete(p.jobs, eiJobId)
	p.mu.Unlock()
	if !ok {
		eiProblem(w, http.StatusNotFound, "Not Found", "EI job "+eiJobId+" does not exist")
		return
	}
	p.persistAsync()
	w.WriteHeader(http.StatusNoContent)
}

// GetEijobsEiJobIdStatus implements GET /eijobs/{eiJobId}/status
// (clause 5.3.4.7).
func (s eiServer) GetEijobsEiJobIdStatus(w http.ResponseWriter, _ *http.Request, eiJobId a1ei.EiJobId) {
	p := s.m.ei
	p.mu.RLock()
	j, ok := p.jobs[eiJobId]
	var status string
	if ok {
		status = j.Status
	}
	p.mu.RUnlock()
	if !ok {
		eiProblem(w, http.StatusNotFound, "Not Found", "EI job "+eiJobId+" does not exist")
		return
	}
	eiJSON(w, http.StatusOK, a1ei.EiJobStatusObject{EiJobStatus: a1ei.EiJobStatusObjectEiJobStatus(status)})
}

// EITypes returns the EI type identifiers the A1-EI Producer offers
// (empty before Start).
func (m *Manager) EITypes() []string {
	if m.ei == nil {
		return nil
	}
	return m.ei.Types()
}

// EIJobs returns the EI jobs the A1-EI Producer holds (empty before Start).
func (m *Manager) EIJobs() []EIJob {
	if m.ei == nil {
		return nil
	}
	return m.ei.Jobs()
}
