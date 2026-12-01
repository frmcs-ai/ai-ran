// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"fmt"
	"sync"

	"github.com/openconfig/ygot/ygot"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
	"github.com/mmt/mmt-studio-gnb/libs/o1xml"
)

// Datastore is the running / candidate / startup tier backing the
// NETCONF server. The structural model is the ygot-generated tree
// from codecs/gen/o1/o1-data-models — a single Device root used by this local
// RIC management implementation. Complete normative O1 text is not checked in,
// so this type makes no compliance claim.
type Datastore struct {
	mu        sync.RWMutex
	running   *o1nrm.Device
	candidate *o1nrm.Device
	startup   *o1nrm.Device

	locks map[string]string // datastore name -> holder session label

	storePath string // when set, Commit writes the running tier to disk
}

func NewDatastore() *Datastore {
	d := &Datastore{
		running:   &o1nrm.Device{},
		candidate: &o1nrm.Device{},
		startup:   &o1nrm.Device{},
		locks:     map[string]string{},
	}
	return d
}

// Running returns a defensive snapshot copy.
func (d *Datastore) Running() *o1nrm.Device {
	d.mu.RLock()
	defer d.mu.RUnlock()
	cp := *d.running
	return &cp
}

// Apply replaces the running tier in one shot. The caller has already
// validated the candidate via ygot.Validate.
func (d *Datastore) Apply(next *o1nrm.Device) {
	d.mu.Lock()
	d.running = next
	d.mu.Unlock()
}

// Lock claims a datastore for a session. Returns ErrLockTaken if
// another session already holds it.
func (d *Datastore) Lock(target, sess string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if holder, ok := d.locks[target]; ok && holder != sess {
		return ErrLockTaken
	}
	d.locks[target] = sess
	return nil
}

// Unlock releases a held lock; no-op if not held by sess.
func (d *Datastore) Unlock(target, sess string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.locks[target] == sess {
		delete(d.locks, target)
	}
}

// EditCandidate applies an IETF-JSON payload (per RFC 7951) to the
// candidate datastore using merge semantics — matches RFC 6241
// default-operation="merge". Caller commits via Commit().
func (d *Datastore) EditCandidate(jsonPayload []byte) error {
	return d.editCandidate(jsonPayload, false)
}

// EditCandidateReplace applies the payload with replace semantics
// (RFC 6241 default-operation="replace"): existing scalars are
// overwritten when the incoming tree carries a different value at
// the same path. Used by the SMO intent reconciler.
func (d *Datastore) EditCandidateReplace(jsonPayload []byte) error {
	return d.editCandidate(jsonPayload, true)
}

func (d *Datastore) editCandidate(jsonPayload []byte, replace bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	next := &o1nrm.Device{}
	if err := o1nrm.Unmarshal(jsonPayload, next); err != nil {
		return fmt.Errorf("edit-config: unmarshal: %w", err)
	}
	if err := next.Validate(); err != nil {
		return fmt.Errorf("edit-config: validate: %w", err)
	}
	var opts []ygot.MergeOpt
	if replace {
		opts = append(opts, &ygot.MergeOverwriteExistingFields{})
	}
	merged, err := ygot.MergeStructs(d.candidate, next, opts...)
	if err != nil {
		return fmt.Errorf("edit-config: merge: %w", err)
	}
	cand := merged.(*o1nrm.Device)
	// RFC 7950 §7.6.1: materialise schema defaults for leaves the
	// operator left unset.
	populateDefaults(cand)
	d.candidate = cand
	return nil
}

// Commit promotes candidate to running. Atomic against concurrent
// reads via the RWMutex. When SetStorePath was called, the new
// running tier is also persisted to disk so it survives restart.
func (d *Datastore) Commit() error {
	d.mu.Lock()
	cp := *d.candidate
	d.running = &cp
	d.mu.Unlock()
	return d.saveToDisk()
}

// DiscardChanges reverts the candidate tier to the running tier
// (RFC 6241 clause 8.3.4.2, <discard-changes>).
func (d *Datastore) DiscardChanges() {
	d.mu.Lock()
	cp := *d.running
	d.candidate = &cp
	d.mu.Unlock()
}

// SerializeCandidate serializes the candidate datastore.
func (d *Datastore) SerializeCandidate() (string, error) {
	d.mu.RLock()
	tier := d.candidate
	d.mu.RUnlock()
	return serializeDevice(tier)
}

// SerializeStartup serializes the startup datastore.
func (d *Datastore) SerializeStartup() (string, error) {
	d.mu.RLock()
	tier := d.startup
	d.mu.RUnlock()
	return serializeDevice(tier)
}

// SerializeRunning returns the running datastore as an XML blob
// suitable for embedding inside `<rpc-reply><data>...</data>`.
//
// Strategy: emit ygot's IETF-JSON form, then walk it and produce XML
// elements with the YANG namespace as `xmlns`. ygot doesn't ship a
// native XML emitter; the JSON-derived form is consistent with the
// NETCONF/JSON support common in O-RAN deployments.
func (d *Datastore) SerializeRunning() (string, error) {
	d.mu.RLock()
	dev := d.running
	d.mu.RUnlock()
	return serializeDevice(dev)
}

// serializeDevice is the shared body of the per-tier Serialize* funcs.
func serializeDevice(dev *o1nrm.Device) (string, error) {
	s, err := ygot.EmitJSON(dev, &ygot.EmitJSONConfig{
		Format: ygot.RFC7951,
		Indent: "  ",
		RFC7951Config: &ygot.RFC7951JSONConfig{
			AppendModuleName: true,
		},
	})
	if err != nil {
		return "", err
	}
	if s == "" || s == "{}" {
		return `<data/>`, nil
	}

	// Convert the RFC 7951 tree to NETCONF XML: libs/o1xml qualifies
	// every element with the namespace its YANG module declares.
	return o1xml.JSONToXML([]byte(s))
}

// ErrLockTaken is returned when a <lock> RPC targets a datastore
// already locked by another session.
var ErrLockTaken = fmt.Errorf("netconf: datastore already locked")
