// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// TEST FIXTURE ONLY: deterministic Near-RT RIC management data.
//
// The production datastore starts empty. Identities, PLMN values, endpoint
// names, timers, and alarms below are test data, not runtime defaults or a
// normative O-RAN O1 compliance claim.

package netconf

import (
	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
)

const (
	defaultMEId          = "ric1"
	defaultRICFunctionId = "1"
	defaultNearRTRICId   = uint16(42)
	defaultRICUserLabel  = "Near-RT RIC #1 (mmt-studio-gnb)"
	defaultPLMNMcc       = "404"
	defaultPLMNMnc       = "10"
)

// SeedTestFixture explicitly populates a datastore for persistence and shape
// tests. It is unavailable in production builds because this file ends in _test.go.
func (d *Datastore) SeedTestFixture() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.running != nil && len(d.running.ManagedElement) > 0 {
		return
	}

	dev := &o1nrm.Device{}
	me, _ := dev.NewManagedElement(defaultMEId)
	meId := defaultMEId
	me.Id = &meId

	seedRIC5QISet(me)
	seedRICFunction(me)
	seedRICAlarmList(me)

	d.running = dev
	cp := *dev
	d.candidate = &cp
}

// ── 5QI set ────────────────────────────────────────────────────────

type qiProfile struct {
	id            string
	fiveQI        uint32
	priority      uint32
	delayBudgetMs uint32
	resourceType  o1nrm.E_X3GppCommonManagedElement_ManagedElement_Configurable5QISet_FiveQICharacteristics_Attributes_ResourceType
}

var ricQIProfiles = []qiProfile{
	{
		id:            "5qi-1-voice",
		fiveQI:        1,
		priority:      20,
		delayBudgetMs: 100,
		resourceType:  o1nrm.X3GppCommonManagedElement_ManagedElement_Configurable5QISet_FiveQICharacteristics_Attributes_ResourceType_GBR,
	},
	{
		id:            "5qi-9-default",
		fiveQI:        9,
		priority:      90,
		delayBudgetMs: 300,
		resourceType:  o1nrm.X3GppCommonManagedElement_ManagedElement_Configurable5QISet_FiveQICharacteristics_Attributes_ResourceType_NON_GBR,
	},
}

func seedRIC5QISet(me *o1nrm.X3GppCommonManagedElement_ManagedElement) {
	set, _ := me.NewConfigurable5QISet("default-5qi")
	id := "default-5qi"
	set.Id = &id
	for _, p := range ricQIProfiles {
		c, _ := set.NewFiveQICharacteristics(p.id)
		cid := p.id
		c.Id = &cid
		c.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_Configurable5QISet_FiveQICharacteristics_Attributes{}
		val := p.fiveQI
		c.Attributes.FiveQIValue = &val
		pri := p.priority
		c.Attributes.PriorityLevel = &pri
		pdb := p.delayBudgetMs
		c.Attributes.PacketDelayBudget = &pdb
		c.Attributes.ResourceType = p.resourceType
	}
}

// ── NearRTRICFunction + EP_E2 ──────────────────────────────────────

type epE2Seed struct {
	id           string
	farEnd       string // 3GPP DN of the peer E2 node
	userLabel    string
	tEventCreate uint16
	tEventModify uint16
	tEventDelete uint16
	tQuery       uint16
	tControl     uint16
}

var ricEPE2Seeds = []epE2Seed{
	{
		id:           "ep-e2-odu1",
		farEnd:       "ManagedElement=odu1,GNBDUFunction=1",
		userLabel:    "E2 endpoint to O-DU #1",
		tEventCreate: 2000,
		tEventModify: 2000,
		tEventDelete: 2000,
		tQuery:       2000,
		tControl:     1000,
	},
	{
		id:           "ep-e2-ocu1",
		farEnd:       "ManagedElement=ocu1,GNBCUCPFunction=1",
		userLabel:    "E2 endpoint to O-CU-CP #1",
		tEventCreate: 2000,
		tEventModify: 2000,
		tEventDelete: 2000,
		tQuery:       2000,
		tControl:     1000,
	},
}

func seedRICFunction(me *o1nrm.X3GppCommonManagedElement_ManagedElement) {
	ric, _ := me.NewNearRTRICFunction(defaultRICFunctionId)
	ricId := defaultRICFunctionId
	ric.Id = &ricId
	ric.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_NearRTRICFunction_Attributes{}
	nearId := defaultNearRTRICId
	ric.Attributes.NearRTRICId = &nearId
	lbl := defaultRICUserLabel
	ric.Attributes.UserLabel = &lbl
	prio := uint32(1)
	ric.Attributes.PriorityLabel = &prio
	ric.Attributes.SupportedTraceMetrics = []string{
		"E2Subscriptions", "E2Indications", "RICControlRequests",
	}

	mcc := defaultPLMNMcc
	mnc := defaultPLMNMnc
	ric.Attributes.NearRTRICPLMNID = &o1nrm.X3GppCommonManagedElement_ManagedElement_NearRTRICFunction_Attributes_NearRTRICPLMNID{
		Mcc: &mcc,
		Mnc: &mnc,
	}

	for _, ep := range ricEPE2Seeds {
		seedEPE2(ric, ep)
	}
}

func seedEPE2(
	ric *o1nrm.X3GppCommonManagedElement_ManagedElement_NearRTRICFunction,
	ep epE2Seed,
) {
	e, _ := ric.NewEP_E2(ep.id)
	eid := ep.id
	e.Id = &eid
	e.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_NearRTRICFunction_EP_E2_Attributes{}
	far := ep.farEnd
	e.Attributes.FarEndEntity = &far
	lbl := ep.userLabel
	e.Attributes.UserLabel = &lbl
	tEvCr := ep.tEventCreate
	e.Attributes.TRICEventCreate = &tEvCr
	tEvMo := ep.tEventModify
	e.Attributes.TRICEventModify = &tEvMo
	tEvDe := ep.tEventDelete
	e.Attributes.TRICEventDelete = &tEvDe
	tQ := ep.tQuery
	e.Attributes.TRICQuery = &tQ
	tC := ep.tControl
	e.Attributes.TRICControl = &tC
}

// ── Alarms ─────────────────────────────────────────────────────────

func seedRICAlarmList(me *o1nrm.X3GppCommonManagedElement_ManagedElement) {
	al, _ := me.NewAlarmList("primary")
	aid := "primary"
	al.Id = &aid
	al.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_AlarmList_Attributes{}
	count := uint32(1)
	al.Attributes.NumOfAlarmRecords = &count
	lm := "2026-06-04T18:00:00Z"
	al.Attributes.LastModification = &lm

	rec, _ := al.Attributes.NewAlarmRecords("alarm-1")
	arid := "alarm-1"
	rec.AlarmId = &arid
	raised := "2026-06-04T17:45:00Z"
	rec.AlarmRaisedTime = &raised
	obj := "ManagedElement=ric1,NearRTRICFunction=1,EP_E2=ep-e2-ocu1"
	rec.ObjectInstance = &obj
	addl := "E2 endpoint toward O-CU-CP reporting elevated control-request rate (>20/s)."
	rec.AdditionalText = &addl
	repair := "Throttle xApps issuing RIC Control or activate conflict mitigation."
	rec.ProposedRepairActions = &repair
	rec.PerceivedSeverity = o1nrm.X3GppCommonFm_SeverityLevel_WARNING
	rec.AlarmType = o1nrm.X3GppCommonFm_EventType_QUALITY_OF_SERVICE_ALARM
}
