// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package nonrtric

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/mmt/mmt-studio-gnb/smo/internal/a1"
)

// Intent is one operator declaration the Non-RT RIC realises as one A1
// policy on every configured Near-RT RIC: PolicyType is the A1TD policy
// type identifier (clause 7.2, e.g. "ORAN_QoSTarget_6.0.1") and Params
// is the PolicyObject, which the A1-P Producer validates against that
// type's schema (A1AP clause 5.2.2.2). The policy identifier is derived
// from the intent identifier.
type Intent struct {
	ID         string         `json:"id"`
	PolicyType string         `json:"policy_type_id"`
	Params     map[string]any `json:"params"`
	CreatedAt  time.Time      `json:"created_at"`
}

// PolicyID is the A1 policy identifier an intent is realised under.
func (in Intent) PolicyID() string { return "intent-" + in.ID }

// PutIntent registers (or replaces) an intent. The reconcile loop
// realises it on the next tick.
func (f *Framework) PutIntent(intent Intent) error {
	if intent.ID == "" || intent.PolicyType == "" {
		return errors.New("nonrtric: intent id and policy type identifier are required")
	}
	if intent.Params == nil {
		return errors.New("nonrtric: intent carries no policy object")
	}
	if intent.CreatedAt.IsZero() {
		intent.CreatedAt = time.Now()
	}
	f.mu.Lock()
	f.intents[intent.ID] = intent
	f.mu.Unlock()
	f.log.Infof("[nonrtric] intent registered id=%s policy_type=%s", intent.ID, intent.PolicyType)
	f.saveStateAsync()
	return nil
}

// DeleteIntent removes an intent and the policy it was realised as from
// every RIC (A1AP clause 5.2.4.6).
func (f *Framework) DeleteIntent(ctx context.Context, id string) error {
	f.mu.Lock()
	intent, ok := f.intents[id]
	delete(f.intents, id)
	f.mu.Unlock()
	if !ok {
		return fmt.Errorf("nonrtric: intent %q does not exist", id)
	}
	f.saveStateAsync()
	f.forgetPolicy(intent)
	if f.a1 == nil {
		return nil
	}
	return f.a1.DeletePolicyAll(ctx, intent.PolicyType, intent.PolicyID())
}

// Intents returns the current intent set, sorted by identifier.
func (f *Framework) Intents() []Intent {
	f.mu.RLock()
	defer f.mu.RUnlock()
	out := make([]Intent, 0, len(f.intents))
	for _, in := range f.intents {
		out = append(out, in)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// runIntentReconcile periodically realises each intent on every RIC.
func (f *Framework) runIntentReconcile(ctx context.Context) {
	t := time.NewTicker(f.cfg.IntentReconcileEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.stopCh:
			return
		case <-t.C:
			f.reconcileOnce(ctx)
		}
	}
}

// reconcileOnce PUTs every intent's policy on every RIC (A1AP clauses
// 5.2.4.3/5.2.4.4) and reads its status back (clause 5.2.4.7) so the
// policy view carries the producer's enforcement status even before a
// notification arrives.
func (f *Framework) reconcileOnce(ctx context.Context) {
	if f.a1 == nil {
		return
	}
	for _, in := range f.Intents() {
		body, err := json.Marshal(in.Params)
		if err != nil {
			f.log.Warnf("[nonrtric] intent %s: marshal: %v", in.ID, err)
			continue
		}
		for _, ric := range f.a1.RICs() {
			_, err := f.a1.PutPolicy(ctx, ric, in.PolicyType, in.PolicyID(), body)
			f.recordPush(ric, in, err)
			if err != nil {
				f.log.Warnf("[nonrtric] intent %s: PUT %s/%s on %s: %v", in.ID, in.PolicyType, in.PolicyID(), ric, err)
				continue
			}
			st, err := f.a1.PolicyStatus(ctx, ric, in.PolicyType, in.PolicyID())
			if err != nil {
				f.log.Warnf("[nonrtric] intent %s: status of %s/%s on %s: %v", in.ID, in.PolicyType, in.PolicyID(), ric, err)
				continue
			}
			f.onPolicyStatusClosedLoop(ctx, ric, a1.PolicyStatusEvent{
				TypeID: in.PolicyType, PolicyID: in.PolicyID(),
				EnforceStatus: st.EnforceStatus, EnforceReason: st.EnforceReason, StatusAt: time.Now().UTC(),
			})
		}
	}
}
