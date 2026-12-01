// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// O-DU O1 datastore test fixture — comprehensive 3GPP Managed Element shape.
//
// This file is compiled only into tests. Production NewDatastore starts
// empty so identity, RF, policy, and alarm data can only come from explicit
// SMO/local configuration or a persisted datastore. Tests that exercise a
// rich Managed Element call newSeededTestDatastore explicitly.
//
//   - GNBDUFunction identity (gNBId, gNBDUId, gNBDUName, supported
//     trace metrics).
//   - Three NRCellDU instances modelling a typical 3-sector site at
//     n78, each with full RF parameters, two PLMN/slice tuples
//     (eMBB + URLLC), administrative + operational + cell state.
//   - Configurable5QISet with the canonical GBR (5QI=1 conversational
//     voice, 5QI=2 conversational video), delay-critical-GBR (5QI=82
//     discrete automation), and non-GBR (5QI=5 IMS signalling,
//     5QI=9 default best-effort) profiles per TS 23.501 §5.7.4.
//   - RRMPolicyRatio per slice (dedicated/min/max) for slice-aware
//     PRB scheduling per TS 28.541 §4.3.36.
//   - ManagedNFService entries for F1-C and E2 — the two interfaces
//     an O-DU actually exposes.
//   - PerfMetricJob configured for periodic file-based reporting.
//   - AlarmList containing one active minor alarm so FM tooling has
//     something to render even when nothing is broken.
//
// The fixture values are PLMN 404/10, gNB-ID=12345, and PCI=137 base.

package netconf

import (
	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
)

const (
	defaultMEId         = "odu1"
	defaultDUFunctionId = "1"
	defaultGNBId        = int64(12345)
	defaultGNBIdLen     = int32(24)
	defaultGNBDUId      = int64(1)
	defaultDUUserLabel  = "O-DU #1 (mmt-studio-gnb)"
	defaultGNBDUName    = "odu1"

	defaultPLMNMcc = "404"
	defaultPLMNMnc = "10"

	// eMBB / URLLC / MIoT slices per TS 23.501 §5.15.2.
	defaultSliceEMBBSST  = uint8(1)
	defaultSliceEMBBSD   = "FF:FF:FF"
	defaultSliceURLLCSST = uint8(2)
	defaultSliceURLLCSD  = "00:00:01"
	defaultSliceMMTCSST  = uint8(3) // MIoT (Massive IoT)
	defaultSliceMMTCSD   = "00:00:02"

	defaultNRTAC          = "00000A"
	defaultArfcnDL        = int32(632000) // n78, 3500 MHz centre
	defaultBSChBW         = int32(100)
	defaultSsbSCS         = int32(30)
	defaultSsbPeriodicity = int32(20)
	defaultSsbDuration    = int32(1)
)

func newSeededTestDatastore() *Datastore {
	d := NewDatastore()
	d.SeedDefaults()
	return d
}

// SeedDefaults populates the running tier with the canonical 3GPP
// Managed Element test fixture. It is a no-op when the running tier
// already carries data.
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

	seedDU5QISet(me)
	seedDUFunction(me)
	seedDUAlarmList(me)
	// O-RAN BWP + NRSectorCarrier IOCs live as augments to
	// GNBDUFunction in the regenerated codecs. Seed one initial
	// DL BWP, one initial UL BWP, and one NRSectorCarrier per
	// sector so the dashboard's gNB view has something to render.
	seedDUBWPs(me)
	seedDUNRSectorCarriers(me)
	// Audit gaps closed: SupportedNotifications declares the NE's
	// notification catalog (per TS 28.532) so the SMO knows what
	// it can subscribe to; NESPolicy declares an energy-saving
	// posture (O-RAN.WG10.O1) used by the energy-eligible profile.
	seedDUSupportedNotifications(me)
	seedDUNESPolicies(me)
	// Vendor extension under the MMT enterprise namespace
	// (urn:mmt:tech:yang:vendor:odu-extension). O-RAN-compliant:
	// lives side-by-side with the standardised tree, namespace-
	// isolated, badged 'vendor' in the SMO so operators always
	// know which knobs are portable.
	seedDUMmtSchedulerPolicy(me)

	d.running = dev
	cp := *dev
	d.candidate = &cp
}

