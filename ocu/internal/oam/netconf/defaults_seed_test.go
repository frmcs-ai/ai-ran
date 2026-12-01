// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Test-only O-CU O1 datastore fixture. Production starts with an empty
// datastore and obtains identity/model data from persisted or SMO-written CM.
//
// One Managed Element with both GNBCUCPFunction (NRCellCU instances
// per cell, PLMN list, RRMPolicyRatio, ManagedNFService entries for
// NGAP/XnAP/F1AP/E1AP/E2AP) and GNBCUUPFunction (per-slice PLMNInfo
// list, ManagedNFService entry for E1AP toward CU-CP, supported PM
// metric groups). The same Configurable5QISet+AlarmList shape lives
// on the ME root.
//
// Mirrors the ODU seed style. PLMN 404/10, gNB-ID 12345, two slices
// (eMBB sst=1, URLLC sst=2).

package netconf

import (
	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
)

const (
	defaultMEId         = "ocu1"
	defaultCUCPId       = "1"
	defaultCUUPId       = "1"
	defaultGNBId        = int64(12345)
	defaultGNBIdLen     = int32(24)
	defaultCUCPUserLbl  = "O-CU-CP #1 (mmt-studio-gnb)"
	defaultCUUPUserLbl  = "O-CU-UP #1 (mmt-studio-gnb)"
	defaultGNBCUName    = "ocu1"
	defaultGNBCUUPIdent = uint64(1)
	defaultGNBIdU32     = uint32(12345)

	defaultPLMNMcc = "404"
	defaultPLMNMnc = "10"

	defaultSliceEMBBSST  = uint8(1)
	defaultSliceEMBBSD   = "FF:FF:FF"
	defaultSliceURLLCSST = uint8(2)
	defaultSliceURLLCSD  = "00:00:01"
	defaultSliceMMTCSST  = uint8(3) // TS 23.501 §5.15.2 — Massive IoT
	defaultSliceMMTCSD   = "00:00:02"
)

// SeedDefaults populates a canned test fixture; it is excluded from production
// builds by this file's _test.go suffix.
func (d *Datastore) SeedDefaults() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.running != nil && len(d.running.ManagedElement) > 0 {
		return
	}

	dev := &o1nrm.Device{}
	me, _ := dev.NewManagedElement(defaultMEId)
	meId := defaultMEId
	me.Id = &meId

	seedCU5QISet(me)
	seedCUCPFunction(me)
	seedCUUPFunction(me)
	seedCUAlarmList(me)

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
	averagingMs   uint32
	resourceType  o1nrm.E_X3GppCommonManagedElement_ManagedElement_Configurable5QISet_FiveQICharacteristics_Attributes_ResourceType
}

var cuQIProfiles = []qiProfile{
	{
		id:            "5qi-1-voice",
		fiveQI:        1,
		priority:      20,
		delayBudgetMs: 100,
		averagingMs:   2000,
		resourceType:  o1nrm.X3GppCommonManagedElement_ManagedElement_Configurable5QISet_FiveQICharacteristics_Attributes_ResourceType_GBR,
	},
	{
		id:            "5qi-5-ims-sig",
		fiveQI:        5,
		priority:      10,
		delayBudgetMs: 100,
		resourceType:  o1nrm.X3GppCommonManagedElement_ManagedElement_Configurable5QISet_FiveQICharacteristics_Attributes_ResourceType_NON_GBR,
	},
	{
		id:            "5qi-9-default",
		fiveQI:        9,
		priority:      90,
		delayBudgetMs: 300,
		resourceType:  o1nrm.X3GppCommonManagedElement_ManagedElement_Configurable5QISet_FiveQICharacteristics_Attributes_ResourceType_NON_GBR,
	},
}

func seedCU5QISet(me *o1nrm.X3GppCommonManagedElement_ManagedElement) {
	set, _ := me.NewConfigurable5QISet("default-5qi")
	id := "default-5qi"
	set.Id = &id
	for _, p := range cuQIProfiles {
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
		if p.averagingMs > 0 {
			av := p.averagingMs
			c.Attributes.AveragingWindow = &av
		}
		c.Attributes.ResourceType = p.resourceType
	}
}

