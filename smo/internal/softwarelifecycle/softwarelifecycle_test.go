// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package softwarelifecycle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func validRequest(executionID string, targets ...string) DispatchRequest {
	now := time.Now().UTC()
	digest := "sha256:" + string(bytes.Repeat([]byte{'a'}, 64))
	manifest := ReleaseManifest{SchemaVersion: ReleaseManifestSchema, ID: "release-1", Version: "1.0.0", Product: "mmt-gnb", CreatedAt: now.Format(time.RFC3339), CreatedBy: "builder", Artifacts: []Artifact{{Name: "odu", Role: "du", Kind: "archive", URI: "https://artifacts.example/odu.tar.gz", Digest: digest, Signature: SignatureRef{Kind: "cosign-bundle", URI: "https://artifacts.example/odu.bundle", SHA256: digest}, SBOM: EvidenceRef{URI: "https://artifacts.example/odu.sbom", SHA256: digest}, Provenance: EvidenceRef{URI: "https://artifacts.example/odu.provenance", SHA256: digest}, ConfigSchema: "mmt.odu-config.v1", StateSchema: "mmt.odu-state.v1", SourceCommit: "0123456789abcdef", PatchSetSHA256: digest}}, Specs: []SpecEvidence{{Document: "TS 38.331", Version: "local", RepoPath: "specs/3gpp/38331.pdf", SHA256: digest}}}
	plan := DeploymentPlan{SchemaVersion: DeploymentPlanSchema, ID: "plan-1", ManifestID: manifest.ID, ExecutorID: "aws-smo", Targets: []Target{{Kind: "gnb", DomainID: "aws-east-1", IDs: targets}}, Window: MaintenanceWindow{NotBefore: now.Add(-time.Minute).Format(time.RFC3339), NotAfter: now.Add(time.Hour).Format(time.RFC3339)}, Rollout: RolloutPolicy{CanaryCount: 1, WaveSize: 1, MaxParallel: 1, AutoPromote: true}, Gates: GatePolicy{RequirePreflight: true, RequireSnapshot: true, Interfaces: []string{"F1"}, RequireOneUE: true, SoakSeconds: 1, MaxErrorRate: 0.01, MaxActiveFaults: 0}, Rollback: RollbackPolicy{OnGateFailure: true, RestoreSnapshot: false, DeadlineSeconds: 30}, ChangeRef: "CHG-1", CreatedBy: "operator-a", CreatedAt: now.Format(time.RFC3339), Approval: &Approval{ApprovedBy: "operator-b", ApprovedAt: now.Format(time.RFC3339), Reason: "test"}}
	return DispatchRequest{SchemaVersion: DispatchSchema, ExecutionID: executionID, Manifest: manifest, Plan: plan}
}

type fakeInstaller struct {
	mu            sync.Mutex
	failObserve   bool
	rollbackCount int
}

func (*fakeInstaller) Preflight(context.Context, ReleaseManifest) error { return nil }
func (*fakeInstaller) Snapshot(context.Context, ReleaseManifest) ([]ComponentSnapshot, error) {
	return []ComponentSnapshot{{Role: "du", PreviousTarget: "/old", ConfigDigests: map[string]string{"/config": "hash"}}}, nil
}
func (*fakeInstaller) Stage(context.Context, ReleaseManifest) error { return nil }
func (*fakeInstaller) Activate(context.Context, ReleaseManifest) ([]InstalledComponent, error) {
	return []InstalledComponent{{Role: "du", Version: "1.0.0", Digest: "sha256:" + string(bytes.Repeat([]byte{'a'}, 64))}}, nil
}
func (f *fakeInstaller) Rollback(context.Context, ReleaseManifest, []ComponentSnapshot) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rollbackCount++
	return nil
}
func (f *fakeInstaller) Observe(context.Context, GatePolicy) (GateObservation, error) {
	if f.failObserve {
		return GateObservation{}, errors.New("injected gate failure")
	}
	return GateObservation{SchemaVersion: GateObservationSchema, ObservedAt: time.Now().UTC().Format(time.RFC3339), Healthy: true, Interface: "F1", ActiveUEs: 1}, nil
}

func testStore(t *testing.T) *Store {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func waitState(t *testing.T, status func() (ExecutorStatus, error), wanted string) ExecutorStatus {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		current, err := status()
		if err != nil {
			t.Fatal(err)
		}
		if current.State == wanted {
			return current
		}
		time.Sleep(10 * time.Millisecond)
	}
	current, _ := status()
	t.Fatalf("state=%s want=%s", current.State, wanted)
	return current
}

