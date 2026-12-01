// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package topology

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestStoreApplyPersistsAndLoadsCompleteTransaction(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "topology.json")
	store := NewStore(filePath)
	document := validDocument(t)

	applied, err := store.ApplyGNB(0, document.GNBs[0], document.Components)
	if err != nil {
		t.Fatalf("ApplyGNB: %v", err)
	}
	if applied.Revision != 1 || len(applied.GNBs) != 1 || len(applied.Components) != 4 {
		t.Fatalf("unexpected applied document: %+v", applied)
	}
	if applied.Components[0].ID != "cp-1" || applied.Components[1].ID != "du-1" {
		t.Fatalf("components not canonicalized: %+v", applied.Components)
	}

	// Returned documents and snapshots cannot mutate store-owned slices.
	applied.GNBs[0].DUComponents[0] = "tampered"
	snapshot := store.Snapshot()
	if snapshot.GNBs[0].DUComponents[0] != "du-1" {
		t.Fatalf("caller mutated store snapshot: %+v", snapshot.GNBs[0])
	}

	reloaded := NewStore(filePath)
	if err := reloaded.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := reloaded.Snapshot(); !reflect.DeepEqual(got, snapshot) {
		t.Fatalf("reloaded document differs\n got: %#v\nwant: %#v", got, snapshot)
	}
}

func TestStoreMutationFailuresLeaveMemoryAndDiskUnchanged(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "topology.json")
	store := NewStore(filePath)
	document := validDocument(t)
	if _, err := store.ApplyGNB(0, document.GNBs[0], document.Components); err != nil {
		t.Fatal(err)
	}
	wantSnapshot := store.Snapshot()
	wantBody, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatal(err)
	}

	changed := document.GNBs[0]
	changed.Label = "stale write"
	_, err = store.ApplyGNB(0, changed, nil)
	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale ApplyGNB error = %v", err)
	}
	var conflict *RevisionConflictError
	if !errors.As(err, &conflict) || conflict.Expected != 0 || conflict.Actual != 1 {
		t.Fatalf("conflict detail = %#v", conflict)
	}
	assertStoreUnchanged(t, store, filePath, wantSnapshot, wantBody)

	changed = document.GNBs[0]
	changed.ID = "012347"
	if _, err := store.ApplyGNB(1, changed, nil); err == nil {
		t.Fatal("invalid topology mutation accepted")
	}
	assertStoreUnchanged(t, store, filePath, wantSnapshot, wantBody)

	duplicate := []Component{document.Components[0], document.Components[0]}
	if _, err := store.ApplyGNB(1, document.GNBs[0], duplicate); err == nil || !strings.Contains(err.Error(), "duplicated in mutation") {
		t.Fatalf("duplicate batch error = %v", err)
	}
	assertStoreUnchanged(t, store, filePath, wantSnapshot, wantBody)
}

func TestStoreApplyReplacesExclusiveComponentsAndRetainsRIC(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "topology.json")
	store := NewStore(filePath)
	document := validDocument(t)
	if _, err := store.ApplyGNB(0, document.GNBs[0], document.Components); err != nil {
		t.Fatal(err)
	}

	replacement := document.GNBs[0]
	replacement.CUCPComponent = "cp-new"
	replacement.CUUPComponents = []string{"up-new"}
	replacement.DUComponents = []string{"du-new"}
	components := make([]Component, 0, 3)
	for _, component := range document.Components {
		switch component.Role {
		case RoleOCUCP:
			component.ID = replacement.CUCPComponent
		case RoleOCUUP:
			component.ID = replacement.CUUPComponents[0]
		case RoleODU:
			component.ID = replacement.DUComponents[0]
		default:
			continue
		}
		components = append(components, component)
	}

	applied, err := store.ApplyGNB(1, replacement, components)
	if err != nil {
		t.Fatalf("ApplyGNB replacement: %v", err)
	}
	if applied.Revision != 2 || len(applied.Components) != 4 {
		t.Fatalf("unexpected replacement result: %+v", applied)
	}
	wantIDs := []string{"cp-new", "du-new", "ric-1", "up-new"}
	for i, want := range wantIDs {
		if applied.Components[i].ID != want {
			t.Fatalf("components[%d].id = %q, want %q; inventory = %+v", i, applied.Components[i].ID, want, applied.Components)
		}
	}
	if got := applied.GNBs[0].RICComponents; len(got) != 1 || got[0] != "ric-1" {
		t.Fatalf("shared RIC relationship changed: %+v", got)
	}
}

