// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/mmt/mmt-studio-gnb/smo/internal/deploymentmanager"
	"github.com/mmt/mmt-studio-gnb/smo/internal/intent"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

const day0TestO1Template = `{
  "_3gpp-common-managed-element:ManagedElement": [{
    "id": "o-du-1",
    "_3gpp-nr-nrm-gnbdufunction:GNBDUFunction": [{
      "id": "1",
      "_3gpp-nr-nrm-gnbdufunction:attributes": {"gNBId": "12347", "gNBIdLength": 24, "gNBDUName": "oai-du-1"},
      "_3gpp-nr-nrm-nrcelldu:NRCellDU": [{
        "id": "NRCellDU-1",
        "_3gpp-nr-nrm-nrcelldu:attributes": {"nRPCI": 0, "arfcnDL": 640008, "bSChannelBwDL": 100}
      }]
    }]
  }]
}`

// day0IntentFake records fragments per target/owner like the real store's
// optimistic-revision contract, without a filesystem.
type day0IntentFake struct {
	fragments map[string]map[string]intent.Fragment
	revisions map[string]uint64
	puts      []intent.FragmentUpdate
	deletes   []string
	putErr    error
}

func newDay0IntentFake() *day0IntentFake {
	return &day0IntentFake{fragments: map[string]map[string]intent.Fragment{}, revisions: map[string]uint64{}}
}

func (f *day0IntentFake) Get(string) (intent.Intent, bool) { return intent.Intent{}, false }
func (f *day0IntentFake) GetFragment(target, owner string) (intent.Fragment, bool) {
	fragment, ok := f.fragments[target][owner]
	return fragment, ok
}
func (f *day0IntentFake) List() []intent.Meta { return nil }
func (f *day0IntentFake) Put(string, string) (intent.Meta, error) {
	return intent.Meta{}, errors.New("unexpected Put")
}
func (f *day0IntentFake) Revision(target string) uint64 { return f.revisions[target] }
func (f *day0IntentFake) PutFragment(target string, update intent.FragmentUpdate) (intent.Meta, error) {
	f.puts = append(f.puts, update)
	if f.putErr != nil {
		return intent.Meta{}, f.putErr
	}
	if update.ExpectedRevision != f.revisions[target] {
		return intent.Meta{}, &intent.RevisionConflictError{Expected: update.ExpectedRevision, Current: f.revisions[target]}
	}
	if f.fragments[target] == nil {
		f.fragments[target] = map[string]intent.Fragment{}
	}
	f.fragments[target][update.Owner] = intent.Fragment{
		FragmentMeta: intent.FragmentMeta{Owner: update.Owner, Domain: update.Domain, Actor: update.Actor, Source: update.Source},
		Body:         update.Body,
	}
	f.revisions[target]++
	return intent.Meta{Target: target, Revision: f.revisions[target]}, nil
}
func (f *day0IntentFake) DeleteFragment(target, owner, _, _ string, expectedRevision uint64) (uint64, error) {
	f.deletes = append(f.deletes, target+"/"+owner)
	if expectedRevision != f.revisions[target] {
		return 0, &intent.RevisionConflictError{Expected: expectedRevision, Current: f.revisions[target]}
	}
	delete(f.fragments[target], owner)
	f.revisions[target]++
	return f.revisions[target], nil
}
func (f *day0IntentFake) Delete(string) error                 { return errors.New("unexpected Delete") }
func (f *day0IntentFake) Apply(context.Context, string) error { return errors.New("unexpected Apply") }

// day0Harness wires a package whose O-DU VDU carries a real initial O1
// datastore and vendor registry, plus the recording intent store.
func day0Harness(t *testing.T, document topology.Document) (*lifecycleHarness, *day0IntentFake) {
	t.Helper()
	store := newDay0IntentFake()
	control := &nfDeploymentFake{packages: []deploymentmanager.Package{testPackage(t, day0TestO1Template)}}
	h := newLifecycleHarness(t, document, func(deps *Deps) {
		deps.Intent = store
		deps.NfDeployment = control
	})
	return h, store
}

func day0Form(t *testing.T, root, id, action string, revision uint64) url.Values {
	t.Helper()
	return lifecycleValidForm(t, root, preflightHostKey(t), id, action, revision, false)
}

