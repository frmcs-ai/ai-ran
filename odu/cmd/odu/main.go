// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Command odu — O-RAN O-DU, single-process: Go control plane + C data
// path (cgo).
//
// Init order (per README §Thread Model):
//
//  1. Parse config (YAML + env + flags).
//  2. bridge.Init           — eal_init in C, spawn lcore pthreads.
//  3. bridge.LaunchWorkers  — C L2/UP threads reach ready barrier.
//  4. Counters + RRM + PM   — observability scaffolding before
//     protocols so boot failures get
//     captured by FM/PM.
//  5. F1AP toward CU.
//  6. E2AP toward RIC + KPM/RC service models.
//  7. NETCONF O1 server (datastore applier wired to bridge + RRM).
//  8. FM forwarder + O1 REST + webservice front-ends.
//  9. Block on SIGINT / SIGTERM; teardown in reverse.
package main

import (
	"context"
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"log/slog"

	maccodec "github.com/mmt/mmt-studio-gnb/codecs/gen/mac"
	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
	"github.com/mmt/mmt-studio-gnb/internal/o1scope"
	"github.com/mmt/mmt-studio-gnb/libs/configconsole"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"github.com/mmt/mmt-studio-gnb/libs/o1registration"
	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	"github.com/mmt/mmt-studio-gnb/odu/internal/access"
	"github.com/mmt/mmt-studio-gnb/odu/internal/bridge"
	"github.com/mmt/mmt-studio-gnb/odu/internal/cell"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
	"github.com/mmt/mmt-studio-gnb/odu/internal/e2ap"
	"github.com/mmt/mmt-studio-gnb/odu/internal/e2ap/sm/kpm"
	smni "github.com/mmt/mmt-studio-gnb/odu/internal/e2ap/sm/ni"
	"github.com/mmt/mmt-studio-gnb/odu/internal/e2ap/sm/rc"
	"github.com/mmt/mmt-studio-gnb/odu/internal/e3"
	"github.com/mmt/mmt-studio-gnb/odu/internal/e3/accel"
	"github.com/mmt/mmt-studio-gnb/odu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/odu/internal/l1host"
	odunfapi "github.com/mmt/mmt-studio-gnb/odu/internal/nfapi"
	"github.com/mmt/mmt-studio-gnb/odu/internal/oam/fm"
	"github.com/mmt/mmt-studio-gnb/odu/internal/oam/fmfwd"
	"github.com/mmt/mmt-studio-gnb/odu/internal/oam/logring"
	"github.com/mmt/mmt-studio-gnb/odu/internal/oam/netconf"
	"github.com/mmt/mmt-studio-gnb/odu/internal/oam/o1rpc"
	"github.com/mmt/mmt-studio-gnb/odu/internal/oam/pm"
	"github.com/mmt/mmt-studio-gnb/odu/internal/radiohealth"
	"github.com/mmt/mmt-studio-gnb/odu/internal/rrm"
	"github.com/mmt/mmt-studio-gnb/odu/internal/sib"
	"github.com/mmt/mmt-studio-gnb/odu/internal/webservice"
)

// buildSHA / buildTime stamped in by packaging/build.sh.
var (
	buildSHA  = "dev"
	buildTime = "unknown"
)

func mustAssociationLogger(base logpkg.Logger, ctx logpkg.AssociationContext) logpkg.Logger {
	child, err := logpkg.WithAssociation(base, ctx)
	if err != nil {
		log.Fatalf("association log context: %v", err)
	}
	return child
}

// Logger setup is handled by libs/logger — see main(). The old
// inline stdLogger has been replaced so per-module level filtering
// from log_module_levels works.

// configuredSIB1 converts the complete deployment block and resolves the
// explicit Other-SI schedule against the active cell geometry. It never
// starts from a package reference profile.
func configuredSIB1(cfg config.Config, slotsPerFrame int) (sib.Config, error) {
	out, err := sib.ConfigFrom(cfg.SIB1)
	if err != nil {
		return sib.Config{}, err
	}
	// The Msg3 / DCI 0_0 transform precoding the scheduler applies is the
	// one SIB1 announces (SCF encoding: 0 enabled).
	if v := cfg.SchedulerRadio.ULTransformPrecoding; v != nil && *v == 0 {
		out.Msg3TransformPrecoder = true
	}
	if cfg.SIB.OtherSI == nil {
		return sib.Config{}, fmt.Errorf(
			"sib.other_si is required (use [] for a SIB1-only cell)")
	}
	out.OtherSI, err = sib.ResolveOtherSI(
		*cfg.SIB.OtherSI, out.SIWindowLength, slotsPerFrame)
	if err != nil {
		return sib.Config{}, err
	}
	return out, nil
}

func ssbPeriodicityEnum(ms uint8) (uint8, error) {
	switch ms {
	case 5:
		return 0, nil
	case 10:
		return 1, nil
	case 20:
		return 2, nil
	case 40:
		return 3, nil
	case 80:
		return 4, nil
	case 160:
		return 5, nil
	default:
		return 0, fmt.Errorf("ssbPeriodicity=%d is not an NRM period in milliseconds (want 5,10,20,40,80,160)", ms)
	}
}

func subcarrierSpacingEnum(kHz uint16) (uint8, error) {
	switch kHz {
	case 15:
		return 0, nil
	case 30:
		return 1, nil
	case 60:
		return 2, nil
	case 120:
		return 3, nil
	case 240:
		return 4, nil
	default:
		return 0, fmt.Errorf("ssbSubCarrierSpacing=%d is not a local RRC SubcarrierSpacing value (want 15,30,60,120,240 kHz)", kHz)
	}
}

// smoRadioApplier is the runtime hook used by the web/SMO writer after boot.
// A cell reconfiguration spans the active C cell, MIB, SIB1, scheduler state,
// and (for an external PHY) a P5 CONFIG/START ladder. Those consumers do not
// yet expose one atomic bundle commit, so accepting any live write could leave
// a mixture of old and new radio state. Fail closed before the first mutation;
// boot remains the only supported commit point for SMO/local cell data.
func smoRadioApplier(cfg *config.Config, log applyLogger) func(smoRadio) error {
	return func(r smoRadio) error {
		_ = cfg
		_ = log
		_ = r
		return liveSMORadioWriteError()
	}
}

// mibConfig is the MIB the deployment asks for — all of it.
//
// There is no built-in MIB behind this any more. Every value comes from
// the configuration and a missing one is an error naming the key,
// because a compiled-in default is indistinguishable at runtime from a
// value an operator chose: a cell nobody configured would look exactly
// like a cell somebody did, while being undiscoverable to every UE.
//
// The gathering (which block each value comes from, and the fact that
// subCarrierSpacingCommon is radio.scs_common rather than a second copy
// under mib:) is config.Config.MIBBlock's job, so there is one answer
// to "where does this value come from" rather than one here and one
// there.
func mibConfig(cfg config.Config) (sib.MIBConfig, error) {
	return sib.MIBFromParams(cfg.MIBBlock())
}

// rrcSetupConfig is the DEDICATED configuration handed to a UE.
//
// The scheduler arms PUCCH receptions from these values, so
// bridge.CheckRadioConfig compares the two at bring-up: a deployment
// that moves the UE's SR resource without moving the scheduler's gets a
// gNB listening where nothing transmits.
func rrcSetupConfig(cfg config.Config) (sib.RRCSetupConfig, error) {
	rc, err := sib.RRCSetupConfigFrom(cfg.RRCDedicated)
	if err != nil {
		return rc, err
	}
	if v := cfg.SchedulerRadio.ULTransformPrecoding; v != nil && *v == 0 {
		rc = rc.WithMsg3TransformPrecoder(true)
	}
	// The xOverhead the scheduler sizes the UE's data with is the one the
	// RRCSetup signals.
	var dl, ul uint8
	if v := cfg.SchedulerRadio.DLDataXOverhead; v != nil {
		dl = *v
	}
	if v := cfg.SchedulerRadio.ULDataXOverhead; v != nil {
		ul = *v
	}
	rc, err = rc.WithXOverhead(dl, ul)
	if err != nil {
		return rc, err
	}
	// The slot formats the cell announces are its own pattern's, so the
	// combination the UE is given and the indication the scheduler sends
	// are one derivation (TS 38.213 11.1.1).
	p, perr := cell.Resolve(cfg)
	if perr != nil {
		return rc, perr
	}
	rc, err = rc.WithSlotFormats(cell.DLSymbolsPerSlot(p.SlotConfig, len(p.SlotDir)),
		cell.ULSymbolsPerSlot(p.SlotConfig, len(p.SlotDir)), int64(p.SCSCommon))
	if err != nil {
		return rc, err
	}
	// dl-DataToUL-ACK from the same pattern (TS 38.213 9.2.3), at or above
	// the peer's turnaround requirement.
	if cfg.SIB1.PDSCHTimeDomainAlloc == nil {
		return rc, fmt.Errorf("sib1.pdsch_time_domain_allocations is required to derive dl-DataToUL-ACK")
	}
	var floor int64
	if v := cfg.Scheduler.PeerMinK1Slots; v != nil {
		floor = int64(*v)
	}
	return rc.WithDLDataToULACK(p, *cfg.SIB1.PDSCHTimeDomainAlloc, floor)
}

// configuredHARQProcesses decodes the checked-in NR-RRC ASN.1 enumeration
// nrofHARQ-ProcessesForPDSCH {n2,n4,n6,n10,n12,n16} and, as index 6, the
// n32 of nrofHARQ-ProcessesForPDSCH-v1700 (TS 38.331 6.3.2, a
// non-terrestrial cell). The scheduler and MAC receive this same value
// before their storage is allocated; there is no independent HARQ-process
// default in DU-C.
func configuredHARQProcesses(v int64) (uint32, error) {
	values := [...]uint32{2, 4, 6, 10, 12, 16, 32}
	if v < 0 || v >= int64(len(values)) {
		return 0, fmt.Errorf("pdsch_nrof_harq_processes enumeration %d is outside 0..%d", v, len(values)-1)
	}
	return values[v], nil
}

// validateEffective runs every startup check on the configuration the
// O-DU would build from one startup document and one O1 tree: the O1
// datastore mapping (3GPP attributes, vendor containers, RRMPolicyRatio),
// runtime validation, the resolved cell, the MIB, SIB1 and RRCSetup
// builders and the scheduler-radio policy. The NETCONF pre-commit check
// and the local startup editor share it, so neither path can accept a
// configuration the process would refuse at start.
func validateEffective(startup config.Config, dev *o1nrm.Device) error {
	candidate := startup
	if _, err := config.ApplyO1Datastore(&candidate, dev); err != nil {
		return fmt.Errorf("O1 datastore: %w", err)
	}
	if err := candidate.ValidateRuntime(); err != nil {
		return err
	}
	resolved, err := cell.Resolve(candidate)
	if err != nil {
		return fmt.Errorf("cell configuration: %w", err)
	}
	if candidate.Cell.PCI != int(resolved.PhysCellID) {
		return fmt.Errorf("cell.pci=%d conflicts with radio.pci=%d", candidate.Cell.PCI, resolved.PhysCellID)
	}
	sib1Config, err := configuredSIB1(candidate, resolved.SlotsPerFrame)
	if err != nil {
		return fmt.Errorf("SIB1 configuration: %w", err)
	}
	rrcConfig, err := rrcSetupConfig(candidate)
	if err != nil {
		return fmt.Errorf("RRC dedicated configuration: %w", err)
	}
	mib, err := mibConfig(candidate)
	if err != nil {
		return fmt.Errorf("MIB configuration: %w", err)
	}
	if _, err := sib.BuildMIBTable(mib); err != nil {
		return fmt.Errorf("MIB build: %w", err)
	}
	if _, err := sib.BuildSIB1(sib1Config); err != nil {
		return fmt.Errorf("SIB1 build: %w", err)
	}
	if _, err := sib.BuildRRCSetup(rrcConfig); err != nil {
		return fmt.Errorf("RRCSetup build: %w", err)
	}
	if _, err := candidate.SchedulerRadio.ToPolicy(); err != nil {
		return fmt.Errorf("scheduler radio policy: %w", err)
	}
	if got := len(candidate.Scheduler.ToPolicy()); got != schedulerPolicyLeaves {
		return fmt.Errorf("mmtSchedulerPolicy carries %d of %d leaves", got, schedulerPolicyLeaves)
	}
	return nil
}

