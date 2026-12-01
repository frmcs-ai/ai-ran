// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package a1

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"time"

	a1policy "github.com/mmt/mmt-studio-gnb/codecs/gen/a1/policy"
)

// A1TD table 6.4.2-1 / clause 7.1.2.2: PolicyStatusObject.
const (
	EnforceStatusEnforced    = "ENFORCED"
	EnforceStatusNotEnforced = "NOT_ENFORCED"
)

var enforceReasons = map[string]bool{"SCOPE_NOT_APPLICABLE": true, "STATEMENT_NOT_APPLICABLE": true, "OTHER_REASON": true}

// PolicyStatus is the PolicyStatusObject of A1TD clause 7.1.2.2 as this
// consumer holds it.
type PolicyStatus struct {
	EnforceStatus string `json:"enforceStatus"`
	EnforceReason string `json:"enforceReason,omitempty"`
}

// PolicyStatusEvent is one policy status notification (A1AP clause
// 5.2.4.8) or one polled status, attributed to its policy.
type PolicyStatusEvent struct {
	TypeID        string    `json:"policyTypeId"`
	PolicyID      string    `json:"policyId"`
	EnforceStatus string    `json:"enforceStatus"`
	EnforceReason string    `json:"enforceReason,omitempty"`
	StatusAt      time.Time `json:"statusAt"`
}

// policyStatusFromObject checks a PolicyStatusObject against A1TD table
// 6.4.2-1: enforceStatus mandatory from the enumeration, enforceReason
// present exactly when the status is NOT_ENFORCED and from its
// enumeration, nothing else.
func policyStatusFromObject(obj a1policy.PolicyStatusObject) (PolicyStatus, error) {
	var st PolicyStatus
	for key, value := range obj {
		s, isString := value.(string)
		switch key {
		case "enforceStatus":
			if !isString {
				return st, errors.New("enforceStatus must be a string")
			}
			st.EnforceStatus = s
		case "enforceReason":
			if !isString {
				return st, errors.New("enforceReason must be a string")
			}
			st.EnforceReason = s
		default:
			return st, fmt.Errorf("PolicyStatusObject carries an undefined member %q", key)
		}
	}
	switch st.EnforceStatus {
	case EnforceStatusEnforced:
		if st.EnforceReason != "" {
			return st, errors.New("enforceReason is only included when enforceStatus is NOT_ENFORCED")
		}
	case EnforceStatusNotEnforced:
		if !enforceReasons[st.EnforceReason] {
			return st, errors.New("enforceReason must be SCOPE_NOT_APPLICABLE, STATEMENT_NOT_APPLICABLE or OTHER_REASON")
		}
	default:
		return st, errors.New("enforceStatus must be ENFORCED or NOT_ENFORCED")
	}
	return st, nil
}

// handlePolicyStatus receives POST /a1/status/{ric}/{policyTypeId}/{policyId}
// from an A1-P Producer: the body is the PolicyStatusObject; the reply
// is 204 (A1AP clause 5.2.4.8).
func (m *Manager) handlePolicyStatus(w http.ResponseWriter, r *http.Request) {
	ric, typeID, policyID := r.PathValue("ric"), r.PathValue("policyTypeId"), r.PathValue("policyId")
	if _, err := m.ric(ric); err != nil || typeID == "" || policyID == "" {
		http.Error(w, "unknown notification destination", http.StatusNotFound)
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		http.Error(w, "content type must be application/json", http.StatusUnsupportedMediaType)
		return
	}
	if r.ContentLength > m.cfg.StatusCallbackMaxBodyBytes {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, m.cfg.StatusCallbackMaxBodyBytes)
	var obj a1policy.PolicyStatusObject
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&obj); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "JSON body must contain exactly one object", http.StatusBadRequest)
		return
	}
	st, err := policyStatusFromObject(obj)
	if err != nil {
		http.Error(w, "PolicyStatusObject: "+err.Error(), http.StatusBadRequest)
		return
	}
	ev := PolicyStatusEvent{TypeID: typeID, PolicyID: policyID, EnforceStatus: st.EnforceStatus, EnforceReason: st.EnforceReason, StatusAt: time.Now().UTC()}
	m.statusMu.RLock()
	subs := make([]func(string, PolicyStatusEvent), len(m.statusFn))
	copy(subs, m.statusFn)
	m.statusMu.RUnlock()
	for _, fn := range subs {
		fn(ric, ev)
	}
	w.WriteHeader(http.StatusNoContent)
}

// OnStatus registers fn to run for every policy status event, in
// registration order on the request goroutine (callers must not block).
func (m *Manager) OnStatus(fn func(ric string, ev PolicyStatusEvent)) {
	m.statusMu.Lock()
	m.statusFn = append(m.statusFn, fn)
	m.statusMu.Unlock()
}