func TestStoreDeleteRemovesExclusiveComponentsAndRetainsRIC(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "topology.json")
	store := NewStore(filePath)
	document := validDocument(t)
	if _, err := store.ApplyGNB(0, document.GNBs[0], document.Components); err != nil {
		t.Fatal(err)
	}

	deleted, err := store.DeleteGNB(1, "12347")
	if err != nil {
		t.Fatalf("DeleteGNB: %v", err)
	}
	if deleted.Revision != 2 || len(deleted.GNBs) != 0 {
		t.Fatalf("unexpected delete result: %+v", deleted)
	}
	if len(deleted.Components) != 1 || deleted.Components[0].ID != "ric-1" {
		t.Fatalf("delete retained wrong component inventory: %+v", deleted.Components)
	}

	reloaded := NewStore(filePath)
	if err := reloaded.Load(); err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Snapshot(); !reflect.DeepEqual(got, deleted) {
		t.Fatalf("delete not persisted: got %#v, want %#v", got, deleted)
	}
	if _, err := store.DeleteGNB(2, "12347"); !errors.Is(err, ErrGNBNotFound) {
		t.Fatalf("missing DeleteGNB error = %v", err)
	}
	if store.Snapshot().Revision != 2 {
		t.Fatal("failed deletion advanced revision")
	}
}

func TestStoreLoadIsStrictAndNonDestructive(t *testing.T) {
	basePath := filepath.Join(t.TempDir(), "base.json")
	base := NewStore(basePath)
	document := validDocument(t)
	if _, err := base.ApplyGNB(0, document.GNBs[0], document.Components); err != nil {
		t.Fatal(err)
	}
	validBody, err := os.ReadFile(basePath)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		body string
		want string
	}{
		{
			name: "unknown field",
			body: strings.Replace(string(validBody), "\"revision\": 1,", "\"revision\": 1,\n  \"unknown\": true,", 1),
			want: "unknown field",
		},
		{
			name: "duplicate key",
			body: strings.Replace(string(validBody), "\"revision\": 1,", "\"revision\": 1,\n  \"revision\": 1,", 1),
			want: "duplicate JSON key",
		},
		{
			name: "trailing value",
			body: string(validBody) + "{}",
			want: "multiple JSON values",
		},
		{
			name: "wrong schema",
			body: strings.Replace(string(validBody), CurrentSchemaVersion, "mmt.smo.topology/v0", 1),
			want: "schema_version",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			filePath := filepath.Join(t.TempDir(), "topology.json")
			if err := os.WriteFile(filePath, []byte(test.body), 0o600); err != nil {
				t.Fatal(err)
			}
			store := NewStore(filePath)
			before := store.Snapshot()
			err := store.Load()
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Load error = %v; want substring %q", err, test.want)
			}
			if after := store.Snapshot(); !reflect.DeepEqual(after, before) {
				t.Fatalf("failed Load mutated store: got %#v, want %#v", after, before)
			}
		})
	}
}

func TestStorePersistenceFailureDoesNotPublishMutation(t *testing.T) {
	directoryAsFile := t.TempDir()
	store := NewStore(directoryAsFile)
	document := validDocument(t)
	if _, err := store.ApplyGNB(0, document.GNBs[0], document.Components); err == nil {
		t.Fatal("persistence failure not reported")
	}
	if got := store.Snapshot(); got.Revision != 0 || len(got.GNBs) != 0 || len(got.Components) != 0 {
		t.Fatalf("failed persistence published mutation: %+v", got)
	}
}

func TestStoreRejectsRevisionWrap(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "topology.json"))
	store.document.Revision = math.MaxUint64
	document := validDocument(t)
	if _, err := store.ApplyGNB(math.MaxUint64, document.GNBs[0], document.Components); !errors.Is(err, ErrRevisionExhausted) {
		t.Fatalf("revision exhaustion error = %v", err)
	}
}

func assertStoreUnchanged(t *testing.T, store *Store, filePath string, wantSnapshot Document, wantBody []byte) {
	t.Helper()
	if got := store.Snapshot(); !reflect.DeepEqual(got, wantSnapshot) {
		t.Fatalf("store changed after failed mutation\n got: %#v\nwant: %#v", got, wantSnapshot)
	}
	gotBody, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotBody, wantBody) {
		t.Fatal("persisted document changed after failed mutation")
	}
}