// ── GNBCUCPFunction ────────────────────────────────────────────────

type cuCellSeed struct {
	id          string
	cellLocalId int32
	userLabel   string
}

var cuCellSeeds = []cuCellSeed{
	{"NRCellCU-1", 1, "Cell 1 (CU view of DU sector 1)"},
	{"NRCellCU-2", 2, "Cell 2 (CU view of DU sector 2)"},
	{"NRCellCU-3", 3, "Cell 3 (CU view of DU sector 3)"},
}

func seedCUCPFunction(me *o1nrm.X3GppCommonManagedElement_ManagedElement) {
	cucp, _ := me.NewGNBCUCPFunction(defaultCUCPId)
	cucpId := defaultCUCPId
	cucp.Id = &cucpId
	cucp.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_Attributes{}
	gnbId := defaultGNBId
	cucp.Attributes.GNBId = &gnbId
	gnbIdLen := defaultGNBIdLen
	cucp.Attributes.GNBIdLength = &gnbIdLen
	cuName := defaultGNBCUName
	cucp.Attributes.GNBCUName = &cuName
	cucpLbl := defaultCUCPUserLbl
	cucp.Attributes.UserLabel = &cucpLbl
	prio := uint32(1)
	cucp.Attributes.PriorityLabel = &prio
	cucp.Attributes.SupportedTraceMetrics = []string{
		"RRCAttempts", "RRCSuccess", "DRBSetupAttempts", "DRBSetupSuccess",
	}
	dcho := true
	cucp.Attributes.DCHOControl = &dcho
	ref := "ManagedElement=ocu1,Configurable5QISet=default-5qi"
	cucp.Attributes.Configurable5QISetRef = &ref

	_, _ = cucp.Attributes.NewPLMNId(defaultPLMNMcc, defaultPLMNMnc)

	for _, sc := range cuCellSeeds {
		seedNRCellCU(cucp, sc)
	}
	seedCUCPRRMPolicy(cucp)
	seedCUCPManagedNFServices(cucp)
	// MMT vendor mobility policy (CHO candidate retention, RAN paging
	// cycle) under the MMT enterprise namespace so the SMO manages it
	// through the same edit-config + commit pipeline as standard NRM.
	// Operators see a 'vendor' badge so portability is explicit.
	seedCUCPMmtMobilityPolicy(cucp)
}

func seedNRCellCU(
	cucp *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction,
	sc cuCellSeed,
) {
	cell, _ := cucp.NewNRCellCU(sc.id)
	cid := sc.id
	cell.Id = &cid
	cell.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_Attributes{}
	loc := sc.cellLocalId
	cell.Attributes.CellLocalId = &loc
	lbl := sc.userLabel
	cell.Attributes.UserLabel = &lbl
	cell.Attributes.SupportedTraceMetrics = []string{"HOAttempts", "HOSuccess"}

	_, _ = cell.Attributes.NewPLMNInfoList(
		defaultPLMNMcc, defaultPLMNMnc, defaultSliceEMBBSD, defaultSliceEMBBSST,
	)
	_, _ = cell.Attributes.NewPLMNInfoList(
		defaultPLMNMcc, defaultPLMNMnc, defaultSliceURLLCSD, defaultSliceURLLCSST,
	)
	_, _ = cell.Attributes.NewPLMNInfoList(
		defaultPLMNMcc, defaultPLMNMnc, defaultSliceMMTCSD, defaultSliceMMTCSST,
	)
	// ANR (Automatic Neighbour Relations) seed — per 3GPP TS 28.541
	// NRCellRelation IOC. The mesh is fully connected: each cell gets
	// relations to the other two with HO allowed by default and
	// removable by ANR. Operators can later mark static relations
	// with isRemoveAllowed=false. Cross-gNB neighbours land at runtime
	// via gNB ANR + Xn signalling, not at boot.
	seedNRCellRelations(cell, sc.id)
	// Per-cell RRMPolicyRatio — RRC connection share for the eMBB
	// slice on this NRCellCU. Function-level seedCUCPRRMPolicy
	// caps the gNB-wide share; per-cell entry layers on top for
	// cells with different traffic profiles.
	seedNRCellCURRMPolicyRatio(cell)
}

