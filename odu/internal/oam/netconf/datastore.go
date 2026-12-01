// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"fmt"
	"sync"

	"github.com/openconfig/ygot/ygot"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
	"github.com/mmt/mmt-studio-gnb/libs/o1xml"
)

// Applier is the optional callback invoked on Commit() to mirror the
// running datastore into the C data path + RRM state. Implementations
// must not block; if work is heavy, dispatch onto a goroutine.
type Applier func(*o1nrm.Device)

// Validator is the optional check run on the candidate before Commit()
// promotes it: the O-DU rebuilds its whole configuration from the
// candidate tree and refuses the commit (RFC 6241 clause 8.3.4.1,
// <rpc-error>) when the result would not bring a cell up.
type Validator func(*o1nrm.Device) error

// Datastore is the running / candidate / startup tier backing the
// NETCONF server. The structural model is the ygot-generated tree
// from codecs/gen/o1/o1-data-models — a single Device root that
// covers everything an O-DU exposes over O1.
type Datastore struct {
	mu        sync.RWMutex
	running   *o1nrm.Device
	candidate *o1nrm.Device
	startup   *o1nrm.Device

	locks map[string]string // datastore name -> holder session label

	applier   Applier
	validator Validator
	storePath string // when set, Commit writes the running tier to disk
}

// NewDatastore returns empty running, candidate, and startup tiers.
// Device-owned values must be loaded or supplied through explicit configuration.
func NewDatastore() *Datastore {
	return &Datastore{
		running:   &o1nrm.Device{},
		candidate: &o1nrm.Device{},
		startup:   &o1nrm.Device{},
		locks:     map[string]string{},
	}
}

// SetApplier registers the callback invoked on every successful
// Commit. Pass nil to remove a previously-installed applier.
func (d *Datastore) SetApplier(a Applier) {
	d.mu.Lock()
	d.applier = a
	d.mu.Unlock()
}

// SetValidator registers the pre-commit check. Pass nil to remove it.
func (d *Datastore) SetValidator(v Validator) {
	d.mu.Lock()
	d.validator = v
	d.mu.Unlock()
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
// candidate datastore using merge semantics — existing scalars are
// preserved when the incoming tree sets the same path to a different
// value, matching the RFC 6241 default-operation="merge" behavior.
// Caller commits via Commit().
func (d *Datastore) EditCandidate(jsonPayload []byte) error {
	return d.editCandidate(jsonPayload, false)
}

// EditCandidateReplace applies the payload with replace semantics
// (RFC 6241 default-operation="replace"): existing scalars are
// overwritten when the incoming tree carries a different value at
// the same path. Used by the SMO intent reconciler so a desired
// state actually takes effect on the device.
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
	// operator left unset, so <get-config> and the applier observe
	// the model-guaranteed values rather than nil.
	populateDefaults(cand)
	d.candidate = cand
	return nil
}

// Commit promotes candidate to running. Atomic against concurrent
// reads via the RWMutex. Runs the configured Applier (if any) after
// the swap so the C data path and RRM state mirror the new running
// tree, then persists to disk (when SetStorePath was called).
func (d *Datastore) Commit() error {
	d.mu.Lock()
	if d.validator != nil {
		cand := *d.candidate
		if err := d.validator(&cand); err != nil {
			d.mu.Unlock()
			return fmt.Errorf("commit: candidate rejected: %w", err)
		}
	}
	cp := *d.candidate
	d.running = &cp
	applier := d.applier
	running := d.running
	d.mu.Unlock()
	if applier != nil {
		applier(running)
	}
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