func TestLocalAgentRollsBackOnGateFailure(t *testing.T) {
	installer := &fakeInstaller{failObserve: true}
	loaded := LoadedAgentPolicy{Policy: AgentPolicy{AgentID: "host-1", DomainID: "aws-east-1", TargetID: "12347"}, ProbeInterval: time.Millisecond}
	agent, err := NewLocalAgent(loaded, testStore(t), installer)
	if err != nil {
		t.Fatal(err)
	}
	request := validRequest("execution-1", "12347")
	if _, err := agent.Dispatch(request); err != nil {
		t.Fatal(err)
	}
	waitState(t, func() (ExecutorStatus, error) { return agent.Status(request.ExecutionID) }, "ROLLED_BACK")
	installer.mu.Lock()
	defer installer.mu.Unlock()
	if installer.rollbackCount != 1 {
		t.Fatalf("rollback count=%d want=1", installer.rollbackCount)
	}
}

func TestDispatchIdempotencyRejectsDifferentRequest(t *testing.T) {
	loaded := LoadedAgentPolicy{Policy: AgentPolicy{AgentID: "host-1", DomainID: "aws-east-1", TargetID: "12347"}, ProbeInterval: time.Millisecond}
	agent, _ := NewLocalAgent(loaded, testStore(t), &fakeInstaller{})
	request := validRequest("execution-1", "12347")
	first, err := agent.Dispatch(request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := agent.Dispatch(request)
	if err != nil {
		t.Fatal(err)
	}
	if first.ExternalRef != second.ExternalRef {
		t.Fatal("idempotent replay changed the execution reference")
	}
	changed := request
	changed.Manifest.Version = "1.0.1"
	if _, err := agent.Dispatch(changed); err == nil {
		t.Fatal("idempotency key accepted a different request")
	}
	if _, err := agent.Control(request.ExecutionID, "abort"); err != nil {
		t.Fatal(err)
	}
	waitState(t, func() (ExecutorStatus, error) { return agent.Status(request.ExecutionID) }, "ABORTED")
}

type fakeTargetExecutor struct {
	mu         sync.Mutex
	dispatched []string
}

func (f *fakeTargetExecutor) Dispatch(_ context.Context, request DispatchRequest) (ExecutorStatus, error) {
	target := request.Plan.Targets[0].IDs[0]
	f.mu.Lock()
	f.dispatched = append(f.dispatched, target)
	f.mu.Unlock()
	return ExecutorStatus{SchemaVersion: ExecutionSchema, ExternalRef: request.ExecutionID, State: "COMPLETED", Events: []ExecutionEvent{}}, nil
}
func (*fakeTargetExecutor) Status(_ context.Context, reference string) (ExecutorStatus, error) {
	return ExecutorStatus{SchemaVersion: ExecutionSchema, ExternalRef: reference, State: "COMPLETED", Events: []ExecutionEvent{}}, nil
}
func (*fakeTargetExecutor) Control(_ context.Context, reference, action string) (ExecutorStatus, error) {
	state := "ROLLED_BACK"
	if action == "abort" {
		state = "ABORTED"
	}
	return ExecutorStatus{SchemaVersion: ExecutionSchema, ExternalRef: reference, State: state, Events: []ExecutionEvent{}}, nil
}
func (*fakeTargetExecutor) Inventory(context.Context) ([]SoftwareInventoryItem, error) {
	return []SoftwareInventoryItem{}, nil
}

func TestCoordinatorCanaryRequiresExplicitPromotion(t *testing.T) {
	executor := &fakeTargetExecutor{}
	config := LoadedCoordinatorConfig{Config: CoordinatorConfig{DomainID: "aws-east-1", Agents: []CoordinatorAgent{{ID: "host-1", TargetIDs: []string{"12347", "12348"}}}}, Limits: ParsedLimits{Poll: time.Millisecond}}
	coordinator, err := NewCoordinator(config, testStore(t), map[string]TargetExecutor{"host-1": executor})
	if err != nil {
		t.Fatal(err)
	}
	request := validRequest("execution-1", "12347", "12348")
	request.Plan.Rollout.AutoPromote = false
	if _, err := coordinator.Dispatch(request); err != nil {
		t.Fatal(err)
	}
	waitState(t, func() (ExecutorStatus, error) { return coordinator.Status(request.ExecutionID) }, "PAUSED")
	executor.mu.Lock()
	if len(executor.dispatched) != 1 || executor.dispatched[0] != "12347" {
		t.Fatalf("canary dispatches=%v", executor.dispatched)
	}
	executor.mu.Unlock()
	if _, err := coordinator.Control(request.ExecutionID, "promote"); err != nil {
		t.Fatal(err)
	}
	waitState(t, func() (ExecutorStatus, error) { return coordinator.Status(request.ExecutionID) }, "COMPLETED")
	executor.mu.Lock()
	defer executor.mu.Unlock()
	if len(executor.dispatched) != 2 || executor.dispatched[1] != "12348" {
		t.Fatalf("promoted dispatches=%v", executor.dispatched)
	}
}

type controlledExecutor struct {
	mu     sync.Mutex
	states map[string]string
}

func (f *controlledExecutor) Dispatch(_ context.Context, request DispatchRequest) (ExecutorStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.states[request.ExecutionID] = "PROGRESSING"
	return ExecutorStatus{SchemaVersion: ExecutionSchema, ExternalRef: request.ExecutionID, State: "PROGRESSING", Events: []ExecutionEvent{}}, nil
}
func (f *controlledExecutor) Status(_ context.Context, reference string) (ExecutorStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return ExecutorStatus{SchemaVersion: ExecutionSchema, ExternalRef: reference, State: f.states[reference], Events: []ExecutionEvent{}}, nil
}
func (f *controlledExecutor) Control(_ context.Context, reference, action string) (ExecutorStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state := "ROLLED_BACK"
	if action == "abort" {
		state = "ABORTED"
	}
	f.states[reference] = state
	return ExecutorStatus{SchemaVersion: ExecutionSchema, ExternalRef: reference, State: state, Events: []ExecutionEvent{}}, nil
}
func (*controlledExecutor) Inventory(context.Context) ([]SoftwareInventoryItem, error) {
	return []SoftwareInventoryItem{}, nil
}

func TestCoordinatorOperatorRollbackDoesNotFailOnAlreadyRolledBackAgent(t *testing.T) {
	executor := &controlledExecutor{states: map[string]string{}}
	config := LoadedCoordinatorConfig{Config: CoordinatorConfig{DomainID: "aws-east-1", Agents: []CoordinatorAgent{{ID: "host-1", TargetIDs: []string{"12347"}}}}, Limits: ParsedLimits{Poll: time.Millisecond}}
	coordinator, err := NewCoordinator(config, testStore(t), map[string]TargetExecutor{"host-1": executor})
	if err != nil {
		t.Fatal(err)
	}
	request := validRequest("execution-rollback", "12347")
	if _, err := coordinator.Dispatch(request); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		record, _ := coordinator.store.Execution(request.ExecutionID)
		if len(record.TargetRefs) == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	record, _ := coordinator.store.Execution(request.ExecutionID)
	if len(record.TargetRefs) != 1 {
		t.Fatal("local target was not dispatched before rollback")
	}
	if _, err := coordinator.Control(request.ExecutionID, "rollback"); err != nil {
		t.Fatal(err)
	}
	waitState(t, func() (ExecutorStatus, error) { return coordinator.Status(request.ExecutionID) }, "ROLLED_BACK")
}

func TestHTTPRequiresBearerAndMatchingIdempotencyKey(t *testing.T) {
	loaded := LoadedAgentPolicy{Policy: AgentPolicy{AgentID: "host-1", DomainID: "aws-east-1", TargetID: "12347"}, ProbeInterval: time.Hour}
	agent, _ := NewLocalAgent(loaded, testStore(t), &fakeInstaller{})
	handler := Handler{Executor: agent, BearerToken: string(bytes.Repeat([]byte{'x'}, 32)), MaxBodyBytes: 1 << 20}
	body, _ := json.Marshal(validRequest("execution-1", "12347"))
	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodPost, "/api/v1/software-releases/executions", bytes.NewReader(body)))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status=%d", unauthorized.Code)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/software-releases/executions", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+string(bytes.Repeat([]byte{'x'}, 32)))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "wrong")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("idempotency mismatch status=%d", response.Code)
	}
}

func TestTarExtractionRejectsSymbolicLinks(t *testing.T) {
	archivePath := filepath.Join(t.TempDir(), "bad.tar.gz")
	file, _ := os.Create(archivePath)
	zipped := gzip.NewWriter(file)
	writer := tar.NewWriter(zipped)
	_ = writer.WriteHeader(&tar.Header{Name: "escape", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd", Mode: 0o777})
	_ = writer.Close()
	_ = zipped.Close()
	_ = file.Close()
	if err := extractTarGzip(archivePath, t.TempDir()); err == nil {
		t.Fatal("symbolic-link archive entry was accepted")
	}
}

func TestStoreRejectsSymbolicLinkState(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.json")
	if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "state.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}
	if _, err := OpenStore(link); err == nil {
		t.Fatal("symbolic-link state file was accepted")
	}
}