// seedNRCellCURRMPolicyRatio attaches one per-cell RRMPolicyRatio
// for RRC connection share. CU-side resource type is RRC (not PRB
// — that's the DU's job).
func seedNRCellCURRMPolicyRatio(
	cell *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU,
) {
	pol, _ := cell.NewRRMPolicyRatio("cell-rrm")
	pid := "cell-rrm"
	pol.Id = &pid
	pol.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_RRMPolicyRatio_Attributes{}
	pol.Attributes.ResourceType =
		o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_RRMPolicyRatio_Attributes_ResourceType_RRC
	max := uint8(90)
	pol.Attributes.RRMPolicyMaxRatio = &max
	min := uint8(60)
	pol.Attributes.RRMPolicyMinRatio = &min
	ded := uint8(60)
	pol.Attributes.RRMPolicyDedicatedRatio = &ded
	_, _ = pol.Attributes.NewRRMPolicyMemberList(
		defaultPLMNMcc, defaultPLMNMnc, defaultSliceEMBBSD, defaultSliceEMBBSST,
	)
}

// seedCUCPMmtMobilityPolicy attaches the vendor-mmt-ocu-extension
// mmtMobilityPolicy container to GNBCUCPFunction with the values the
// checked-in deployment datastores carry.
func seedCUCPMmtMobilityPolicy(
	cucp *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction,
) {
	mp := &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_MmtMobilityPolicy{}
	var ttl uint32 = 5000
	mp.ChoCandidateTtlMs = &ttl
	mp.RanPagingCycle = o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_MmtMobilityPolicy_RanPagingCycle_rf128
	cucp.MmtMobilityPolicy = mp
}

// seedNRCellRelations populates the NRCellRelation list on `cell`
// with mesh neighbours to every other seeded cell. Each relation
// carries the spec-required adjacentNRCellRef + nRTCI + HO flags;
// cellIndividualOffset is left default (no per-relation bias).
func seedNRCellRelations(
	cell *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU,
	selfID string,
) {
	relID := uint64(0)
	for _, peer := range cuCellSeeds {
		if peer.id == selfID {
			continue
		}
		rid := "rel-" + peer.id
		rel, _ := cell.NewNRCellRelation(rid)
		rel.Id = &rid
		rel.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_NRCellRelation_Attributes{}
		ref := "ManagedElement=ocu1,GNBCUCPFunction=1,NRCellCU=" + peer.id
		rel.Attributes.AdjacentNRCellRef = &ref
		// nRTCI = 36-bit Target Cell Identifier (TS 38.413 §9.3.1.7).
		// Mirror cellLocalId for ergonomic readability.
		relID++
		tci := uint64(peer.cellLocalId)
		rel.Attributes.NRTCI = &tci
		yes := true
		rel.Attributes.IsHOAllowed = &yes
		rel.Attributes.IsRemoveAllowed = &yes
		rel.Attributes.IsESCoveredBy =
			o1nrm.X3GppNrNrmNrcellrelation_EnergySavingCoverage_NO
	}
}

func seedCUCPRRMPolicy(cucp *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction) {
	pol, _ := cucp.NewRRMPolicyRatio("default-rrm")
	pid := "default-rrm"
	pol.Id = &pid
	pol.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_RRMPolicyRatio_Attributes{}
	pol.Attributes.ResourceType =
		o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_RRMPolicyRatio_Attributes_ResourceType_RRC
	max := uint8(90)
	pol.Attributes.RRMPolicyMaxRatio = &max
	min := uint8(60)
	pol.Attributes.RRMPolicyMinRatio = &min
	ded := uint8(60)
	pol.Attributes.RRMPolicyDedicatedRatio = &ded
	_, _ = pol.Attributes.NewRRMPolicyMemberList(
		defaultPLMNMcc, defaultPLMNMnc, defaultSliceEMBBSD, defaultSliceEMBBSST,
	)
}