// ── 5QI set ────────────────────────────────────────────────────────

// seedDU5QISet populates a Configurable5QISet with five canonical
// 5QI profiles per TS 23.501 §5.7.4.
func seedDU5QISet(me *o1nrm.X3GppCommonManagedElement_ManagedElement) {
	set, _ := me.NewConfigurable5QISet("default-5qi")
	id := "default-5qi"
	set.Id = &id
	for _, p := range duQIProfiles {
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

type qiProfile struct {
	id            string
	fiveQI        uint32
	priority      uint32
	delayBudgetMs uint32
	averagingMs   uint32
	resourceType  o1nrm.E_X3GppCommonManagedElement_ManagedElement_Configurable5QISet_FiveQICharacteristics_Attributes_ResourceType
}

var duQIProfiles = []qiProfile{
	{
		id:            "5qi-1-voice",
		fiveQI:        1,
		priority:      20,
		delayBudgetMs: 100,
		averagingMs:   2000,
		resourceType:  o1nrm.X3GppCommonManagedElement_ManagedElement_Configurable5QISet_FiveQICharacteristics_Attributes_ResourceType_GBR,
	},
	{
		id:            "5qi-2-conv-video",
		fiveQI:        2,
		priority:      40,
		delayBudgetMs: 150,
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
	{
		// Treated as GBR — the generated enum exposes GBR / NON_GBR
		// only; the spec's delay-critical-GBR resource type isn't in
		// this NRM build.
		id:            "5qi-82-low-latency-gbr",
		fiveQI:        82,
		priority:      19,
		delayBudgetMs: 10,
		averagingMs:   2000,
		resourceType:  o1nrm.X3GppCommonManagedElement_ManagedElement_Configurable5QISet_FiveQICharacteristics_Attributes_ResourceType_GBR,
	},
}

// ── GNBDUFunction with three sectors ───────────────────────────────

type duCellSeed struct {
	id           string
	cellLocalId  int32
	pci          int32
	arfcnDL      int32
	arfcnUL      int32
	ssbFrequency int32
	userLabel    string
}

var duCellSeeds = []duCellSeed{
	{"NRCellDU-1", 1, 137, 632000, 632000, 632000, "Sector 1 (north)"},
	{"NRCellDU-2", 2, 138, 632400, 632400, 632400, "Sector 2 (south-east)"},
	{"NRCellDU-3", 3, 139, 632800, 632800, 632800, "Sector 3 (south-west)"},
}

func seedDUFunction(me *o1nrm.X3GppCommonManagedElement_ManagedElement) {
	du, _ := me.NewGNBDUFunction(defaultDUFunctionId)
	duId := defaultDUFunctionId
	du.Id = &duId
	du.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_Attributes{}
	gnbId := defaultGNBId
	du.Attributes.GNBId = &gnbId
	gnbIdLen := defaultGNBIdLen
	du.Attributes.GNBIdLength = &gnbIdLen
	gnbDUId := defaultGNBDUId
	du.Attributes.GNBDUId = &gnbDUId
	duName := defaultGNBDUName
	du.Attributes.GNBDUName = &duName
	ul := defaultDUUserLabel
	du.Attributes.UserLabel = &ul
	prio := uint32(1)
	du.Attributes.PriorityLabel = &prio
	du.Attributes.SupportedTraceMetrics = []string{
		"PrbUsageDl", "PrbUsageUl", "ActiveUEDl", "ActiveUEUl",
	}

	// Cross-reference the shared 5QI set via a 3GPP DN. The schema
	// requires LDAP-style Class=value,Class=value (TS 32.300 §4).
	ref := "ManagedElement=odu1,Configurable5QISet=default-5qi"
	du.Attributes.Configurable5QISetRef = &ref

	for _, sc := range duCellSeeds {
		seedNRCellDU(du, sc)
	}
	seedDURRMPolicy(du)
	seedDUManagedNFServices(du)
	seedDUPerfMetricJob(du)
}

func seedNRCellDU(du *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction, sc duCellSeed) {
	cell, _ := du.NewNRCellDU(sc.id)
	cid := sc.id
	cell.Id = &cid
	cell.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_Attributes{}
	loc := sc.cellLocalId
	cell.Attributes.CellLocalId = &loc
	pci := sc.pci
	cell.Attributes.NRPCI = &pci
	tac := defaultNRTAC
	cell.Attributes.NRTAC = &tac
	arfDL := sc.arfcnDL
	cell.Attributes.ArfcnDL = &arfDL
	arfUL := sc.arfcnUL
	cell.Attributes.ArfcnUL = &arfUL
	bw := defaultBSChBW
	cell.Attributes.BSChannelBwDL = &bw
	cell.Attributes.BSChannelBwUL = &bw
	ssb := sc.ssbFrequency
	cell.Attributes.SsbFrequency = &ssb
	scs := defaultSsbSCS
	cell.Attributes.SsbSubCarrierSpacing = &scs
	per := defaultSsbPeriodicity
	cell.Attributes.SsbPeriodicity = &per
	dur := defaultSsbDuration
	cell.Attributes.SsbDuration = &dur
	cell.Attributes.AdministrativeState =
		o1nrm.X3GppNrNrmNrcelldu_AdministrativeState_UNLOCKED
	cell.Attributes.OperationalState =
		o1nrm.X3GppNrNrmNrcelldu_OperationalState_ENABLED
	cell.Attributes.CellState =
		o1nrm.X3GppNrNrmNrcelldu_CellState_ACTIVE
	cellLabel := sc.userLabel
	cell.Attributes.UserLabel = &cellLabel

	// Three slice/PLMN tuples per cell — eMBB / URLLC / MIoT.
	// Mirrors a commercial 5G deployment advertising all three
	// via SIB1.
	_, _ = cell.Attributes.AppendNewPLMNInfoList(
		defaultPLMNMcc, defaultPLMNMnc, defaultSliceEMBBSD, defaultSliceEMBBSST,
	)
	_, _ = cell.Attributes.AppendNewPLMNInfoList(
		defaultPLMNMcc, defaultPLMNMnc, defaultSliceURLLCSD, defaultSliceURLLCSST,
	)
	_, _ = cell.Attributes.AppendNewPLMNInfoList(
		defaultPLMNMcc, defaultPLMNMnc, defaultSliceMMTCSD, defaultSliceMMTCSST,
	)
	// Per-cell RRM controls — both the 3GPP RRMPolicyRatio (slice
	// share of PRBs) and the O-RAN RRMPolicyRBAlloc (explicit RB
	// block reservation) so xApps + intent reconciler have both
	// granular knobs available.
	seedNRCellDURRMPolicyRatio(cell, sc)
	seedNRCellDURBAlloc(cell, sc)
}

// seedNRCellDURRMPolicyRatio attaches one per-cell RRMPolicyRatio.
// Function-level seedDURRMPolicy sets the gNB-wide share; this
// per-cell entry layers on top for sectors with different
// traffic profiles. Default is the same as the function-level so
// no behaviour change at boot; operators / xApps tune per cell.
func seedNRCellDURRMPolicyRatio(
	cell *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU,
	sc duCellSeed,
) {
	pol, _ := cell.NewRRMPolicyRatio("cell-rrm")
	pid := "cell-rrm"
	pol.Id = &pid
	pol.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_RRMPolicyRatio_Attributes{}
	pol.Attributes.ResourceType =
		o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_RRMPolicyRatio_Attributes_ResourceType_PRB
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

// seedNRCellDURBAlloc attaches two RRMPolicyRBAlloc entries (one
// DL, one UL) per O-RAN.WG10.O1-odu-rballoc — explicit Resource
// Block reservation for the eMBB slice. NumberOfPRBs=164 = 60%
// of an n78 100 MHz / SCS 30 cell's 273 RB grid. startCellRBAlloc=0
// reserves contiguous RBs from the low end. This is the spec-shaped
// alternative to the percentage-based RRMPolicyRatio.
func seedNRCellDURBAlloc(
	cell *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU,
	sc duCellSeed,
) {
	for _, dir := range []struct {
		id  string
		val o1nrm.E_X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_RRMPolicyRBAlloc_Attributes_Direction
	}{
		{"rballoc-dl-embb", o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_RRMPolicyRBAlloc_Attributes_Direction_DL},
		{"rballoc-ul-embb", o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_RRMPolicyRBAlloc_Attributes_Direction_UL},
	} {
		alloc, _ := cell.NewRRMPolicyRBAlloc(dir.id)
		aid := dir.id
		alloc.Id = &aid
		alloc.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_RRMPolicyRBAlloc_Attributes{}
		alloc.Attributes.Direction = dir.val
		var nRBs uint16 = 164 // 60 % of 273
		alloc.Attributes.NumberOfPRBs = &nRBs
		var startRB uint16 = 0
		alloc.Attributes.StartCellRBAlloc = &startRB
		_, _ = alloc.Attributes.NewRRMPolicyMemberList(
			defaultPLMNMcc, defaultPLMNMnc, defaultSliceEMBBSD, defaultSliceEMBBSST,
		)
	}
}

// seedDURRMPolicy declares a slice-aware RRM policy: 60% of PRBs
// dedicated to eMBB with up to 90% max; 20% dedicated to URLLC with
// up to 40% max. Matches the shape TS 28.541 §4.3.36 requires.
func seedDURRMPolicy(du *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction) {
	pol, _ := du.NewRRMPolicyRatio("default-rrm")
	pid := "default-rrm"
	pol.Id = &pid
	pol.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_RRMPolicyRatio_Attributes{}
	pol.Attributes.ResourceType =
		o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_RRMPolicyRatio_Attributes_ResourceType_PRB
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

// seedDUManagedNFServices declares the two SBI surfaces an O-DU
// owns: F1-C toward the O-CU-CP and E2 toward the Near-RT RIC. SAP
// host/port placeholders are real-shaped so XPath validators don't
// trip.
func seedDUManagedNFServices(du *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction) {
	for _, svc := range []struct {
		id, label, kind string
	}{
		{"f1ap", "F1AP (DU side, toward O-CU-CP)", "f1ap"},
		{"e2ap", "E2AP (DU side, toward Near-RT RIC)", "e2ap"},
	} {
		s, _ := du.NewManagedNFService(svc.id)
		sid := svc.id
		s.Id = &sid
		s.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_ManagedNFService_Attributes{}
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

// seedDUPerfMetricJob declares a periodic PM file job per 3GPP TS
// 28.622 §11.1 — what the SMO's PM tab subscribes to. The job is
// in the suspended state so the seed itself doesn't generate
// traffic; flipping AdministrativeState to UNLOCKED starts it.
func seedDUPerfMetricJob(du *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction) {
	job, _ := du.NewPerfMetricJob("pm-job-prb")
	jid := "pm-job-prb"
	job.Id = &jid
	job.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_PerfMetricJob_Attributes{}
	jobId := "PM-DU-PRB-1"
	job.Attributes.JobId = &jobId
	gran := uint32(900) // seconds
	job.Attributes.GranularityPeriod = &gran
	period := uint32(900)
	job.Attributes.FileReportingPeriod = &period
	loc := "file:///var/lib/odu/pm"
	job.Attributes.FileLocation = &loc
	job.Attributes.PerformanceMetrics = []string{
		"PrbUsageDl", "PrbUsageUl", "ActiveUEDl", "ActiveUEUl",
		"PacketDropRateDl", "PacketDropRateUl",
	}
	job.Attributes.RootObjectInstances = []string{
		"ManagedElement=odu1,GNBDUFunction=1",
	}
	job.Attributes.AdministrativeState =
		o1nrm.X3GppCommonMeasurements_BasicAdministrativeState_LOCKED
	job.Attributes.OperationalState =
		o1nrm.X3GppCommonMeasurements_OperationalState_DISABLED
}

// ── Alarms ─────────────────────────────────────────────────────────

// seedDUAlarmList seeds one active minor alarm so the SMO FM tab
// has a row to render even on a healthy device. The values follow
// the AlarmRecord shape per 3GPP TS 28.532 §11.2.
func seedDUAlarmList(me *o1nrm.X3GppCommonManagedElement_ManagedElement) {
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
	raised := "2026-06-04T17:30:00Z"
	rec.AlarmRaisedTime = &raised
	changed := "2026-06-04T18:00:00Z"
	rec.AlarmChangedTime = &changed
	obj := "ManagedElement=odu1,GNBDUFunction=1,NRCellDU=NRCellDU-3"
	rec.ObjectInstance = &obj
	addl := "Sector 3 carrier scheduler reporting elevated PRB usage."
	rec.AdditionalText = &addl
	repair := "Verify backhaul throughput; consider activating NES policy."
	rec.ProposedRepairActions = &repair
	rec.PerceivedSeverity = o1nrm.X3GppCommonFm_SeverityLevel_MINOR
	rec.AlarmType = o1nrm.X3GppCommonFm_EventType_QUALITY_OF_SERVICE_ALARM
}

// ── BWP + NRSectorCarrier ─────────────────────────────────────────

// seedDUBWPs creates one initial-DL BWP and one initial-UL BWP per
// 3GPP TS 28.541. Numbers reflect a typical n78 100 MHz cell at
// SCS=30 kHz (273 RBs / startRB 0).
func seedDUBWPs(me *o1nrm.X3GppCommonManagedElement_ManagedElement) {
	du := me.GNBDUFunction[defaultDUFunctionId]
	if du == nil {
		return
	}
	type bwpSeed struct {
		id      string
		context o1nrm.E_X3GppNrNrmBwp_BwpContext
		initial o1nrm.E_X3GppNrNrmBwp_IsInitialBwp
		scs     uint32
		startRB uint32
		numRBs  uint32
		label   string
	}
	for _, b := range []bwpSeed{
		{"BWP-DL-1", o1nrm.X3GppNrNrmBwp_BwpContext_DL, o1nrm.X3GppNrNrmBwp_IsInitialBwp_INITIAL,
			30, 0, 273, "Initial DL BWP — n78 100 MHz SCS 30"},
		{"BWP-UL-1", o1nrm.X3GppNrNrmBwp_BwpContext_UL, o1nrm.X3GppNrNrmBwp_IsInitialBwp_INITIAL,
			30, 0, 273, "Initial UL BWP — n78 100 MHz SCS 30"},
	} {
		bwp, _ := du.NewBWP(b.id)
		bid := b.id
		bwp.Id = &bid
		bwp.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_BWP_Attributes{}
		bwp.Attributes.BwpContext = b.context
		bwp.Attributes.IsInitialBwp = b.initial
		bwp.Attributes.CyclicPrefix = o1nrm.X3GppNrNrmBwp_CyclicPrefix_NORMAL
		scs := b.scs
		bwp.Attributes.SubCarrierSpacing = &scs
		startRB := b.startRB
		bwp.Attributes.StartRB = &startRB
		numRBs := b.numRBs
		bwp.Attributes.NumberOfRBs = &numRBs
		lbl := b.label
		bwp.Attributes.UserLabel = &lbl
	}
}

// ── SupportedNotifications + NESPolicy (audit gaps) ─────────────

// seedDUSupportedNotifications declares the NE's notification
// catalog per 3GPP TS 28.532. Lets the SMO's notification
// subscriber know what protocols + types are available without
// guessing.
func seedDUSupportedNotifications(me *o1nrm.X3GppCommonManagedElement_ManagedElement) {
	sn, _ := me.NewSupportedNotifications("primary")
	sid := "primary"
	sn.Id = &sid
	sn.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_SupportedNotifications_Attributes{}
	sn.Attributes.NotificationProtocols = []o1nrm.E_X3GppCommonManagedElement_ManagedElement_SupportedNotifications_Attributes_NotificationProtocols{
		o1nrm.X3GppCommonManagedElement_ManagedElement_SupportedNotifications_Attributes_NotificationProtocols_HTTP,
		o1nrm.X3GppCommonManagedElement_ManagedElement_SupportedNotifications_Attributes_NotificationProtocols_HTTP_VES_ENCAPS,
	}
}

// seedDUNESPolicies declares two Network Energy Saving policies on
// the GNBDUFunction per O-RAN.WG10.O1-odu-nespolicy. TRX_CONTROL
// powers transmit chains down at off-peak; ASM (Antenna Selective
// Muting) reduces beam set when load is low. Operators flip them
// into active state per cell via O1.
func seedDUNESPolicies(me *o1nrm.X3GppCommonManagedElement_ManagedElement) {
	du := me.GNBDUFunction[defaultDUFunctionId]
	if du == nil {
		return
	}
	for _, p := range []struct {
		id, policyID string
		typ          o1nrm.E_ORanO1OduNespolicy_NESPolicyType
		sleep        uint8
	}{
		{"NES-TRX-Night", "nes-trx-night",
			o1nrm.ORanO1OduNespolicy_NESPolicyType_TRX_CONTROL, 2},
		{"NES-ASM-OffPeak", "nes-asm-offpeak",
			o1nrm.ORanO1OduNespolicy_NESPolicyType_ASM, 1},
	} {
		pol, _ := du.NewNESPolicy(p.id)
		pid := p.id
		pol.Id = &pid
		pol.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NESPolicy_Attributes{}
		polID := p.policyID
		pol.Attributes.PolicyId = &polID
		pol.Attributes.PolicyType = p.typ
		sleep := p.sleep
		pol.Attributes.SleepMode = &sleep
	}
}

// seedDUNRSectorCarriers creates one NRSectorCarrier per cell —
// the IOC that ties the carrier's RF side (ARFCN, BW, max EIRP)
// to the antenna/sector. Cells reference these via
// nRSectorCarrierRef on NRCellDU.
func seedDUNRSectorCarriers(me *o1nrm.X3GppCommonManagedElement_ManagedElement) {
	du := me.GNBDUFunction[defaultDUFunctionId]
	if du == nil {
		return
	}
	type scSeed struct {
		id      string
		arfcnDL int32
		arfcnUL int32
		bw      int32
		eirpDBm int64
		pwrMW   int32
		label   string
	}
	for _, s := range []scSeed{
		{"NRSC-1", 632000, 632000, 100, 60, 200000, "Sector 1 carrier (n78, 100 MHz)"},
		{"NRSC-2", 632400, 632400, 100, 60, 200000, "Sector 2 carrier (n78, 100 MHz)"},
		{"NRSC-3", 632800, 632800, 100, 60, 200000, "Sector 3 carrier (n78, 100 MHz)"},
	} {
		sc, _ := du.NewNRSectorCarrier(s.id)
		sid := s.id
		sc.Id = &sid
		sc.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRSectorCarrier_Attributes{}
		ad := s.arfcnDL
		sc.Attributes.ArfcnDL = &ad
		au := s.arfcnUL
		sc.Attributes.ArfcnUL = &au
		bw := s.bw
		sc.Attributes.BSChannelBwDL = &bw
		sc.Attributes.BSChannelBwUL = &bw
		eirp := s.eirpDBm
		sc.Attributes.ConfiguredMaxTxEIRP = &eirp
		pwr := s.pwrMW
		sc.Attributes.ConfiguredMaxTxPower = &pwr
		sc.Attributes.TxDirection = o1nrm.X3GppNrNrmNrsectorcarrier_TxDirection_DL_AND_UL
		lbl := s.label
		sc.Attributes.UserLabel = &lbl
	}
}

// ── MMT vendor extension ─────────────────────────────────────────

// seedDUMmtSchedulerPolicy populates the vendor-mmt-odu-extension
// mmtSchedulerPolicy augment on the default GNBDUFunction with the
// values the checked-in deployment datastores carry. Lives under the
// MMT enterprise namespace (urn:mmt:tech:yang:vendor:odu-extension)
// so an O-RAN compliant SMO can ingest it without conflating with
// the standardised 3GPP NRM tree.
func seedDUMmtSchedulerPolicy(me *o1nrm.X3GppCommonManagedElement_ManagedElement) {
	du := me.GNBDUFunction[defaultDUFunctionId]
	if du == nil {
		return
	}
	v := &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_MmtSchedulerPolicy{}
	var (
		dl   uint8 = 3
		ul   uint8 = 4
		bler uint8 = 10
		harq uint8 = 3
	)
	v.MaxUesPerSlotDl = &dl
	v.MaxUesPerSlotUl = &ul
	v.TargetBlerPct = &bler
	v.HarqMaxRetx = &harq
	du.MmtSchedulerPolicy = v
}
