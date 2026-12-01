// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
	"golang.org/x/crypto/ssh"
)

type topologyRuntimeStub struct {
	mu        sync.Mutex
	err       error
	revisions []uint64
}

func (r *topologyRuntimeStub) Reconcile(_ context.Context, document topology.Document) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.revisions = append(r.revisions, document.Revision)
	return r.err
}

func (r *topologyRuntimeStub) setError(err error) {
	r.mu.Lock()
	r.err = err
	r.mu.Unlock()
}

func TestTopologyAdapterReportsDurablePendingRevisionAndRecovers(t *testing.T) {
	store := topology.NewStore(filepath.Join(t.TempDir(), "topology.json"))
	runtime := &topologyRuntimeStub{err: errors.New("collector rejected credentials")}
	adapter := &TopologyAdapter{
		Store: store, Runtime: runtime, ProcessContext: context.Background(), Timeout: time.Second,
	}
	gnb := topology.GNB{
		DeploymentManagerID: "host-1", VnfdID: "test-package", DesiredRunState: topology.DesiredStopped,
		ID: "123", IDLength: 22, Label: "draft", Lifecycle: topology.LifecycleDraft,
		PLMNs: []topology.PLMN{}, CUUPComponents: []string{}, DUComponents: []string{}, RICComponents: []string{},
	}

	document, err := adapter.ApplyGNB(0, gnb, nil)
	var pending *TopologyConvergencePendingError
	if !errors.As(err, &pending) || pending.Revision != 1 {
		t.Fatalf("ApplyGNB error=%v, pending=%#v", err, pending)
	}
	if document.Revision != 1 || store.Snapshot().Revision != 1 {
		t.Fatalf("durable revision was lost: result=%d store=%d", document.Revision, store.Snapshot().Revision)
	}
	status := adapter.ConvergenceStatus()
	if !status.Pending || status.DesiredRevision != 1 || status.ConvergedRevision != 0 || status.LastError == "" || status.LastAttemptAt.IsZero() {
		t.Fatalf("pending status=%+v", status)
	}

	runtime.setError(nil)
	if err := adapter.ReconcileCurrent(); err != nil {
		t.Fatalf("ReconcileCurrent: %v", err)
	}
	status = adapter.ConvergenceStatus()
	if status.Pending || status.DesiredRevision != 1 || status.ConvergedRevision != 1 || status.LastError != "" {
		t.Fatalf("recovered status=%+v", status)
	}
}

func TestTopologyAdapterRejectsActiveTopologyWithoutRuntime(t *testing.T) {
	root := t.TempDir()
	store := topology.NewStore(filepath.Join(root, "topology.json"))
	adapter := &TopologyAdapter{Store: store, ProcessContext: context.Background(), Timeout: time.Second}
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshKey, err := ssh.NewPublicKey(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	hostKey := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshKey)))
	component := func(id string, role topology.Role) topology.Component {
		return topology.Component{
			ID: id, Role: role,
			ExpectedFunction: topology.ManagedFunctionIdentity{ManagedElementID: "me-" + id, FunctionID: "1"},
			O1: topology.O1Endpoint{
				Address: "127.0.0.1:830", Username: "netconf", AuthMode: topology.AuthPasswordFile,
				PasswordFile: filepath.Join(root, id+".password"), HostKey: hostKey,
			},
			Observability: topology.ObservabilityEndpoint{
				Scope: topology.ScopeGNB, SnapshotURL: "http://127.0.0.1:9080/" + id + "/observability",
				EffectiveConfigURL:      "http://127.0.0.1:9080/" + id + "/effective-config",
				EffectiveConfigInstance: id, AuthMode: topology.ObservabilityAuthNone,
			},
			LocalOperator: topology.LocalOperatorEndpoint{
				URL:                       "http://127.0.0.1:9080/local-config/",
				MaintenanceCredentialFile: filepath.Join(root, id+".maintenance"),
			},
		}
	}
	components := []topology.Component{
		component("cp-1", topology.RoleOCUCP), component("up-1", topology.RoleOCUUP), component("du-1", topology.RoleODU),
	}
	active := topology.GNB{
		ID: "123", IDLength: 22, Lifecycle: topology.LifecycleActive,
		DeploymentManagerID: "host-1", VnfdID: "test-package", DesiredRunState: topology.DesiredRunning,
		PLMNs:         []topology.PLMN{{MCC: "001", MNC: "01"}},
		CUCPComponent: "cp-1", CUUPComponents: []string{"up-1"}, DUComponents: []string{"du-1"}, RICComponents: []string{},
	}
	document, err := adapter.ApplyGNB(0, active, components)
	var pending *TopologyConvergencePendingError
	if !errors.As(err, &pending) || !strings.Contains(err.Error(), "active topology requires") {
		t.Fatalf("missing-runtime error=%v", err)
	}
	if document.Revision != 1 || store.Snapshot().Revision != 1 || !adapter.ConvergenceStatus().Pending {
		t.Fatalf("valid desired graph was not durably marked pending: document=%+v status=%+v", document, adapter.ConvergenceStatus())
	}
}

var _ TopologyDep = (*TopologyAdapter)(nil)
var _ TopologyConvergenceDep = (*TopologyAdapter)(nil)