// seedCUCPManagedNFServices declares the four SBI surfaces an
// O-CU-CP owns: NGAP toward the AMF, XnAP toward peer gNBs, F1AP
// toward the O-DU, and E1AP toward the O-CU-UP. The E2AP toward
// the Near-RT RIC is the fifth.
func seedCUCPManagedNFServices(cucp *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction) {
	for _, svc := range []struct {
		id, label, kind string
	}{
		{"ngap", "NGAP (toward AMF)", "ngap"},
		{"xnap", "XnAP (toward peer gNBs)", "xnap"},
		{"f1ap", "F1AP (CU-CP side, toward O-DU)", "f1ap"},
		{"e1ap", "E1AP (toward O-CU-UP)", "e1ap"},
		{"e2ap", "E2AP (toward Near-RT RIC)", "e2ap"},
	} {
		s, _ := cucp.NewManagedNFService(svc.id)
		sid := svc.id
		s.Id = &sid
		s.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_ManagedNFService_Attributes{}
		nfst := svc.kind
		s.Attributes.NFServiceType = &nfst
		lbl := svc.label
		s.Attributes.UserLabel = &lbl
		s.Attributes.AdministrativeState =
			o1nrm.X3GppCommonManagedFunction_BasicAdministrativeState_UNLOCKED
		s.Attributes.OperationalState =
			o1nrm.X3GppCommonManagedFunction_OperationalState_ENABLED
		s.Attributes.UsageState =
			o1nrm.X3GppCommonManagedFunction_UsageState_ACTIVE
		s.Attributes.RegistrationState =
			o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_ManagedNFService_Attributes_RegistrationState_REGISTERED
	}
}

// ── GNBCUUPFunction ────────────────────────────────────────────────

func seedCUUPFunction(me *o1nrm.X3GppCommonManagedElement_ManagedElement) {
	cuup, _ := me.NewGNBCUUPFunction(defaultCUUPId)
	cuupId := defaultCUUPId
	cuup.Id = &cuupId
	cuup.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUUPFunction_Attributes{}
	gnbCUUPId := defaultGNBCUUPIdent
	cuup.Attributes.GNBCUUPId = &gnbCUUPId
	gnbIdU32 := defaultGNBIdU32
	cuup.Attributes.GNBId = &gnbIdU32
	gnbIdLen := defaultGNBIdLen
	cuup.Attributes.GNBIdLength = &gnbIdLen
	cuupLbl := defaultCUUPUserLbl
	cuup.Attributes.UserLabel = &cuupLbl
	prio := uint32(1)
	cuup.Attributes.PriorityLabel = &prio
	cuup.Attributes.SupportedTraceMetrics = []string{
		"PdcpSduDl", "PdcpSduUl", "GtpuSduDl", "GtpuSduUl",
	}
	ref := "ManagedElement=ocu1,Configurable5QISet=default-5qi"
	cuup.Attributes.Configurable5QISetRef = &ref

	_, _ = cuup.Attributes.NewPLMNInfoList(
		defaultPLMNMcc, defaultPLMNMnc, defaultSliceEMBBSD, defaultSliceEMBBSST,
	)
	_, _ = cuup.Attributes.NewPLMNInfoList(
		defaultPLMNMcc, defaultPLMNMnc, defaultSliceURLLCSD, defaultSliceURLLCSST,
	)
	_, _ = cuup.Attributes.NewPLMNInfoList(
		defaultPLMNMcc, defaultPLMNMnc, defaultSliceMMTCSD, defaultSliceMMTCSST,
	)

	seedCUUPManagedNFServices(cuup)
	seedCUUPMmtUserPlanePolicy(cuup)
	// CU-UP RRMPolicy — DRB resource type (per TS 28.541
	// §4.3.36 the same RRMPolicyRatio shape applies). Caps
	// per-slice DRB share so the UP plane has a documented
	// ceiling for E1AP Bearer Context Setup.
	seedCUUPRRMPolicy(cuup)
}

