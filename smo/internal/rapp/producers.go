// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rapp

import (
	"encoding/json"
)

// Producers map domain events from the rest of the SMO onto the R1
// service categories rApps subscribe to. Keeping them on the Hub
// keeps the wiring contained: main.go installs a tiny adapter that
// forwards to Hub.PublishAlarm / PublishPolicyEvent / etc., and the
// Hub takes responsibility for serializing the body + tagging the
// event with the right service.

// PublishAlarm fans an alarm event out to subscribers of the
// "alarms" service. Body is the JSON form of the supplied struct;
// the dashboard's "Recent events" panel renders it verbatim.
func (h *Hub) PublishAlarm(a any) {
	body, err := json.Marshal(a)
	if err != nil {
		h.log.Warnf("[rapp] alarm marshal: %v", err)
		return
	}
	h.Publish(Event{
		Service: ServiceAlarms,
		Type:    "alarm",
		Body:    body,
	})
}

// PublishPolicyEvent fans a derived A1 policy lifecycle event out
// to subscribers of "policy-authoring".
func (h *Hub) PublishPolicyEvent(kind string, body any) {
	b, err := json.Marshal(body)
	if err != nil {
		h.log.Warnf("[rapp] policy marshal: %v", err)
		return
	}
	h.Publish(Event{
		Service: ServicePolicyAuthoring,
		Type:    "policy." + kind,
		Body:    b,
	})
}

// PublishIntent fans intent CRUD events out to "policy-authoring"
// subscribers — same channel as derived policies so an rApp can
// observe both the intent and its A1-side projection.
func (h *Hub) PublishIntent(kind string, body any) {
	b, err := json.Marshal(body)
	if err != nil {
		h.log.Warnf("[rapp] intent marshal: %v", err)
		return
	}
	h.Publish(Event{
		Service: ServicePolicyAuthoring,
		Type:    "intent." + kind,
		Body:    b,
	})
}

// PublishTopology fans NF inventory updates (target add/remove,
// O1 connect/disconnect) onto "topology".
func (h *Hub) PublishTopology(kind string, body any) {
	b, err := json.Marshal(body)
	if err != nil {
		h.log.Warnf("[rapp] topology marshal: %v", err)
		return
	}
	h.Publish(Event{
		Service: ServiceTopology,
		Type:    "topology." + kind,
		Body:    b,
	})
}

// PublishEnrichment fans EI job lifecycle events onto
// "enrichment-delivery".
func (h *Hub) PublishEnrichment(kind string, body any) {
	b, err := json.Marshal(body)
	if err != nil {
		h.log.Warnf("[rapp] enrichment marshal: %v", err)
		return
	}
	h.Publish(Event{
		Service: ServiceEnrichmentDelivery,
		Type:    "enrichment." + kind,
		Body:    b,
	})
}