// schedulerPolicyLeaves is the number of leaves of mmtSchedulerPolicy: every
// yaml-tagged field of config.SchedulerConfig, all mandatory.
var schedulerPolicyLeaves = reflect.TypeOf(config.SchedulerConfig{}).NumField()

func rrmSliceLimit(raw config.RRMSliceLimitConfig) rrm.SliceLimit {
	if strings.EqualFold(strings.TrimSpace(raw.Mode), "unlimited") {
		return rrm.UnlimitedSliceLimit()
	}
	return rrm.SliceLimit{Mode: rrm.SliceLimitLimited, Value: raw.Value}
}

func rrmSliceBudget(raw config.RRMSliceLimitsConfig) rrm.SliceBudget {
	return rrm.SliceBudget{
		MaxUEs:     rrmSliceLimit(raw.MaxUEs),
		DRBBudget:  rrmSliceLimit(raw.DRBBudget),
		PRBCeiling: rrmSliceLimit(raw.PRBCeiling),
	}
}

// schedulerSlicePolicy is the scheduler's view of the RRMPolicyRatio PRB
// entries (config.SchedulerSliceConfig -> bridge.SlicePolicy).
func schedulerSlicePolicy(raw config.SliceAdmissionConfig) []bridge.SlicePolicy {
	out := make([]bridge.SlicePolicy, 0, len(raw.SchedulerSlices))
	for _, s := range raw.SchedulerSlices {
		e := bridge.SlicePolicy{SST: s.SST,
			DLMaxPct: s.DLMaxPct, DLMinPct: s.DLMinPct, DLDedicatedPct: s.DLDedicatedPct,
			ULMaxPct: s.ULMaxPct, ULMinPct: s.ULMinPct, ULDedicatedPct: s.ULDedicatedPct,
			DLRBStart: s.DLRBStart, DLRBCount: s.DLRBCount, ULRBStart: s.ULRBStart, ULRBCount: s.ULRBCount}
		if s.SD != nil {
			e.SDPresent, e.SD = true, *s.SD
		}
		out = append(out, e)
	}
	return out
}

func rrmSlicePolicy(raw config.SliceAdmissionConfig) rrm.SliceAdmissionPolicy {
	policy := rrm.SliceAdmissionPolicy{Unknown: rrm.UnknownSliceReject, Budgets: make(map[rrm.SliceKey]rrm.SliceBudget, len(raw.SliceBudgets))}
	if strings.EqualFold(strings.TrimSpace(raw.UnknownSlicePolicy), "use-default") {
		policy.Unknown = rrm.UnknownSliceUseDefault
		if raw.DefaultSliceBudget != nil {
			budget := rrmSliceBudget(*raw.DefaultSliceBudget)
			policy.DefaultBudget = &budget
		}
	}
	for _, rawBudget := range raw.SliceBudgets {
		key := rrm.SliceKey{SST: rawBudget.SST}
		if rawBudget.SD != nil {
			key.SDPresent = true
			key.SD = *rawBudget.SD
		}
		policy.Budgets[key] = rrmSliceBudget(rawBudget.RRMSliceLimitsConfig)
	}
	return policy
}