func TestGNBCreateStoresOnlyTheChangedO1LeavesAsDay0Fragment(t *testing.T) {
	root := t.TempDir()
	h, store := day0Harness(t, topology.EmptyDocument())
	form := day0Form(t, root, "12347", "save-draft", 0)
	form.Set("du_o1_document", strings.Replace(day0TestO1Template, `"nRPCI": 0`, `"nRPCI": 7`, 1))

	response := h.postForm("/gnb/", form)
	if response.Code != http.StatusSeeOther {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if len(h.topology.applyCalls) != 1 {
		t.Fatalf("apply calls=%d", len(h.topology.applyCalls))
	}
	fragment, ok := store.GetFragment("du-12347", day0O1FragmentOwner)
	if !ok {
		t.Fatalf("no day-0 fragment stored: puts=%+v", store.puts)
	}
	if fragment.Domain != intent.DomainOperatorDocument || fragment.Actor != "operator" || !strings.HasPrefix(fragment.Source, "/gnb/") {
		t.Fatalf("fragment provenance=%+v", fragment.FragmentMeta)
	}
	if !strings.Contains(fragment.Body, `"nRPCI": 7`) || strings.Contains(fragment.Body, "arfcnDL") || strings.Contains(fragment.Body, "gNBDUName") {
		t.Fatalf("fragment is not the sparse delta: %s", fragment.Body)
	}
	if !strings.Contains(fragment.Body, `"id": "NRCellDU-1"`) || !strings.Contains(fragment.Body, `"id": "o-du-1"`) {
		t.Fatalf("fragment lost hierarchy keys: %s", fragment.Body)
	}
	if len(store.puts) != 1 || store.puts[0].Mode != intent.FragmentReplace {
		t.Fatalf("puts=%+v", store.puts)
	}
}

func TestGNBCreateWithUnchangedO1DocumentStoresNothing(t *testing.T) {
	root := t.TempDir()
	h, store := day0Harness(t, topology.EmptyDocument())
	form := day0Form(t, root, "12347", "save-draft", 0)
	form.Set("du_o1_document", strings.ReplaceAll(day0TestO1Template, "\n", " "))

	response := h.postForm("/gnb/", form)
	if response.Code != http.StatusSeeOther {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if len(store.puts) != 0 || len(store.deletes) != 0 {
		t.Fatalf("unchanged document touched the intent store: puts=%+v deletes=%v", store.puts, store.deletes)
	}
	if len(h.topology.applyCalls) != 1 {
		t.Fatalf("apply calls=%d", len(h.topology.applyCalls))
	}
}

func TestGNBCreateRejectsInvalidOrDestructiveO1DocumentBeforeCommit(t *testing.T) {
	for name, document := range map[string]string{
		"not json":       "{ nope",
		"array":          "[]",
		"removed leaf":   strings.Replace(day0TestO1Template, `"nRPCI": 0, `, "", 1),
		"removed cell":   strings.Replace(day0TestO1Template, `"_3gpp-nr-nrm-nrcelldu:NRCellDU": [{`, `"_3gpp-nr-nrm-nrcelldu:NRCellDU": [], "extra": [{`, 1),
		"changed key id": strings.Replace(day0TestO1Template, `"id": "NRCellDU-1"`, `"id": "NRCellDU-2"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			h, store := day0Harness(t, topology.EmptyDocument())
			form := day0Form(t, root, "12347", "save-draft", 0)
			form.Set("du_o1_document", document)
			response := h.postForm("/gnb/", form)
			if response.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if !strings.Contains(response.Body.String(), "du O1 document") {
				t.Fatalf("error does not name the component document: %s", response.Body.String())
			}
			if len(h.topology.applyCalls) != 0 || len(store.puts) != 0 {
				t.Fatalf("rejected document reached commit: apply=%d puts=%d", len(h.topology.applyCalls), len(store.puts))
			}
		})
	}
}

func TestGNBCreateRollsBackDay0FragmentWhenTopologyCommitFails(t *testing.T) {
	root := t.TempDir()
	h, store := day0Harness(t, topology.EmptyDocument())
	h.topology.applyErr = topology.ErrRevisionConflict
	form := day0Form(t, root, "12347", "save-draft", 0)
	form.Set("du_o1_document", strings.Replace(day0TestO1Template, `"nRPCI": 0`, `"nRPCI": 7`, 1))

	response := h.postForm("/gnb/", form)
	if response.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if _, ok := store.GetFragment("du-12347", day0O1FragmentOwner); ok {
		t.Fatalf("fragment survived a failed commit: deletes=%v", store.deletes)
	}
	if len(store.deletes) != 1 {
		t.Fatalf("deletes=%v", store.deletes)
	}
}

func TestGNBEditRevertedO1DocumentRemovesStoredDay0Fragment(t *testing.T) {
	root := t.TempDir()
	form := day0Form(t, root, "12347", "save-draft", 3)
	document := lifecycleDocumentFromForm(t, form, topology.LifecycleDraft, 3)
	h, store := day0Harness(t, document)
	if _, err := store.PutFragment("du-12347", intent.FragmentUpdate{
		Owner: day0O1FragmentOwner, Domain: intent.DomainOperatorDocument, Mode: intent.FragmentReplace,
		Body: `{"_3gpp-common-managed-element:ManagedElement":[{"id":"o-du-1"}]}`, Actor: "operator", Source: "seed",
	}); err != nil {
		t.Fatal(err)
	}
	form.Set("du_o1_document", day0TestO1Template)

	response := h.postForm("/gnb/12347/edit", form)
	if response.Code != http.StatusSeeOther {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if _, ok := store.GetFragment("du-12347", day0O1FragmentOwner); ok {
		t.Fatal("reverted document kept its stored day-0 fragment")
	}
	if len(store.deletes) != 1 || len(h.topology.applyCalls) != 1 {
		t.Fatalf("deletes=%v apply=%d", store.deletes, len(h.topology.applyCalls))
	}
}

func TestGNBCreateWithChangedO1DocumentRequiresIntentStore(t *testing.T) {
	root := t.TempDir()
	h, _ := day0Harness(t, topology.EmptyDocument())
	h.server.deps.Intent = nil
	form := day0Form(t, root, "12347", "save-draft", 0)
	form.Set("du_o1_document", strings.Replace(day0TestO1Template, `"nRPCI": 0`, `"nRPCI": 7`, 1))

	response := h.postForm("/gnb/", form)
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "intent store is disabled") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if len(h.topology.applyCalls) != 0 {
		t.Fatal("commit happened without a place to keep the operator's O1 changes")
	}
}
