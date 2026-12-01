// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package nonrtric

import (
	"context"
	"encoding/json"
	"sort"
	"time"
)

// PolicyRow is the dashboard's per-(intent × RIC) projection of the
// policies this Non-RT RIC realises. EnforceStatus and EnforceReason are
// the PolicyStatusObject last observed for the policy (notified by the
// producer or read back after the PUT); both stay empty until observed.
type PolicyRow struct {
	IntentID         string
	RICURL           string
	TypeID           string
	PolicyID         string
	EnforceStatus    string // "ENFORCED" | "NOT_ENFORCED" | ""
	EnforceReason    string
	StatusAt         time.Time
	ConsecutiveFails int
	// PushError is the error of the last PUT toward this RIC (empty when
	// the producer accepted the policy).
	PushError string
}

// Policies returns one row per (intent, RIC), sorted by intent then RIC.
func (f *Framework) Policies() []PolicyRow {
	intents := f.Intents()
	statusByKey := make(map[string]PolicyStatus)
	if f.loop != nil {
		for _, s := range f.loop.StatusSnapshot() {
			statusByKey[loopKeyParts(s.RICURL, s.TypeID, s.PolicyID)] = s
		}
	}
	var rics []string
	if f.a1 != nil {
		rics = f.a1.RICs()
	}
	f.pushMu.RLock()
	pushErrs := make(map[string]string, len(f.pushErr))
	for k, v := range f.pushErr {
		pushErrs[k] = v
	}
	f.pushMu.RUnlock()

	var out []PolicyRow
	for _, in := range intents {
		for _, ric := range rics {
			key := loopKeyParts(ric, in.PolicyType, in.PolicyID())
			row := PolicyRow{IntentID: in.ID, RICURL: ric, TypeID: in.PolicyType, PolicyID: in.PolicyID(), PushError: pushErrs[key]}
			if s, ok := statusByKey[key]; ok {
				row.EnforceStatus = s.EnforceStatus
				row.EnforceReason = s.EnforceReason
				row.StatusAt = s.StatusAt
				row.ConsecutiveFails = s.ConsecutiveFails
			}
			out = append(out, row)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].IntentID != out[j].IntentID {
			return out[i].IntentID < out[j].IntentID
		}
		return out[i].RICURL < out[j].RICURL
	})
	return out
}

func (f *Framework) recordPush(ric string, in Intent, err error) {
	key := loopKeyParts(ric, in.PolicyType, in.PolicyID())
	f.pushMu.Lock()
	if err != nil {
		f.pushErr[key] = err.Error()
	} else {
		delete(f.pushErr, key)
	}
	f.pushMu.Unlock()
}

func (f *Framework) forgetPolicy(in Intent) {
	f.pushMu.Lock()
	for key := range f.pushErr {
		if _, typeID, policyID := splitLoopKey(key); typeID == in.PolicyType && policyID == in.PolicyID() {
			delete(f.pushErr, key)
		}
	}
	f.pushMu.Unlock()
	if f.loop != nil {
		f.loop.forget(in.PolicyType, in.PolicyID())
	}
}

// PolicyTypeRow is the dashboard projection of one policy type one RIC
// offers (A1AP clauses 5.2.3.2 and 5.2.3.3): the identifier and the
// schemas the producer serves for it.
type PolicyTypeRow struct {
	RICURL       string
	TypeID       string
	SchemaID     string // "$id" of the policy schema
	PolicySchema string // the policy schema, JSON
	StatusSchema string // the policy status schema, JSON
	Reachable    bool
	Error        string
}

// PolicyTypesPerRIC queries every RIC for its policy type identifiers
// and each type's schemas. Per-RIC errors are surfaced as a row with
// Reachable=false; ctx bounds the round-trips.
func (f *Framework) PolicyTypesPerRIC(ctx context.Context) []PolicyTypeRow {
	if f.a1 == nil {
		return nil
	}
	var out []PolicyTypeRow
	for _, ric := range f.a1.RICs() {
		ids, err := f.a1.PolicyTypes(ctx, ric)
		if err != nil {
			out = append(out, PolicyTypeRow{RICURL: ric, Error: err.Error()})
			continue
		}
		if len(ids) == 0 {
			out = append(out, PolicyTypeRow{RICURL: ric, Reachable: true})
			continue
		}
		for _, id := range ids {
			row := PolicyTypeRow{RICURL: ric, TypeID: id, Reachable: true}
			pt, err := f.a1.PolicyType(ctx, ric, id)
			if err != nil {
				row.Error = err.Error()
				out = append(out, row)
				continue
			}
			row.SchemaID, _ = pt.PolicySchema["$id"].(string)
			if b, err := json.MarshalIndent(pt.PolicySchema, "", "  "); err == nil {
				row.PolicySchema = string(b)
			}
			if pt.StatusSchema != nil {
				if b, err := json.MarshalIndent(*pt.StatusSchema, "", "  "); err == nil {
					row.StatusSchema = string(b)
				}
			}
			out = append(out, row)
		}
	}
	return out
}
