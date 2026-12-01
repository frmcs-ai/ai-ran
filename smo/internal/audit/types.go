// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package audit is the SMO's operator-action audit log.
//
// Every operator action that mutates state — adding a target,
// pushing an intent, assigning a profile, editing inventory — gets
// recorded as an Event the dashboard can list and filter. Persisted
// as JSONL on disk so the trail survives restart and can be tailed,
// rotated, or shipped to a SIEM through standard log pipelines.
//
// The event shape is a local SMO contract: timestamp, actor, action, target,
// status, message, resource identity, and structured before/after values.
// It is not attributed to TS 28.532; clause 6 is Void in the checked-in
// TS 28.532 v19.3.0 edition.
package audit

import "time"

// Event is one auditable action.
type Event struct {
	// Identity + when.
	ID string    `json:"id"` // monotonic per process; e.g. "ev-00000001"
	At time.Time `json:"at"`

	// Who did it. "operator" for dashboard users, "system" for
	// reconcilers, "scheduler" for cron-style jobs.
	Actor string `json:"actor"`

	// Where in the SMO. Names match internal package paths so it's
	// easy to grep both ways: "targets", "intent", "profile",
	// "inventory", "cmstore", "nonrtric", "a1", "o1", "system".
	Subsystem string `json:"subsystem"`

	// What. Verbs only: "create", "update", "delete", "apply",
	// "commit", "assign", "unassign", "reload", "reconcile",
	// "connect", "disconnect", "error".
	Action string `json:"action"`

	// What got touched. FQN format `kind:identifier` so the
	// dashboard can group/filter cleanly. Examples:
	//   "target:odu1"
	//   "intent:odu1"
	//   "profile-assignment:odu1/NRCellDU-1"
	//   "inventory-equipment:EQ-ODU-0001"
	Resource string `json:"resource"`

	// Structured before/after snippets — caller-supplied, opaque to
	// the recorder. Use JSON-encoded strings of just the changed
	// fields; the dashboard renders them as preformatted blocks.
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`

	// Outcome.
	Status  string `json:"status"`            // "ok" | "error" | "info"
	Message string `json:"message,omitempty"` // human-readable summary
	Error   string `json:"error,omitempty"`   // only when status=error

	// Optional correlation ID — set by callers that want to thread
	// related events (e.g. a profile assignment + the resulting
	// intent.Put + the reconcile + the commit).
	RequestID string `json:"request_id,omitempty"`

	// PrevHash + Hash form a tamper-evident chain. PrevHash is the
	// Hash of the previous Event in the file; Hash is sha256 over
	// (serialized event without Hash field) || PrevHash. A break in
	// the chain — detected by the verifier — means an event was
	// inserted, deleted, or mutated after the fact. This hash chain is a local
	// tamper-evidence mechanism, not a TS 28.532 compliance claim.
	PrevHash string `json:"prev_hash,omitempty"`
	Hash     string `json:"hash,omitempty"`
}

// Filter narrows ListFiltered queries.
type Filter struct {
	Subsystem string
	Actor     string
	Action    string
	Status    string
	Since     time.Time
	Until     time.Time
	Limit     int
}