func main() {
	var cfg config.Config
	postParse := cfg.ApplyFlags(flag.CommandLine)
	cfgPath := flag.String("config", os.Getenv("GNB_CONFIG"), "path to mandatory YAML config")
	flag.Parse()

	loaded, err := config.LoadFile(*cfgPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	cfg = loaded
	if err := cfg.ApplyEnv(); err != nil {
		log.Fatalf("config environment: %v", err)
	}
	postParse()

	// The cell is built from the persisted O1 running tree before ordinary
	// runtime validation or any cell artifact exists: the 3GPP attributes,
	// the vendor augmentation containers and the RRMPolicyRatio entries
	// (odu/internal/config/o1scope.go). The startup document contributes
	// only the bootstrap values; a missing store leaves NewDatastore empty,
	// which the strict mapper rejects, so nothing falls back to YAML.
	startupCfg := cfg
	o1cfg := cfg.Management.Protocols.O1
	if !o1cfg.Enable || strings.TrimSpace(o1cfg.StorePath) == "" {
		log.Fatal("management.protocols.o1 must be enabled with a persisted store_path: the O-DU builds its cell from the O1 datastore")
	}
	o1ds := netconf.NewDatastore()
	if err := o1ds.SetStorePath(strings.TrimSpace(o1cfg.StorePath)); err != nil {
		log.Fatalf("netconf: load store %s: %v", o1cfg.StorePath, err)
	}
	source, err := config.ApplyO1Datastore(&cfg, o1ds.Running())
	if err != nil {
		log.Fatalf("O1 datastore: %v", err)
	}
	log.Printf("O1 datastore: ManagedElement=%s GNBDUFunction=%s NRCellDU=%s initialDLBWP=%s initialULBWP=%s",
		source.ManagedElementID, source.GNBDUFunctionID, source.NRCellDUID, source.InitialDLBWPID, source.InitialULBWPID)
	if err := cfg.ValidateRuntime(); err != nil {
		log.Fatalf("configuration rejected:\n%v", err)
	}
	// Every later commit is checked the same way before it is accepted.
	o1ds.SetValidator(func(dev *o1nrm.Device) error { return validateEffective(startupCfg, dev) })

	// Resolve and build every deployment-owned cell artifact before EAL, C,
	// sockets, goroutines, or protocol managers can observe partial state.
	resolvedCell, err := cell.Resolve(cfg)
	if err != nil {
		log.Fatalf("cell configuration: %v", err)
	}
	if cfg.Cell.PCI != int(resolvedCell.PhysCellID) {
		log.Fatalf("cell.pci=%d conflicts with radio.pci=%d", cfg.Cell.PCI, resolvedCell.PhysCellID)
	}
	activeSIB1, err := configuredSIB1(cfg, resolvedCell.SlotsPerFrame)
	if err != nil {
		log.Fatalf("SIB1 configuration: %v", err)
	}
	activeRRC, err := rrcSetupConfig(cfg)
	if err != nil {
		log.Fatalf("RRC dedicated configuration: %v", err)
	}
	activeMIB, err := mibConfig(cfg)
	if err != nil {
		log.Fatalf("MIB configuration: %v", err)
	}
	mibTable, err := sib.BuildMIBTable(activeMIB)
	if err != nil {
		log.Fatalf("MIB build: %v", err)
	}
	sib1Payload, err := sib.BuildSIB1(activeSIB1)
	if err != nil {
		log.Fatalf("SIB1 build: %v", err)
	}
	// F1 Setup carries the bare MIB and SIB1 IEs (TS 38.473 clause 9.3.1
	// gNB-DU System Information -> TS 38.331 clause 6.2.2), not the BCCH
	// message containers the MAC broadcasts.
	mibIE, err := sib.BuildMIBIE(activeMIB)
	if err != nil {
		log.Fatalf("MIB IE build: %v", err)
	}
	sib1IE, err := sib.BuildSIB1IE(activeSIB1)
	if err != nil {
		log.Fatalf("SIB1 IE build: %v", err)
	}
	var localConfig *configconsole.Manager
	if cfg.Webservice.LocalConfig.Enabled {
		absoluteConfigPath, err := filepath.Abs(*cfgPath)
		if err != nil {
			log.Fatalf("local config: resolve startup path: %v", err)
		}
		localConfig, err = configconsole.New(configconsole.Options{
			Policy: cfg.Webservice.LocalConfig, ConfigPath: absoluteConfigPath,
			Instance: cfg.Management.Protocols.F1.GNBDUName, Role: "o-du",
			Effective: cfg,
			Validator: func(raw []byte) error {
				candidate, err := config.Decode(raw)
				if err != nil {
					return err
				}
				return validateEffective(candidate, o1ds.Running())
			},
			Canonicalize: func(raw []byte) (any, error) { return config.Decode(raw) },
		})
		if err != nil {
			log.Fatalf("local config: %v", err)
		}
	}
	localRadioPolicy, err := cfg.SchedulerRadio.ToPolicy()
	if err != nil {
		log.Fatalf("scheduler_radio configuration: %v", err)
	}
	radioResources, err := sib.RadioResourcesToUEConfig(
		activeRRC,
		activeSIB1,
		sib.RadioResourcePolicy{
			Local:         localRadioPolicy,
			Cell:          resolvedCell,
			DRBLCIDOffset: *cfg.Access.DRBLogicalChannel.LCIDOffset,
		})
	if err != nil {
		log.Fatalf("radio-resource configuration: %v", err)
	}
	// The earliest slot after a DCI any PUSCH can be armed in: the
	// smallest k2 of the broadcast ladder the scheduler selects from.
	ulK2Min64, ok := sib.MinPUSCHK2(radioResources)
	if !ok {
		log.Fatalf("radio-resource configuration: no PUSCH time-domain rows were projected")
	}
	ulK2Min := uint16(ulK2Min64)
	rachResources := sib.RACHResourcesToUEConfig(activeSIB1)

	type scheduledSI struct {
		broadcastType uint8
		raw           []byte
		schedule      bridge.SISchedule
	}
	var otherSIPayloads []scheduledSI
	otherSITargets := make(map[uint8]siDeliveryTarget)
	for _, entry := range activeSIB1.OtherSI {
		contents := make([]sib.SIBContent, 0, len(entry.SIBs))
		for _, sibType := range entry.SIBs {
			content, err := sib.OtherSIContentFor(sibType, cfg.OtherSI)
			if err != nil {
				log.Fatalf("SIB%d configuration: %v", sibType, err)
			}
			if content == (sib.SIBContent{}) {
				log.Fatalf("SIB%d is scheduled but has no configured payload", sibType)
			}
			contents = append(contents, content)
		}
		raw, err := sib.BuildSystemInformation(contents)
		if err != nil {
			log.Fatalf("SI message %v build: %v", entry.SIBs, err)
		}
		schedule := bridge.SISchedule{
			PeriodicityRF:     entry.PeriodicityRF,
			WindowPosition:    entry.WindowPosition,
			WindowLengthSlots: entry.WindowLengthSlots,
			SlotsPerFrame:     entry.SlotsPerFrame,
		}
		broadcastType := uint8(entry.SIBs[0])
		otherSIPayloads = append(otherSIPayloads, scheduledSI{
			broadcastType: broadcastType,
			raw:           raw,
			schedule:      schedule,
		})
		for _, sibType := range entry.SIBs {
			otherSITargets[uint8(sibType)] = siDeliveryTarget{
				broadcastType: broadcastType,
				schedule:      schedule,
			}
		}
	}

	log.Printf("odu start: build=%s @ %s, config=%s", buildSHA, buildTime, *cfgPath)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var capture *runobs.Manager
	if cfg.Diagnostics.Enabled {
		if localConfig == nil {
			log.Fatal("diagnostics: enabled capture requires the local maintenance console")
		}
		capture, err = runobs.NewManager(ctx, cfg.Diagnostics)
		if err != nil {
			log.Fatalf("diagnostics: %v", err)
		}
		// Transport endpoints of each stream, from this DU's effective
		// configuration, so the SMO can name a frame's sides (MAC/PHY, F1AP,
		// GTP-U, E2AP) next to the addresses. Labels only; nothing is selected.
		nf := cfg.NFAPI
		capture.SetStreamEndpoints("nfapi-p5", []runobs.Endpoint{{Layer: "MAC", Address: nf.P5ListenAddr, Local: true}, {Layer: "PHY"}})
		capture.SetStreamEndpoints("nfapi-p7", []runobs.Endpoint{{Layer: "MAC", Address: runobs.HostPort(nf.P7BindAddr, nf.P7BindPort), Local: true}, {Layer: "PHY", Address: runobs.HostPort(nf.P7PeerAddr, nf.P7PeerPort)}})
		f1Endpoints := []runobs.Endpoint{{Layer: "F1AP", Address: cfg.Management.Protocols.F1.LocalAddr, Local: true}}
		for _, cu := range cfg.Management.Protocols.F1.CU {
			f1Endpoints = append(f1Endpoints, runobs.Endpoint{Layer: "F1AP", Address: cu})
		}
		capture.SetStreamEndpoints("f1-c", f1Endpoints)
		capture.SetStreamEndpoints("f1-u", []runobs.Endpoint{{Layer: "GTP-U", Address: cfg.GTPU.F1UBindAddr, Local: true}, {Layer: "GTP-U"}})
		e2Endpoints := []runobs.Endpoint{{Layer: "E2AP", Address: cfg.Management.Protocols.E2.LocalAddr, Local: true}}
		for _, ric := range cfg.Management.Protocols.E2.RIC {
			e2Endpoints = append(e2Endpoints, runobs.Endpoint{Layer: "E2AP", Address: ric})
		}
		capture.SetStreamEndpoints("e2", e2Endpoints)
	}

	logRing, err := logring.New(cfg.LogRingEntries)
	if err != nil {
		log.Fatalf("log ring configuration: %v", err)
	}
	// Every DU log record carries the MAC's radio time (SFN/slot of the
	// latest SLOT.indication) once the PNF clock runs; the relayed L1 lines
	// get the MAC time at which the DU received them.
	logRing.SetRadioClock(func() (string, string, bool) {
		sfn, slot, ok := bridge.LiveSFNSlot()
		if !ok {
			return "", "", false
		}
		return strconv.Itoa(int(sfn)), strconv.Itoa(int(slot)), true
	})
	pendingRA, err := access.NewPendingRA(cfg.Access.PendingRAEntries, cfg.Access.PendingRATTL)
	if err != nil {
		log.Fatalf("access configuration: %v", err)
	}
	logFilePath := cfg.LogFile
	if logFilePath == "" {
		// The estate launcher (deployments/oai-pnf/run-full-gnb.sh) names the
		// O-DU's log file in GNB_LOG_FILE; the journal rate-limits a busy
		// unit (journald "Suppressed N messages", 67k per interval on the rig
		// on 2026-10-03), so the file is the complete record.
		logFilePath = os.Getenv("GNB_LOG_FILE")
	}
	logger, logSink, err := logpkg.NewWithFile(logpkg.Config{
		Service:       "odu",
		Level:         cfg.LogLevel,
		Format:        cfg.LogFormat,
		ModuleLevels:  cfg.LogModuleLevels,
		ExtraHandlers: []slog.Handler{logRing.Handler()},
		FileLog: logpkg.FileLogConfig{
			Path:       logFilePath,
			MaxBytes:   cfg.LogFileMaxBytes,
			MaxBackups: cfg.LogFileMaxBackups,
		},
	})
	if err != nil {
		log.Fatalf("logger: %v", err)
	}
	if logSink != nil {
		defer logSink.Close()
	}
	if !bridge.SetLogPolicy(cfg.LogLevel, cfg.LogFormat, cfg.CLogModuleLevels, logger) {
		log.Fatalf("[main] configured C data-path logging policy was rejected")
	}
	nativeLogs, err := bridge.NativeLogRuntime(cfg.LogLevel, cfg.CLogModuleLevels)
	if err != nil {
		log.Fatalf("native log control: %v", err)
	}
	if err := localConfig.AttachLogControl(ctx, configconsole.GoLogEngine(logger), configconsole.LogEngine{Name: "c", LevelPath: "log_level", ModulesPath: "c_log_module_levels", Runtime: nativeLogs}); err != nil {
		log.Fatalf("log control: %v", err)
	}
	if err := localConfig.AttachLogStorage(logRing, logSink); err != nil {
		log.Fatalf("log storage: %v", err)
	}

	// ── Step 2a: DPDK EAL. On the DPDK build the C runtime's mempools and
	//   rings are rte_* objects, so the EAL must come up before bridge.Init
	//   creates them. A no-op on the heap build (gnb_eal_init is stubbed,
	//   EALRunning stays false), so the dev/tester loop is unaffected.
	if err := bridge.InitEAL(bridge.EALConfig{
		Lcores:      cfg.Bridge.HotCores,
		SocketMemMB: cfg.Bridge.SocketMemMB,
		HugeDir:     cfg.Bridge.HugeDir,
		FilePrefix:  cfg.Bridge.FilePrefix,
	}); err != nil {
		log.Fatalf("bridge.InitEAL: %v", err)
	} else if bridge.EALRunning() && cfg.Bridge.MemoryBackend == "dpdk" {
		logger.Infof("[main] DPDK EAL initialised (data path on DPDK)")
		defer bridge.ShutdownEAL()
	} else if bridge.EALRunning() {
		log.Fatal("configuration selects heap memory backend, but this ODU was built with DPDK")
	} else if cfg.Bridge.MemoryBackend == "dpdk" {
		log.Fatal("configuration selects DPDK memory backend, but this ODU was built with the heap backend")
	} else {
		logger.Infof("[main] heap memory backend selected by bridge.memory_backend")
	}

	// Step 2-3: fail-closed C data-path bring-up. Runtime validation has
	// already proved every pointer-backed policy key is present.
	oaiProfile := cfg.NFAPI.PeerProfile == "oai-pnf"
	var p5Manager *odunfapi.Manager
	// localL1 is the OAI L1 this O-DU owns (nfapi.local_l1); nil when the
	// PNF is supervised outside this process.
	var localL1 *l1host.Supervisor
	var p5StartSlots atomic.Uint64
	harqProcesses, err := configuredHARQProcesses(*cfg.RRCDedicated.PDSCHNrofHARQProcesses)
	if err != nil {
		log.Fatalf("RRC HARQ process configuration: %v", err)
	}
	if err := bridge.Init(bridge.Config{
		MaxUEs:                     uint32(cfg.Cell.MaxUEs),
		HARQProcesses:              harqProcesses,
		RALoadWindowMS:             cfg.Bridge.RALoadWindowMS,
		CmdRingSlots:               cfg.Bridge.CmdRingSlots,
		EventRingSlots:             cfg.Bridge.EventRingSlots,
		SlotRingSlots:              cfg.Bridge.SlotRingSlots,
		F1URxRingSlots:             cfg.Bridge.F1URxRingSlots,
		L2MaxCatchupSlots:          cfg.Bridge.L2MaxCatchupSlots,
		WorkerIdleSleepUS:          cfg.Bridge.WorkerIdleSleepUS,
		ShutdownDrainTimeoutMS:     cfg.Bridge.ShutdownDrainTimeoutMS,
		ShutdownDrainPollUS:        cfg.Bridge.ShutdownDrainPollUS,
		F1UDDDSPeriodMS:            cfg.Bridge.F1UDDDSPeriodMS,
		F1UDesiredBufferBytes:      cfg.Bridge.F1UDesiredBufferBytes,
		GTPKeepaliveEnabled:        *cfg.Bridge.GTPKeepaliveEnabled,
		GTPKeepalivePollMS:         cfg.Bridge.GTPKeepalivePollMS,
		GTPKeepaliveEchoPeriodMS:   cfg.Bridge.GTPKeepaliveEchoPeriodMS,
		GTPKeepaliveMissThreshold:  cfg.Bridge.GTPKeepaliveMissThreshold,
		NFAPIExternal:              cfg.NFAPI.P7External,
		NFAPIBindAddr:              cfg.NFAPI.P7BindAddr,
		NFAPIPeerAddr:              cfg.NFAPI.P7PeerAddr,
		NFAPIPeerPort:              cfg.NFAPI.P7PeerPort,
		NFAPIBindPort:              cfg.NFAPI.P7BindPort,
		NFAPIOAIProfile:            oaiProfile,
		NFAPIPhySupportsSRS:        *cfg.Bridge.NFAPIPhySupportsSRS,
		NFAPIPhySupportsCSIRS:      *cfg.Bridge.NFAPIPhySupportsCSIRS,
		NFAPIPhySupportsPRS:        *cfg.Bridge.NFAPIPhySupportsPRS,
		NFAPIPhySupportsPUCCH:      *cfg.Bridge.NFAPIPhySupportsPUCCH,
		NFAPIPhySupportsUCIOnPUSCH: *cfg.Bridge.NFAPIPhySupportsUCIOnPUSCH,
		NFAPIPhySupportsDFTSOFDM:   *cfg.Bridge.NFAPIPhySupportsDFTSOFDM,
		NFAPIPhyPUSCHMaxPTRSPorts:  *cfg.Bridge.NFAPIPhyPUSCHMaxPTRSPorts,
		OAIStatsLogPeriodFrames:    *cfg.Bridge.OAIStatsLogPeriodFrames,
		EmitTimingLogEveryErrors:   *cfg.Bridge.EmitTimingLogEveryErrors,
		NFAPISlotAdvance:           cfg.NFAPI.SlotAdvance,
		NFAPITimingWindow:          *cfg.NFAPI.TimingWindow,
		NFAPIPhyID:                 cfg.NFAPI.PhyID,
		NFAPIInternalMu:            resolvedCell.SCSCommon,
		NFAPIInternalULK2Min:       ulK2Min,
		NFAPIInternalPendingSlots:  cfg.NFAPI.InternalPHYPendingEntries,
	}); err != nil {
		log.Fatalf("bridge.Init: %v", err)
	} else {
		defer bridge.Shutdown()
		if cfg.NFAPI.P7External {
			logger.Infof("nfapi P7 external transport: udp bind :%d -> peer %s:%d (profile %s)",
				cfg.NFAPI.P7BindPort, cfg.NFAPI.P7PeerAddr, cfg.NFAPI.P7PeerPort,
				cfg.NFAPI.PeerProfile)
		}

		// Dedicated RRC and SIB1 feed the scheduler from the same explicit
		// objects whose payloads were built during preflight. These complete
		// policies must be accepted before CellRadio constructs the per-cell
		// scheduler; gnb_cell_init snapshots them and refuses an unconfigured
		// cell rather than acquiring policy later through a hidden fallback.
		if err := bridge.ApplyRadioConfig(radioResources); err != nil {
			log.Fatalf("[main] %v", err)
		}
		if !bridge.SchedulerRadioReady() {
			log.Fatal("[main] scheduler rejected the complete configured RRC radio resources")
		}
		if bad := bridge.CheckRadioConfig(radioResources); len(bad) > 0 {
			log.Fatalf("[main] configured RRC/scheduler radio mismatch: %s", strings.Join(bad, "; "))
		}

		// The scheduler policy is split between the startup document
		// (process-local keys) and the O1 vendor augmentation
		// mmtSchedulerPolicy (SMO-managed keys); the scheduler only
		// accepts the complete set.
		pol := cfg.Scheduler.ToPolicy()
		if len(pol) != schedulerPolicyLeaves {
			log.Fatalf("[main] mmtSchedulerPolicy carries %d of %d leaves: the scheduler has no operational defaults", len(pol), schedulerPolicyLeaves)
		}
		if err := bridge.ApplySchedulerPolicy(pol); err != nil {
			log.Fatalf("[main] %v", err)
		}
		if bad := bridge.CheckSchedulerPolicy(pol); len(bad) > 0 {
			log.Fatalf("[main] configured scheduler policy mismatch: %s", strings.Join(bad, "; "))
		}
		// The RRM slice policy the scheduler applies per slot: the NRCellDU's
		// RRMPolicyRatio PRB / PRB_DL / PRB_UL entries (none = no slicing).
		if err := bridge.ApplySlicePolicy(schedulerSlicePolicy(cfg.SliceAdmission)); err != nil {
			log.Fatalf("[main] RRMPolicyRatio PRB entries refused by the scheduler: %v", err)
		}

		// SIB1's other-SI and paging search spaces, for the scheduler the
		// cell starts: it serves them where the UE listens.
		bcch, err := activeSIB1.PlanBCCH()
		if err != nil {
			log.Fatalf("[main] SIB1 search spaces for the scheduler: %v", err)
		}
		if err := bridge.PlanBCCH(bcch); err != nil {
			log.Fatalf("[main] SIB1 search spaces for the scheduler: %v", err)
		}
		// The scheduler's RRC Paging encoder (the generated codec): F1AP
		// PAGING goes out in the UE's paging occasion.
		bridge.RegisterPagingEncoder()

		// Install exactly the cell that passed the Go resolver only after both
		// policies are accepted. C performs a second trust-boundary validation,
		// constructs the per-cell scheduler, and sets valid only after success.
		if err := bridge.CellRadio(uint32(resolvedCell.PhysCellID), resolvedCell); err != nil {
			log.Fatalf("[main] resolved radio cell install: %v", err)
		}
		logger.Infof("[main] resolved cell installed (pci=%d, %d MHz, %d RB, %dx%d)",
			resolvedCell.PhysCellID, resolvedCell.DLBandwidthMHz,
			resolvedCell.DLGridSize, resolvedCell.NumTxAnt, resolvedCell.NumRxAnt)
		if bad := bridge.CheckRACHConfig(rachResources); len(bad) > 0 {
			log.Fatalf("[main] configured SIB1/PHY RACH mismatch: %s", strings.Join(bad, "; "))
		}
		logger.Infof("[main] configured scheduler, dedicated RRC, SIB1 RACH, and PHY are coherent")
		// All radio-facing broadcast artifacts were built from the explicit
		// deployment before bridge.Init. Store them unconditionally: there is
		// no compiled-in MIB or SIB1 fallback (Msg4 carries the CU's RRCSetup).
		if err := bridge.MIBTable(mibTable); err != nil {
			log.Fatalf("[main] configured MIB table install: %v", err)
		}
		if err := bridge.SetSRBLCP(activeRRC.LCPPriority,
			activeRRC.LCPPrioritisedBitRate, activeRRC.LCPBucketSizeDuration); err != nil {
			log.Fatalf("[main] configured SRB1 LCP install: %v", err)
		}
		if err := bridge.SIBroadcast(1, false, sib1Payload, nil); err != nil {
			log.Fatalf("[main] configured SIB1 install: %v", err)
		}
		logger.Infof("[main] configured MIB (%d entries) and SIB1 (%d B) installed",
			sib.MIBSFNCount, len(sib1Payload))
		for _, payload := range otherSIPayloads {
			// Store the validated physical schedule and payload while
			// disabled. If the subsequent enable enqueue fails, DU-C is
			// left with a complete but silent entry rather than an
			// unscheduled broadcast.
			if err := bridge.SIBroadcast(
				payload.broadcastType, false, payload.raw, &payload.schedule); err != nil {
				log.Fatalf("[main] configured SI payload for SIB%d install: %v",
					payload.broadcastType, err)
			}
			if err := bridge.SIBroadcast(
				payload.broadcastType, true, nil, &payload.schedule); err != nil {
				log.Fatalf("[main] configured SI payload for SIB%d enable: %v",
					payload.broadcastType, err)
			}
			logger.Infof("[main] configured SI payload for SIB%d stored and enabled (%d B, rf%d, p=%d, w=%d slots, N=%d)",
				payload.broadcastType, len(payload.raw),
				payload.schedule.PeriodicityRF, payload.schedule.WindowPosition,
				payload.schedule.WindowLengthSlots, payload.schedule.SlotsPerFrame)
		}
		if err := bridge.LaunchWorkers(); err != nil {
			log.Fatalf("bridge.LaunchWorkers: %v", err)
		}
		// oai-pnf profile: the P5 configuration plane (SCTP VNF —
		// OAI's PNF connects to us, we walk it through the nFAPI
		// prologue + PARAM/CONFIG/START and hand it our P7 endpoint).
		if oaiProfile {
			pnfPhyConfig, err := cfg.DecodePNFPhyConfig()
			if err != nil {
				log.Fatalf("nfapi PNF PHY configuration: %v", err)
			}
			p5mgr, err := odunfapi.New(odunfapi.Config{
				ListenAddr:           cfg.NFAPI.P5ListenAddr,
				MaxAssociations:      cfg.NFAPI.P5MaxAssociations,
				PPID:                 cfg.NFAPI.P5PPID,
				P7VNFAddr:            cfg.NFAPI.P7VNFAddr,
				P7VNFPort:            cfg.NFAPI.P7BindPort,
				PhyID:                cfg.NFAPI.PhyID,
				PNFPhyID:             *cfg.NFAPI.PNFPhyID,
				PNFPhyConfig:         pnfPhyConfig,
				Cell:                 resolvedCell,
				TimingWindow:         *cfg.NFAPI.TimingWindow,
				TimingInfoMode:       *cfg.NFAPI.TimingInfoMode,
				TimingInfoPeriod:     *cfg.NFAPI.TimingInfoPeriod,
				ResponseTimeout:      cfg.NFAPI.P5ResponseTimeout,
				StartResponseTimeout: cfg.NFAPI.P5StartResponseTimeout,
				BCHPayloadFlag:       *cfg.NFAPI.BCHPayloadFlag,
				MIB:                  *cfg.NFAPI.MIB,
				BeamIDs:              append([]uint8(nil), cfg.NFAPI.BeamIDs...),
				RSSIMeasurement:      *cfg.NFAPI.RSSIMeasurement,
				VendorTagF002:        *cfg.NFAPI.VendorTagF002,
				VendorTagA002:        *cfg.NFAPI.VendorTagA002,
			}, logpkg.Module(logger, "p5"))
			if err != nil {
				log.Fatalf("nfapi p5: %v", err)
			} else {
				p5Manager = p5mgr
				if bad := p5mgr.CheckAgainstSIB1(rachResources); len(bad) > 0 {
					for _, b := range bad {
						log.Fatalf("[main] RACH incoherent between SIB1 and the PHY: %s", b)
					}
				} else {
					logpkg.Module(logger, "p5").Infof("RACH configuration coherent across SIB1, scheduler and PHY: prach_config_index=%d msg1_fdm=%d msg1_frequency_start=%d zero_correlation_zone=%d preamble_received_target_power=%d preamble_trans_max=%d power_ramping_step=%d ra_response_window_slots=%d",
						activeSIB1.PrachConfigIndex, activeSIB1.Msg1FDM, activeSIB1.Msg1FrequencyStart,
						activeSIB1.ZeroCorrZoneConfig, activeSIB1.PreambleRxTargetPwr,
						activeSIB1.PreambleTransMax, activeSIB1.PowerRampingStep, radioResources["ra-response-window-slots"])
				}
				p5mgr.OnRunning(func() {
					count, _ := bridge.P7Liveness()
					p5StartSlots.Store(count)
					logpkg.Module(logger, "p5").Infof("P7 timing source active: PNF START.response received; phy_id=%d pnf_phy_id=%d local_endpoint=%s:%d timing_window=%d timing_mode=%#02x timing_period=%d",
						cfg.NFAPI.PhyID, *cfg.NFAPI.PNFPhyID, cfg.NFAPI.P7VNFAddr, cfg.NFAPI.P7BindPort,
						*cfg.NFAPI.TimingWindow, *cfg.NFAPI.TimingInfoMode, *cfg.NFAPI.TimingInfoPeriod)
				})
				if err := p5mgr.Start(ctx); err != nil {
					log.Fatalf("nfapi p5 start: %v", err)
				} else {
					defer p5mgr.Stop()
				}
			}
			// The owned L1 starts once the P5 listener is up (the PNF
			// connects to it) and is stopped before the listener goes
			// (deferred later, so it runs first on the way out): the DU
			// and its L1 are one bundle, docs/du-l1-bundle.md.
			if l1 := cfg.NFAPI.LocalL1; l1 != nil {
				sup, err := l1host.New(l1host.Config{
					Executable:      l1.Executable,
					Args:            l1.L1Args(),
					WorkingDir:      l1.WorkingDir,
					Environment:     l1.Environment,
					RestartDelay:    l1.RestartDelay,
					RestartLimit:    l1.RestartLimit,
					RestartInterval: l1.RestartInterval,
					StopTimeout:     l1.StopTimeout,
					LogLineMaxBytes: l1.LogLineMaxBytes,
				}, logpkg.Module(logger, "l1"))
				if err != nil {
					log.Fatalf("local L1: %v", err)
				}
				if err := sup.Start(ctx); err != nil {
					log.Fatalf("local L1 start: %v", err)
				}
				defer sup.Stop()
				localL1 = sup
				logger.Infof("[main] local OAI L1 owned by this O-DU: exec=%s config=%s restart_delay=%s restart_limit=%d/%s stop_timeout=%s",
					l1.Executable, l1.ConfigFile, l1.RestartDelay, l1.RestartLimit, l1.RestartInterval, l1.StopTimeout)
			}
		}
		// F1-U GTP-U socket toward the CU-UP (TS 38.425). Once open, the DU
		// allocates a per-DRB local TEID + binds the CU-UP remote on F1 UE
		// Context Modification, and service_ul forwards UL DRB SDUs on it.
		if cfg.GTPU.F1UBindAddr != "" {
			if host, portStr, err := net.SplitHostPort(cfg.GTPU.F1UBindAddr); err != nil {
				log.Fatalf("[main] F1-U bind addr %q: %v", cfg.GTPU.F1UBindAddr, err)
			} else if port, err := strconv.ParseUint(portStr, 10, 16); err != nil {
				log.Fatalf("[main] F1-U bind port %q: %v", portStr, err)
			} else if err := bridge.F1UOpen(host, uint16(port)); err != nil {
				log.Fatalf("[main] F1-U open: %v", err)
			} else {
				logger.Infof("[main] F1-U GTP-U socket open on %s (toward CU-UP)",
					cfg.GTPU.F1UBindAddr)
			}
		}
	}

	// ── Step 4: observability + RRM scaffolding.
	counters := bridge.NewCounters()
	// The C data path's per-UE tables derive from the same capacity RRM
	// admits against. Without this the two disagree, and the smaller one
	// refuses UEs that admission has already accepted -- which is what
	// held the cell at eight.
	logger.Infof("[main] configured capacity: UEs=%d HARQ-processes=%d; scheduler, MAC/RLC entities, Msg4 and DL SRB queues share this model",
		bridge.MaxUEs(), harqProcesses)
	rrmMgr := rrm.New(rrm.Config{
		MaxUEs:                 cfg.Cell.MaxUEs,
		DRBBudget:              cfg.Cell.DRBBudget,
		PRBCeiling:             cfg.Cell.PRBCeiling,
		MetricsPublishInterval: cfg.RRM.MetricsPublishInterval,
		QoSHintEntries:         cfg.RRM.QoSHintEntries,
		SlicePolicy:            rrmSlicePolicy(cfg.SliceAdmission),
	}, counters, logpkg.Module(logger, "rrm"))
	// Apply the persisted administrative state before F1 starts, so a
	// LOCKED or SHUTTINGDOWN cell cannot admit a UE before NETCONF starts.
	applyO1Device(o1ds.Running(), rrmMgr.Cell(), logger)
	if err := rrmMgr.Start(ctx); err != nil {
		log.Fatalf("rrm.Start: %v", err)
	}
	defer rrmMgr.Stop()

	pmGP := cfg.PM.TickInterval
	pmC, err := pm.NewCollector(counters, pmGP, cfg.PM.BufferLength, cfg.PM.SubscriberQueueEntries)
	if err != nil {
		log.Fatalf("pm.NewCollector: %v", err)
	}
	pmC.Start(ctx)
	defer pmC.Stop()

	// Ph 68: TS 28.532 measCollecFile writer — dormant since the
	// package landed; now started whenever a directory is configured.
	if cfg.PM.FileDir != "" {
		fw, err := pm.NewFileWriter(pm.FileWriterConfig{
			Dir:           cfg.PM.FileDir,
			Prefix:        cfg.PM.FilePrefix,
			Vendor:        cfg.PM.Vendor,
			DNPrefix:      cfg.PM.DNPrefix,
			MeasInfoID:    cfg.PM.MeasInfoID,
			MeasObjectLDN: cfg.PM.MeasObjectLDN,
			Mkdirs:        cfg.PM.Mkdirs,
		})
		if err != nil {
			log.Fatalf("pm.NewFileWriter: %v", err)
		} else {
			fw.FollowCollector(ctx, pmC)
			logger.Infof("[main] PM file writer at %s", cfg.PM.FileDir)
		}
	}

	// Fold the C data-path counters (F1-U GTP-U, nFAPI P7 timing,
	// HARQ pool, scheduler/table drops) into the same gauge registry
	// PM scrapes, so the user-plane counters are no longer dead —
	// they surface in /pm, /pm.json and the E2SM NI/KPM indications.
	bridge.StartDPStatsBridge(ctx, counters, pmGP)

	alarms := fm.NewStore()

	// ── Step 5: F1AP toward CU-CP, with RRM admission wired.
	var f1mgr *f1ap.Manager
	if cfg.Management.Protocols.F1.Enable {
		var err error
		f1cfg := cfg.Management.Protocols.F1
		f1Log := logpkg.Module(logger, "f1ap")
		ppid, streams := uint32(f1ap.PPID), f1cfg.SCTPStreams
		f1ReadyLog := mustAssociationLogger(f1Log, logpkg.AssociationContext{
			Event: "association-state", Interface: "f1-c", State: "connected", Transport: "sctp",
			Procedure: "F1Setup", LocalEndpoint: f1cfg.LocalAddr,
			RemoteEndpoint: strings.Join(f1cfg.CU, ","), PeerNode: "gnb-cu-cp", PPID: &ppid, Streams: &streams,
		})
		f1DownLog := mustAssociationLogger(f1Log, logpkg.AssociationContext{
			Event: "association-state", Interface: "f1-c", State: "down", Transport: "sctp",
			Procedure: "F1Setup", LocalEndpoint: f1cfg.LocalAddr,
			RemoteEndpoint: strings.Join(f1cfg.CU, ","), PeerNode: "gnb-cu-cp", PPID: &ppid, Streams: &streams,
		})
		f1mgr, err = f1ap.New(f1cfg, f1Log)
		if err != nil {
			log.Fatalf("f1ap.New: %v", err)
		} else {
			if gate, ok := rrmMgr.F1APGate().(f1ap.AdmissionGate); ok {
				// Build the mandatory F1 served-cell IE from the same resolved
				// radio, SIB1, MIB, and explicit NR-ARFCN values used elsewhere.
				// No nominal PLMN/cell/frequency is synthesized in F1AP.
				f1cfg := cfg.Management.Protocols.F1
				mtcSCS, mtcSCSErr := subcarrierSpacingEnum(resolvedCell.SSBSCSKHz)
				if mtcSCSErr != nil {
					log.Fatalf("f1ap measurement timing SSB SCS: %v", mtcSCSErr)
				}
				mtc, mtcErr := f1ap.BuildMeasurementTimingConfiguration(
					int64(*f1cfg.MeasurementTimingCarrierARFCN),
					mtcSCS,
					resolvedCell.SSBPeriod,
					*f1cfg.MeasurementTimingOffset,
					*f1cfg.MeasurementTimingDurationSubframes,
				)
				if mtcErr != nil {
					log.Fatalf("f1ap measurement timing configuration: %v", mtcErr)
				}
				mcc := fmt.Sprintf("%d%d%d", activeSIB1.MCC[0], activeSIB1.MCC[1], activeSIB1.MCC[2])
				var mnc strings.Builder
				for _, digit := range activeSIB1.MNC {
					mnc.WriteByte(byte('0' + digit))
				}
				servedCells, servedErr := f1ap.BuildServedCells(f1ap.ServedCellConfig{
					MCC: mcc, MNC: mnc.String(),
					NRCellIdentity: activeSIB1.CellIdentity,
					PCI:            resolvedCell.PhysCellID, TAC: activeSIB1.TAC,
					DLNRARFCN: int64(*cfg.Radio.ARFCNDL),
					ULNRARFCN: int64(*cfg.Radio.ARFCNUL),
					NRBand:    activeSIB1.Band,
					SCS:       resolvedCell.SCSCommon, Duplex: resolvedCell.FrameDuplexType,
					DLNRBs: resolvedCell.DLGridSize, ULNRBs: resolvedCell.ULGridSize,
					MeasurementTimingConfiguration: mtc,
					MIB:                            mibIE, SIB1: sib1IE,
				})
				if servedErr != nil {
					log.Fatalf("f1ap served-cell configuration: %v", servedErr)
				}
				f1mgr.SetServedCells(servedCells)
				f1mgr.SetAdmissionGate(gate)
			}
			f1mgr.OnConnected(func() {
				// Local TS 38.473 v19.3.0 clause 8.2.3 and TS 38.472
				// v19.0.0 clause 7: F1 is ready only after F1 Setup completes;
				// configured SCTP stream separation remains visible here.
				f1ReadyLog.Infof("F1-C interface connected: F1SetupResponse accepted; gnb_du_id=%d gnb_du_name=%s nr_cell_identity=%d pci=%d tac=%d served_cells=1 setup_timeout=%ds setup_max_retries=%d",
					f1cfg.GNBDUID, f1cfg.GNBDUName, activeSIB1.CellIdentity, resolvedCell.PhysCellID, activeSIB1.TAC,
					f1cfg.ProcTimeoutSecs, f1cfg.SetupMaxRetries)
			})
			f1mgr.OnDown(func() {
				f1DownLog.Warnf("F1-C interface down: SCTP association lost or stopped; gnb_du_id=%d reconnect_min=%s reconnect_max=%s",
					f1cfg.GNBDUID, f1cfg.SCTPPolicy.SCTPReconnectMin, f1cfg.SCTPPolicy.SCTPReconnectMax)
			})
			// Ph 65: close the F1 downlink loop — DL RRC containers,
			// Paging and SI Delivery now reach the C data path
			// instead of dying at the F1 layer.
			sink := f1DownlinkSink{
				log: logger, oai: oaiProfile, crnti: f1mgr.CRNTIByUEID,
				otherSI: otherSITargets,
			}
			f1mgr.SetDLRRCHandler(sink)
			f1mgr.SetPagingHandler(sink)
			f1mgr.SetSIDeliveryHandler(sink)
			// Register the complete DRB transaction even when F1-U is disabled.
			// A CU bearer request must then fail explicitly; omitting the handler
			// would silently acknowledge a bearer with no RLC or user plane.
			f1mgr.SetDRBTunnelHandler(f1DRBTunnelSink{
				log:                  logger,
				crnti:                f1mgr.CRNTIByUEID,
				logicalChannelPolicy: cfg.Access.DRBLogicalChannel,
				rlcPolicy:            cfg.Access.DRBRLC,
				schedulingRequestID:  activeRRC.SchedulingRequestID,
				f1uEnabled:           cfg.GTPU.F1UBindAddr != "",
				f1uPeerPort:          cfg.GTPU.F1UPeerPort,
				f1uLocalAddr:         configuredF1UAddress(cfg.GTPU.F1UBindAddr),
			})
			if err := f1mgr.Start(ctx); err != nil {
				log.Fatalf("f1ap.Start: %v", err)
				f1mgr = nil
			} else {
				defer f1mgr.Stop()
			}
		}
	}

	// E3 data lake — the DU-local FAPI-boundary capture dApp telemetry
	// is served from. Filled inline by the bridge event drain below;
	// consumed by the E3 agent (Step 6b). Cheap enough to keep hot
	// unconditionally.
	e3lake, err := e3.NewLake(cfg.Management.Protocols.E3.LakeULTBRingBytes)
	if err != nil {
		log.Fatalf("e3 data lake: %v", err)
	}

	// ── Step 5b: nFAPI-UL → F1 Initial UL RRC. Start the UP→CP event
	//   drain and turn each UL CCCH SDU (a UE's Msg3 RRCSetupRequest,
	//   recovered from an nFAPI RX_Data.ind after Random Access) into an
	//   F1 Initial UL RRC Message Transfer, so the CU runs RRC Setup and
	//   returns Msg4. Inert until a real UE completes RA and sends Msg3.
	if f1mgr != nil && bridge.Alive() {
		mgr := f1mgr
		var drbRxBytes, drbRxPkts uint64 // DRB user-plane received from DU RLC

		var ulStatPDUs, ulStatParseErr, ulStatCCCH, ulStatDCCH, ulStatDRB, ulStatCE uint64
		// UEs whose release this DU already asked of the CU: one request per
		// radio link failure, however many SDUs reached the limit.
		releaseAsked := map[uint32]bool{}
		if err := bridge.Start(func(evType uint32, payload []byte) {
			if (evType == 9 /* EV_RLC_FAILURE */ || evType == 10 /* EV_UE_INACTIVITY */) && len(payload) >= 8 {
				// The radio link to the UE failed (TS 38.322 5.3.2) or the
				// scheduler stopped hearing it: the DU asks the CU to release
				// the UE context (TS 38.473 8.3.2).
				ueID := binary.LittleEndian.Uint32(payload[4:8])
				if releaseAsked[ueID] {
					return
				}
				cause := f1ap.CauseRLFailureRLC()
				if evType == 10 {
					cause = f1ap.CauseRLFailureOthers()
				}
				if err := mgr.SendUEContextReleaseRequest(f1ap.UEID(ueID), cause); err != nil {
					logger.Warnf("[main] UE context release request ue=%d: %v", ueID, err)
					return
				}
				releaseAsked[ueID] = true
				logger.Infof("[main] UE context release requested ue=%d cause=%s", ueID, cause)
				return
			}
			if evType == 3 /* EV_UE_CONTEXT_RELEASE_COMPLETE */ && len(payload) >= 8 {
				delete(releaseAsked, binary.LittleEndian.Uint32(payload[4:8]))
			}
			if evType == 11 /* EV_UL_GRANT */ && len(payload) >= 12 {
				// The slot scheduler allocated a UL grant in response to a
				// UE's Buffer Status Report (real BSR MAC CE over nFAPI).
				ueID := binary.LittleEndian.Uint32(payload[4:8])
				grant := binary.LittleEndian.Uint32(payload[8:12])
				e3lake.RecordULGrant(ueID, grant)
				logger.Infof("[main] UL grant ue=%d bytes=%d (BSR-driven)", ueID, grant)
				return
			}
			if evType == 5 /* EV_UL_SDU */ && len(payload) >= 16 {
				// A DRB (or SRB) UL SDU was reassembled by the real C RLC —
				// the far end of the user-plane path injected above. The
				// ev_ul_sdu_hdr carries drb_id/lcid and the SDU bytes inline.
				ueID := binary.LittleEndian.Uint32(payload[4:8])
				drbID := payload[8]
				sduLen := binary.LittleEndian.Uint16(payload[12:14])
				drbRxBytes += uint64(sduLen)
				drbRxPkts++
				e3lake.RecordULSDU(ueID, drbID, int(sduLen))
				logger.Infof("[main] DRB UL SDU reassembled ue=%d bytes=%d (total %d pkts / %d B)",
					ueID, sduLen, drbRxPkts, drbRxBytes)
				// The O-DU never originates N3 traffic and never loops UL data
				// back as synthetic DL. TS 38.425 places this bearer on F1-U;
				// the CU-UP terminates F1-U and owns N3. DL data therefore enters
				// only through the configured F1-U tunnel, and UL data leaves only
				// through that same tunnel in the C user-plane worker.
				return
			}
			if evType != 4 /* EV_NFAPI_RX */ || len(payload) < 8 {
				return
			}
			frame := payload[8:] // strip ev_nfapi_rx_hdr {ev_type, body_len}
			h, err := bridge.NFAPIDecodeHdr(frame)
			if err != nil || h.MsgID != 0x0085 /* RX_Data.ind */ ||
				int(h.MessageLength) > len(frame) {
				return
			}
			rx, err := bridge.NFAPIDecodeRXDataInd(frame[8:h.MessageLength])
			if err != nil {
				return
			}
			for _, pdu := range rx.PDUs {
				e3lake.RecordULTB(rx.SFN, rx.Slot, pdu.RNTI, pdu.Data)
				ulStatPDUs++
				// Scheduler feedback: this PUSCH arrived (the PHY delivered it,
				// so CRC passed) - consume the UE's UL demand and free its UL
				// HARQ process so the next grant is issued.
				bridge.ULRxNote(pdu.RNTI, uint32(len(pdu.Data)), true)
				elems, err := bridge.MACPDUParse(bridge.MACDirUL, pdu.Data)
				if err != nil {
					ulStatParseErr++
					continue
				}
				for _, el := range elems {
					switch {
					case el.LCID == bridge.MACLCIDCCCH || el.LCID == bridge.MACLCIDULCCCH48:
						ulStatCCCH++
					case el.LCID == 1 || el.LCID == 2:
						ulStatDCCH++
					case el.LCID >= 4 && el.LCID <= 32:
						ulStatDRB++
					default:
						ulStatCE++
					}
				}
				if every := *cfg.Bridge.ULStatsLogEveryPDUs; every > 0 && ulStatPDUs%every == 0 {
					logger.Infof("[ul-stats] rx_pdus=%d parse_err=%d ccch(msg3)=%d dcch(srb1/2)=%d drb=%d ce=%d",
						ulStatPDUs, ulStatParseErr, ulStatCCCH, ulStatDCCH, ulStatDRB, ulStatCE)
				}
				for _, el := range elems {
					switch {
					case el.LCID == bridge.MACLCIDCCCH ||
						el.LCID == bridge.MACLCIDULCCCH48:
						// CCCH = Msg3 (RRCSetupRequest). TS 38.473 §8.4.1:
						// the DU relays it to the CU as Initial UL RRC
						// Message Transfer (carrying its CellGroupConfig in
						// the DU-to-CU RRC Container) and transmits the
						// RRCSetup the CU returns as Msg4 — the CU owns the
						// RRC decision, the DU owns the radio. One
						// InitialULRRC per RA attempt is correct: each
						// attempt has its own C-RNTI and the C side dedups
						// the Msg4 emission per C-RNTI.
						if len(el.SDU) == 6 {
							if err := bridge.SetContentionID(pdu.RNTI, el.SDU); err != nil {
								logger.Warnf("[main] set contention id: %v", err)
							}
							pendingRA.Put(pdu.RNTI, el.SDU)
							if _, opened := mgr.UEIDByCRNTI(pdu.RNTI); !opened {
								// This UE's own CellGroupConfig: same cell
								// configuration, but carrying the dedicated
								// PUCCH resource the scheduler will arm for
								// THIS C-RNTI (TS 38.473 §9.3.1.26 is a
								// per-UE IE). Sharing one resource across
								// UEs makes a stale context's SR occasion
								// collect the live UE's Scheduling Requests.
								srCS, admitted := bridge.PUCCHFormat0CSFor(pdu.RNTI)
								if !admitted {
									logger.Warnf("[main] Msg3 c-rnti=%#04x: the scheduler did not admit the UE (no format-0 PUCCH resource)", pdu.RNTI)
									continue
								}
								srOCC, _ := bridge.PUCCHFormat1OCCFor(pdu.RNTI)
								srPRB := bridge.PUCCHFormat0PRBFor(pdu.RNTI, activeRRC.SRPRB)
								ueCG, cgErr := sib.BuildCellGroupConfigForUE(activeRRC, pdu.RNTI,
									int64(bridge.SROffsetFor(pdu.RNTI)),
									int64(bridge.CSIReportOffsetSlotsFor(pdu.RNTI)),
									int64(bridge.PUCCHFormat2PRBFor(pdu.RNTI)), srPRB, srCS, srOCC)
								if cgErr != nil {
									logger.Warnf("[main] per-UE cell group c-rnti=%#04x: %v", pdu.RNTI, cgErr)
									ueCG = nil
								}
								duUEID, err := mgr.SendInitialULRRCFor(pdu.RNTI, el.SDU, ueCG)
								if err != nil {
									logger.Warnf("[main] initial UL RRC (Msg3) c-rnti=%#04x: %v", pdu.RNTI, err)
								} else {
									if err := bridge.RRCMACEstablish(uint32(duUEID), pdu.RNTI); err != nil {
										logger.Warnf("[main] mac establish ue=%d: %v", duUEID, err)
									}
									e3lake.MapUE(uint32(duUEID), pdu.RNTI)
									pendingRA.Delete(pdu.RNTI)
									logger.Infof("[main] Msg3 → F1 Initial UL RRC: c-rnti=%#04x du-ue=%d", pdu.RNTI, duUEID)
								}
							}
						}
					case el.LCID == 1 || el.LCID == 2:
						// DCCH on SRB1/SRB2 = Msg5 (RRCSetupComplete, the
						// NAS Registration Request) and later UL NAS. The
						// UE reached RRC_CONNECTED — NOW open the F1 UE
						// (Initial UL RRC with the stashed Msg3) once, so
						// the CU builds context, then relay this UL RRC.
						if _, opened := mgr.UEIDByCRNTI(pdu.RNTI); !opened {
							ccch, ok := pendingRA.Take(pdu.RNTI)
							if !ok {
								logger.Warnf("[main] Msg5 c-rnti=%#04x with no stashed Msg3", pdu.RNTI)
								continue
							}
							srCS, admitted := bridge.PUCCHFormat0CSFor(pdu.RNTI)
							if !admitted {
								logger.Warnf("[main] Msg5 c-rnti=%#04x: the scheduler holds no format-0 PUCCH resource for the UE", pdu.RNTI)
								pendingRA.Put(pdu.RNTI, ccch)
								continue
							}
							ueCG, cgErr := sib.BuildCellGroupConfigForUE(activeRRC, pdu.RNTI,
								int64(bridge.SROffsetFor(pdu.RNTI)),
								int64(bridge.CSIReportOffsetSlotsFor(pdu.RNTI)),
								int64(bridge.PUCCHFormat2PRBFor(pdu.RNTI)),
								bridge.PUCCHFormat0PRBFor(pdu.RNTI, activeRRC.SRPRB), srCS)
							if cgErr != nil {
								logger.Warnf("[main] per-UE cell group c-rnti=%#04x: %v", pdu.RNTI, cgErr)
								pendingRA.Put(pdu.RNTI, ccch)
								continue
							}
							duUEID, err := mgr.SendInitialULRRCFor(pdu.RNTI, ccch, ueCG)
							if err != nil {
								logger.Warnf("[main] initial UL RRC: %v", err)
								pendingRA.Put(pdu.RNTI, ccch)
								continue
							}
							if err := bridge.RRCMACEstablish(uint32(duUEID), pdu.RNTI); err != nil {
								logger.Warnf("[main] mac establish ue=%d: %v", duUEID, err)
							}
							e3lake.MapUE(uint32(duUEID), pdu.RNTI)
							logger.Infof("[main] UE connected: c-rnti=%#04x du-ue=%d (Msg5 seen)", pdu.RNTI, duUEID)
						}
						// SRB1/SRB2 are RLC-AM. Route the TB through the real C
						// RLC-AM entity (service_ul) rather than relaying the raw
						// MAC SDU: the AM entity strips the AMD header, reassembles
						// the RRC container, and arms a STATUS/ACK PDU DL so the
						// UE's ARQ closes (ending the retransmit flood). The clean
						// container comes back as EV_UL_SDU and is relayed to the
						// CU there. Relaying the raw SDU here left the 2-byte AMD
						// header on, corrupting the CU's RRC/NAS decode.
						// Every SRB sub-PDU in the TB is fed to the RLC-AM entity.
						// A UE packs the tail segment of one RLC SDU and the head
						// segment of the next into the SAME transport block (that
						// is how RRCSetupComplete's last segment and the
						// Authentication Response's first segment arrive), so
						// processing only the first SRB sub-PDU per TB silently
						// drops SN+1's first segment: that SDU then never
						// completes, is never ACKed, and the UE retransmits it
						// forever - which is exactly what stalled registration
						// after the Authentication Request.
						{
							if ueID, ok := mgr.UEIDByCRNTI(pdu.RNTI); ok {
								// el.SDU is the MAC SDU = the SRB RLC-AM PDU.
								// Reassemble it synchronously via the real C
								// RLC-AM entity (strips the AMD header) and relay
								// the clean RRC container to the CU. A duplicate
								// SN delivers nothing, so the UE's pre-ACK
								// retransmit flood collapses to one relay.
								sdu, status, rerr := bridge.SRBReassembleUL(ueID, el.LCID, el.SDU)
								if rerr == nil && len(status) > 0 {
									if err := bridge.SetPendingDLSRB(pdu.RNTI, el.LCID, status); err != nil {
										logger.Warnf("[main] SRB%d STATUS stage c-rnti=%#04x: %v", el.LCID, pdu.RNTI, err)
									}
								}
								if rerr != nil {
									logger.Warnf("[main] SRB%d RLC-AM reassemble c-rnti=%#04x: %v", el.LCID, pdu.RNTI, rerr)
								} else if len(sdu) > 0 {
									// Local TS 38.473 v19.3.0 clause 8.4.3 defines this F1
									// payload as an UL PDCP-PDU. PDCP terminates in CU-CP;
									// the DU therefore forwards it intact after RLC reassembly.
									if err := mgr.SendULRRCByCRNTI(pdu.RNTI, el.LCID, sdu); err != nil {
										logger.Warnf("[main] UL RRC (srb%d) c-rnti=%#04x: %v", el.LCID, pdu.RNTI, err)
									} else {
										logger.Infof("[main] UL RRC (srb%d) c-rnti=%#04x pdcp_pdu=%dB → CU", el.LCID, pdu.RNTI, len(sdu))
									}
								}
							}
						}
					case el.LCID == bridge.MACLCIDULShortBSR ||
						el.LCID == bridge.MACLCIDULShortTruncBSR:
						// Short BSR MAC CE: fold the UE's reported UL
						// backlog into the E3 data lake so dApps see
						// backlog (bsrBytes) next to throughput — the
						// stall signal rail QoS dApps act on. The C
						// scheduler consumes the same CE independently
						// (ul_bs_report); this is the observability twin.
						if _, idx, ok := maccodec.ShortBSRDecode(el.SDU); ok {
							if ueID, ok2 := mgr.UEIDByCRNTI(pdu.RNTI); ok2 {
								e3lake.RecordBSR(ueID, bridge.MACBSRBytes(idx))
							}
						}
					case el.LCID == bridge.MACLCIDULLongBSR ||
						el.LCID == bridge.MACLCIDULLongTruncBSR:
						if lb, ok := maccodec.LongBSRDecode(el.SDU); ok {
							var total uint32
							for g := 0; g < 8; g++ {
								if lb.LCGBitmap&(1<<g) != 0 {
									total += bridge.MACBSRBytesLong(lb.BSIndex[g])
								}
							}
							if ueID, ok2 := mgr.UEIDByCRNTI(pdu.RNTI); ok2 {
								e3lake.RecordBSR(ueID, total)
							}
						}
					case el.LCID > *cfg.Access.DRBLogicalChannel.LCIDOffset && el.LCID <= 32:
						// DRB user-plane data. TS 38.321 defines the LCID domain;
						// the DRB-to-LCID offset is explicit local policy. The UE-sim data plane runs over
						// real nFAPI. Feed the whole TB into the real C UL data
						// path (service_ul → MAC demux + RLC-UM reassembly),
						// which posts an EV_UL_SDU handled below. This proves a
						// real DRB user-plane PDU traverses the O-DU MAC/RLC
						// over external nFAPI. (F1-U/N3 uplink egress toward the
						// CU-UP/UPF is a further step.)
						if ueID, ok := mgr.UEIDByCRNTI(pdu.RNTI); ok {
							if err := bridge.InjectULTB(ueID, el.LCID-*cfg.Access.DRBLogicalChannel.LCIDOffset, pdu.Data); err != nil {
								logger.Warnf("[main] DRB UL inject ue=%d: %v", ueID, err)
							} else {
								logger.Infof("[main] DRB UL → service_ul ue=%d lcid=%d bytes=%d c-rnti=%#04x",
									ueID, el.LCID, len(pdu.Data), pdu.RNTI)
							}
						}
					}
				}
			}
		}); err != nil {
			log.Fatalf("[main] bridge.Start (event drain): %v", err)
		} else {
			defer bridge.Stop()
		}
	}

	// ── Step 6: E2AP toward Near-RT RIC + service model registration.
	var e2mgr *e2ap.Manager
	if cfg.Management.Protocols.E2.Enable {
		var err error
		e2cfg := cfg.Management.Protocols.E2
		e2Log := logpkg.Module(logger, "e2ap")
		ppid, streams := uint32(e2ap.PPID), e2cfg.SCTPStreams
		e2ReadyLog := mustAssociationLogger(e2Log, logpkg.AssociationContext{
			Event: "association-state", Interface: "e2", State: "connected", Transport: "sctp",
			Procedure: "E2Setup", LocalEndpoint: e2cfg.LocalAddr,
			RemoteEndpoint: strings.Join(e2cfg.RIC, ","), PeerNode: "near-rt-ric", PPID: &ppid, Streams: &streams,
		})
		e2DownLog := mustAssociationLogger(e2Log, logpkg.AssociationContext{
			Event: "association-state", Interface: "e2", State: "down", Transport: "sctp",
			Procedure: "E2Setup", LocalEndpoint: e2cfg.LocalAddr,
			RemoteEndpoint: strings.Join(e2cfg.RIC, ","), PeerNode: "near-rt-ric", PPID: &ppid, Streams: &streams,
		})
		e2mgr, err = e2ap.New(e2cfg, e2Log)
		if err != nil {
			log.Fatalf("e2ap.New: %v", err)
		} else {
			e2mgr.OnConnected(func() {
				e2ReadyLog.Infof("E2 interface connected: E2SetupResponse accepted; global_e2_node_id=%s ran_functions=%d procedure_timeout=%s node_role=O-DU",
					e2cfg.GlobalE2NodeID, len(e2cfg.RANFunctions), e2cfg.ProcedureTimeout)
			})
			e2mgr.OnDown(func() {
				e2DownLog.Warnf("E2 interface down: SCTP association lost or stopped; global_e2_node_id=%s reconnect_min=%s reconnect_max=%s",
					e2cfg.GlobalE2NodeID, e2cfg.SCTPPolicy.SCTPReconnectMin, e2cfg.SCTPPolicy.SCTPReconnectMax)
			})

			if kpmID, configured := cfg.Management.Protocols.E2.RANFunctionID("kpm"); configured {
				// KPM is registered only when the configured E2 Setup advertises it.
				kpmSrc := kpm.NewSource(counters)
				e2cfg := cfg.Management.Protocols.E2
				indicator, err := kpm.New(kpmSrc, pmGP, kpm.Identity{
					SenderName: e2cfg.KPMHeader.SenderName,
					SenderType: e2cfg.KPMHeader.SenderType,
					VendorName: e2cfg.KPMHeader.VendorName,
				})
				if err != nil {
					log.Fatalf("e2sm-kpm configuration: %v", err)
				}
				e2mgr.RegisterIndicationSource(kpmID, indicator)
				// Ph 66: feed UE-level KPM (Report Styles 3/4/5) from the
				// bridge's per-UE data-path counters every GP. UEs that
				// disappeared since the last fold are removed.
				go func() {
					known := map[uint32]bool{}
					t := time.NewTicker(pmGP)
					defer t.Stop()
					for {
						select {
						case <-ctx.Done():
							return
						case <-t.C:
						}
						snap := bridge.PerUEStats()
						for ue, c := range snap {
							kpmSrc.SetUESample(ue, c)
							known[ue] = true
						}
						for ue := range known {
							if _, live := snap[ue]; !live {
								kpmSrc.RemoveUE(ue)
								delete(known, ue)
							}
						}
						// Reporting-period cadence for active RIC subscriptions:
						// now that the KPM source holds this period's fresh
						// cell + per-UE samples, produce and send one RIC
						// Indication per accepted action to each subscribed
						// subscribed xApp. No-op until an xApp
						// subscribes — this is the driver the indication
						// producer was waiting on.
						if n := e2mgr.EmitIndications(kpmID); n > 0 {
							logger.Debugf("[main] KPM: emitted indications to %d subscription(s)", n)
						}
					}
				}()

				// RC is registered only when advertised. All
			}

			// five control styles land on real DU state — QoS hints
			if rcID, configured := cfg.Management.Protocols.E2.RANFunctionID("rc"); configured {
				// on the RRM cell, mobility via F1 UE Ctx Mod Required,
				// admission via MaxUEs reconfigure, DC via SCG binding.
				disp := rc.NewHostDispatcher(logpkg.Module(logger, "e2sm-rc"))
				disp.SetSliceSink(rcSliceSink{})
				disp.SetDRBQoSSink(rcDRBQoSSink{policy: cfg.Access.DRBLogicalChannel})
				disp.SetAdmissionSink(rcAdmissionSink{cell: rrmMgr.Cell()})
				if f1mgr != nil {
					disp.SetDualConnectivitySink(rcDualConnSink{f1: f1mgr})
				}
				e2mgr.RegisterControlHandler(rcID, rc.New(disp))
			}

			// NI reports F1 interface health using the configured E2 identity.
			// F1AP transaction-correlation stats plus bridge L1
			// liveness, as typed E2SM-NI indications.
			if niFunctionID, configured := cfg.Management.Protocols.E2.RANFunctionID("ni"); configured {
				e2Identity, err := cfg.Management.Protocols.E2.Identity()
				if err != nil {
					log.Fatalf("e2 identity: %v", err)
				}
				niID := smni.Identity{
					PLMN:     e2Identity.PLMN,
					GNBID:    e2Identity.GNBID,
					GNBIDLen: e2Identity.GNBIDLen,
					GNBDUID:  e2Identity.DUID,
				}
				e2mgr.RegisterIndicationSource(niFunctionID, smni.New(interfaceCounters{
					f1: f1mgr, c: counters,
				}, pmGP, niID))
			}

			if err := e2mgr.Start(ctx); err != nil {
				log.Fatalf("e2ap.Start: %v", err)
				e2mgr = nil
			} else {
			}
			defer e2mgr.Stop()
		}
	}

	// ── Step 6b: E3 agent — the real-time dApp loop (pre-standard
	//   E3AP, wineslab/libe3 wire-compatible; see odu/internal/e3).
	//   FRMCS-SM serves MAC telemetry from the data lake and lands
	//   dApp QoS controls on the same RRM cell levers E2SM-RC uses;
	//   AERIAL-SM streams I/Q from the acceleration provider selected and
	//   parameterized by the local deployment configuration.
	if cfg.Management.Protocols.E3.Enable {
		e3log := logpkg.Module(logger, "e3")
		e3agent := e3.New(cfg.Management.Protocols.E3, e3log)
		e3agent.RegisterFunction(e3.NewFRMCSFunction(e3lake, e3Scheduler{policy: cfg.Access.DRBLogicalChannel}, e3log))
		if prov, err := accel.New(cfg.Management.Protocols.E3.Acceleration, e3lake); err != nil {
			log.Fatalf("e3 accel: %v", err)
		} else {
			e3agent.RegisterFunction(e3.NewAerialFunction(prov, e3log))
			defer prov.Close()
		}
		if err := e3agent.Start(ctx); err != nil {
			log.Fatalf("e3.Start: %v", err)
		} else {
			defer e3agent.Stop()
		}
	}

	// ── Step 7: NETCONF O1 server, with apply-to-bridge hook.
	var ncSrv *netconf.Server
	if cfg.Management.Protocols.O1.Enable {
		ds := o1ds
		if ds == nil {
			log.Fatal("netconf: O1 enabled without initialized datastore")
		}
		if p := ds.StorePath(); p != "" {
			logger.Infof("[netconf] persisting running tier to %s", p)
		}
		ds.SetApplier(func(dev *o1nrm.Device) {
			// The committed tree passed validateEffective. Runtime-activated
			// containers (o1scope.go) are applied now: NRCellDU
			// administrativeState, mmtCellCapacity and mmtSliceAdmission
			// with the RRMPolicyRatio entries, and mmtSchedulerPolicy,
			// which the scheduler reads on its next slot tick. Restart-
			// activated containers are recorded in the running datastore
			// and rebuild the cell at the next start.
			applyO1Device(dev, rrmMgr.Cell(), logger)
			eff := startupCfg
			if _, err := config.ApplyO1Datastore(&eff, dev); err != nil {
				logger.Errorf("[netconf] commit: O1 datastore not applied: %v", err)
				return
			}
			prev := rrmMgr.Cell().Reconfigure(rrm.CellConfig{
				MaxUEs: eff.Cell.MaxUEs, DRBBudget: eff.Cell.DRBBudget, PRBCeiling: eff.Cell.PRBCeiling})
			if prev.MaxUEs != eff.Cell.MaxUEs || prev.DRBBudget != eff.Cell.DRBBudget || prev.PRBCeiling != eff.Cell.PRBCeiling {
				logger.Infof("[netconf] mmtCellCapacity applied: maxUes=%d drbBudget=%d prbCeiling=%d",
					eff.Cell.MaxUEs, eff.Cell.DRBBudget, eff.Cell.PRBCeiling)
			}
			if err := rrmMgr.Cell().Slices().ConfigurePolicy(rrmSlicePolicy(eff.SliceAdmission)); err != nil {
				logger.Errorf("[netconf] commit: slice admission not applied: %v", err)
			} else {
				logger.Infof("[netconf] mmtSliceAdmission applied: unknown=%s budgets=%d",
					eff.SliceAdmission.UnknownSlicePolicy, len(eff.SliceAdmission.SliceBudgets))
			}
			if err := bridge.ApplySlicePolicy(schedulerSlicePolicy(eff.SliceAdmission)); err != nil {
				logger.Errorf("[netconf] commit: RRMPolicyRatio PRB entries not applied by the scheduler: %v", err)
			} else {
				logger.Infof("[netconf] RRMPolicyRatio PRB entries applied by the scheduler: %d slice(s)", len(eff.SliceAdmission.SchedulerSlices))
			}
			pol := eff.Scheduler.ToPolicy()
			if err := bridge.ApplySchedulerPolicy(pol); err != nil {
				logger.Errorf("[netconf] commit: %v", err)
				return
			}
			if bad := bridge.CheckSchedulerPolicy(pol); len(bad) > 0 {
				logger.Errorf("[netconf] commit: scheduler policy mismatch: %s", strings.Join(bad, "; "))
				return
			}
			logger.Infof("[netconf] mmtSchedulerPolicy applied: dl=%d ul=%d bler=%d%% harq=%d",
				pol["max-ues-per-slot-dl"], pol["max-ues-per-slot-ul"],
				pol["target-bler-pct"], pol["harq-max-retx"])
			for _, s := range config.O1Module().Sections {
				if s.Activation == o1scope.ActivationRestart {
					logger.Infof("[netconf] %s recorded; %s takes effect at the next O-DU start", s.Container, s.Container)
					break
				}
			}
		})
		var err error
		ncSrv, err = netconf.NewServer(cfg.Management.Protocols.O1, ds, logpkg.Module(logger, "netconf"))
		if err != nil {
			log.Fatalf("netconf.NewServer: %v", err)
		} else if err := ncSrv.Start(ctx); err != nil {
			log.Fatalf("netconf.Start: %v", err)
			ncSrv = nil
		} else {
			defer ncSrv.Stop()
		}

		// ── Step 7b: O-RAN WG10 O1 registration — the DU announces its
		//   O1 endpoint to the SMO once the NETCONF listener is up.
		if ncSrv != nil && cfg.Management.Protocols.O1.Registration.Enable {
			o1cfg := cfg.Management.Protocols.O1
			var managedElements []string
			for id := range ds.Running().ManagedElement {
				managedElements = append(managedElements, id)
			}
			notification, err := o1registration.Build(o1registration.Identity{
				ManagedElementIDs: managedElements, NetconfBindAddr: o1cfg.BindAddr, HostKeyPath: o1cfg.HostKey,
				Vendor:          o1registration.DashboardSurfaces(cfg.Webservice.ListenAddr, o1cfg.RESTMetricsNodeIdentity),
				SoftwareVersion: buildSHA, RestartReason: "process start",
			}, o1cfg.Registration, netconf.HostPublicKey)
			if err != nil {
				log.Fatalf("o1 registration: %v", err)
			}
			sender, err := o1registration.NewSender(o1cfg.Registration, logpkg.Module(logger, "o1-registration"))
			if err != nil {
				log.Fatalf("o1 registration: %v", err)
			}
			go sender.Announce(ctx, notification)
		}

		// ── Step 8a: FM forwarder pumps alarms into NETCONF
		//   notifications + optional HTTP sink.
		if ncSrv != nil && cfg.Management.Protocols.O1.FMForwarderEnable {
			fwd := fmfwd.New(fmfwd.Config{
				UpstreamURL:       cfg.Management.Protocols.O1.FMUpstreamURL,
				HTTPTimeout:       cfg.Management.Protocols.O1.FMHTTPTimeout,
				EventQueueEntries: cfg.Management.Protocols.O1.FMEventQueueEntries,
			}, alarms, ncSrv.Notifier(), logpkg.Module(logger, "fmfwd"))
			if err := fwd.Start(ctx); err != nil {
				log.Fatalf("fmfwd.Start: %v", err)
			} else {
				defer fwd.Stop()
			}
		}

		// ── Step 8b: O1 REST sibling exposes CM/PM/FM as JSON+XML.
		if cfg.Management.Protocols.O1.RESTEnable {
			rest, err := o1rpc.New(o1rpc.Config{
				ListenAddr:          cfg.Management.Protocols.O1.RESTBindAddr,
				MaxHeaderBytes:      cfg.Management.Protocols.O1.RESTMaxHeaderBytes,
				MetricsNodeIdentity: cfg.Management.Protocols.O1.RESTMetricsNodeIdentity,
				BearerTokenFile:     cfg.Management.Protocols.O1.RESTBearerTokenFile,
				ReadHeaderTimeout:   cfg.Management.Protocols.O1.RESTReadHeaderTimeout,
				ReadTimeout:         cfg.Management.Protocols.O1.RESTReadTimeout,
				WriteTimeout:        cfg.Management.Protocols.O1.RESTWriteTimeout,
				IdleTimeout:         cfg.Management.Protocols.O1.RESTIdleTimeout,
				ShutdownTimeout:     cfg.Management.Protocols.O1.RESTShutdownTimeout,
			}, ds, pmC, alarms, logpkg.Module(logger, "o1rpc"))
			if err != nil {
				log.Fatalf("o1rpc.New: %v", err)
			}
			// Ph 68: Prometheus /metrics + aggregated /healthz over
			// the F1/E2 associations and the C data-path liveness.
			rest.SetMetricsSource(counters)
			var f1Assoc, e2Assoc o1rpc.AssocState
			if f1mgr != nil {
				f1Assoc = f1mgr
			}
			if e2mgr != nil {
				e2Assoc = e2mgr
			}
			rest.SetHealthSources(f1Assoc, e2Assoc, bridge.Alive)
			if err := rest.Start(ctx); err != nil {
				log.Fatalf("o1rpc.Start: %v", err)
			} else {
				defer rest.Stop()
			}
		}
	}

	// ── Step 8c: Webservice dashboard / config front-end.
	if cfg.Webservice.Enabled {
		deps := webservice.Deps{
			Readiness: func() (contract.Health, []contract.KPI) {
				if oaiProfile {
					slots, age := bridge.P7Liveness()
					baseline := p5StartSlots.Load()
					if slots >= baseline {
						slots -= baseline
					} else {
						slots = 0
					}
					h, kpis := radiohealth.OAI(bridge.Alive(), p5Manager != nil && p5Manager.Connected(), p5Manager != nil && p5Manager.Running(), slots, age, cfg.NFAPI.P7LivenessTimeout)
					if localL1 != nil {
						st := localL1.State()
						h, kpis = radiohealth.LocalL1(h, kpis, radiohealth.LocalL1Process{Running: st.Running, Failed: st.Failed, Restarts: st.Restarts, LastExit: st.LastExit})
					}
					return h, kpis
				}
				return contract.Health{Healthy: bridge.Alive(), Status: "data-path liveness only; external radio readiness not assessed"}, []contract.KPI{}
			},
			RRM:                     rrmMgr,
			FM:                      alarms,
			PM:                      pmC,
			EffectiveConfig:         cfg,
			EffectiveConfigInstance: cfg.Management.Protocols.F1.GNBDUName,
			EffectiveConfigRole:     "o-du",
			LocalConfig:             localConfig,
			Capture:                 capture,
			Applier: &cmApplier{
				log:         logpkg.Module(logger, "cm"),
				cell:        rrmMgr.Cell(),
				prbCapacity: int(resolvedCell.DLGridSize),
				// Without this the applier refuses every radio write:
				// accepting one it cannot carry to the PHY and the
				// broadcast would be the original bug.
				applyRadio: smoRadioApplier(&cfg, logpkg.Module(logger, "cm")),
			},
			ReadOnly: true,
			LogsRing: logRing,
		}
		if logSink != nil {
			deps.LogFile = logSink
		}
		if f1mgr != nil {
			deps.UEs = ueAdapter{m: f1mgr}
		}
		ws, err := webservice.New(webservice.Config{
			Enabled:           cfg.Webservice.Enabled,
			ListenAddr:        cfg.Webservice.ListenAddr,
			LogDefaultEntries: cfg.Webservice.LogDefaultEntries,
			LogMaxEntries:     cfg.Webservice.LogMaxEntries,
		}, deps, logpkg.Module(logger, "webservice"))
		if err != nil {
			log.Fatalf("webservice.New: %v", err)
		} else if err := ws.Start(ctx); err != nil {
			log.Fatalf("webservice.Start: %v", err)
		} else {
			defer ws.Stop()
		}
	}

	// Keep e2mgr and alarms referenced even when not yet observed
	// elsewhere — protects them from the unused-but-wired linter
	// while richer call paths land.
	_ = e2mgr
	_ = alarms

	// ── Step 9: block on signal.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	<-sigs
	logger.Infof("odu stop: signal received")
}

// interfaceCounters adapts F1AP transaction stats + bridge L1 health
// into the E2SM-NI CounterSource contract.
type interfaceCounters struct {
	f1 *f1ap.Manager
	c  *bridge.Counters
}

func (i interfaceCounters) InterfaceCounters() map[string]uint64 {
	out := make(map[string]uint64, 8)
	if i.f1 != nil {
		st := i.f1.TxStats()
		out["f1ap.tx.matched"] = st.Matched
		out["f1ap.tx.unknown"] = st.Unknown
		out["f1ap.tx.duplicate"] = st.Duplicate
		out["f1ap.tx.timeouts"] = st.Timeouts
		out["f1ap.tx.failed"] = st.Failed
	}
	if i.c != nil {
		for k, v := range i.c.Sample() {
			if strings.HasPrefix(k, "bridge.") {
				out[k] = v
			}
		}
	}
	return out
}