// seedCUUPMmtUserPlanePolicy attaches the vendor-mmt-ocu-extension
// mmtUserPlanePolicy container to GNBCUUPFunction with the values the
// checked-in deployment datastores carry.
func seedCUUPMmtUserPlanePolicy(cuup *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUUPFunction) {
	up := &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUUPFunction_MmtUserPlanePolicy{}
	var (
		maxUEs   uint32 = 1024
		interval uint32 = 60
	)
	up.MaxActiveUes = &maxUEs
	up.CounterCheckIntervalS = &interval
	cuup.MmtUserPlanePolicy = up
}

// seedCUUPRRMPolicy declares per-slice DRB resource share on the
// CU-UP. Same default split as the DU's PRB policy keeps the two
// planes consistent: 60% eMBB, 20% URLLC at the function level.
func seedCUUPRRMPolicy(cuup *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUUPFunction) {
	pol, _ := cuup.NewRRMPolicyRatio("default-rrm")
	pid := "default-rrm"
	pol.Id = &pid
	pol.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUUPFunction_RRMPolicyRatio_Attributes{}
	pol.Attributes.ResourceType =
		o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_RRMPolicyRatio_Attributes_ResourceType_DRB
	max := uint8(90)
	pol.Attributes.RRMPolicyMaxRatio = &max
	min := uint8(60)
	pol.Attributes.RRMPolicyMinRatio = &min
	ded := uint8(60)
	pol.Attributes.RRMPolicyDedicatedRatio = &ded
	_, _ = pol.Attributes.NewRRMPolicyMemberList(
		defaultPLMNMcc, defaultPLMNMnc, defaultSliceEMBBSD, defaultSliceEMBBSST,
	)
}

// seedCUUPManagedNFServices declares the two SBI surfaces an
// O-CU-UP owns: E1AP toward the CU-CP and GTP-U on N3 toward the
// UPF (the user-plane data path lives in C, but the management
// surface is exposed here).
func seedCUUPManagedNFServices(cuup *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUUPFunction) {
	for _, svc := range []struct {
		id, label, kind string
	}{
		{"e1ap", "E1AP (CU-UP side, toward O-CU-CP)", "e1ap"},
		{"gtpu-n3", "GTP-U N3 (toward UPF)", "gtpu"},
		{"gtpu-f1u", "GTP-U F1-U (toward O-DU)", "gtpu"},
		{"e2ap", "E2AP (CU-UP side, toward Near-RT RIC)", "e2ap"},
	} {
		s, _ := cuup.NewManagedNFService(svc.id)
		sid := svc.id
		s.Id = &sid
		s.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUUPFunction_ManagedNFService_Attributes{}
		nfst := svc.kind
		s.Attributes.NFServiceType = &nfst
		lbl := svc.label
		s.Attributes.UserLabel = &lbl
		s.Attributes.AdministrativeState =
			o1nrm.X3GppCommonManagedFunction_BasicAdministrativeState_UNLOCKED
		s.Attributes.OperationalState =
			o1nrm.X3GppCommonManagedFunction_OperationalState_ENABLED
		s.Attributes.UsageState =
			o1nrm.X3GppCommonManagedFunction_UsageState_ACTIVE
		s.Attributes.RegistrationState =
			o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_ManagedNFService_Attributes_RegistrationState_REGISTERED
	}
}

// ── Alarms ─────────────────────────────────────────────────────────

func seedCUAlarmList(me *o1nrm.X3GppCommonManagedElement_ManagedElement) {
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
	raised := "2026-06-04T16:00:00Z"
	rec.AlarmRaisedTime = &raised
	obj := "ManagedElement=ocu1,GNBCUCPFunction=1,ManagedNFService=xnap"
	rec.ObjectInstance = &obj
	addl := "XnAP peer 192.0.2.1 stopped responding (cooldown 60s)."
	rec.AdditionalText = &addl
	repair := "Verify SCTP heartbeats and IP path; consider falling back to NGAP-only."
	rec.ProposedRepairActions = &repair
	rec.PerceivedSeverity = o1nrm.X3GppCommonFm_SeverityLevel_WARNING
	rec.AlarmType = o1nrm.X3GppCommonFm_EventType_COMMUNICATIONS_ALARM
}
