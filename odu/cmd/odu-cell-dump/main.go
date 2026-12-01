// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// odu-cell-dump prints the cell the O-DU would build from a startup YAML
// and an O1 datastore, through the same resolver, SIB/RRC builders and
// radio-resource projection the O-DU itself runs at start. It exists so a
// design document can quote what the configuration RESOLVES to rather
// than what someone computed by hand.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"

	"github.com/mmt/mmt-studio-gnb/odu/internal/cell"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
	"github.com/mmt/mmt-studio-gnb/odu/internal/oam/netconf"
	"github.com/mmt/mmt-studio-gnb/odu/internal/sib"
)

func main() {
	cfgPath := flag.String("config", "", "O-DU startup YAML")
	store := flag.String("o1", "", "O1 running datastore JSON (overrides the YAML store_path)")
	flag.Parse()
	die := func(stage string, err error) {
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", stage, err)
			os.Exit(1)
		}
	}
	cfg, err := config.LoadFile(*cfgPath)
	die("config", err)
	ds := netconf.NewDatastore()
	path := *store
	if path == "" {
		path = cfg.Management.Protocols.O1.StorePath
	}
	die("o1 store", ds.SetStorePath(path))
	source, err := config.ApplyO1Datastore(&cfg, ds.Running())
	die("O1 datastore", err)
	resolved, err := cell.Resolve(cfg)
	die("cell", err)
	sib1, err := sib.ConfigFrom(cfg.SIB1)
	die("sib1", err)
	if cfg.SIB.OtherSI == nil {
		die("sib1", fmt.Errorf("sib.other_si is required"))
	}
	sib1.OtherSI, err = sib.ResolveOtherSI(*cfg.SIB.OtherSI, sib1.SIWindowLength, int(resolved.SlotsPerFrame))
	die("other-si", err)
	rrc, err := sib.RRCSetupConfigFrom(cfg.RRCDedicated)
	die("rrc_dedicated", err)
	if cfg.SIB1.PDSCHTimeDomainAlloc == nil {
		die("sib1", fmt.Errorf("sib1.pdsch_time_domain_allocations is required"))
	}
	var k1Floor int64
	if v := cfg.Scheduler.PeerMinK1Slots; v != nil {
		k1Floor = int64(*v)
	}
	rrc, err = rrc.WithDLDataToULACK(resolved, *cfg.SIB1.PDSCHTimeDomainAlloc, k1Floor)
	die("dl-data-to-ul-ack", err)
	mib, err := sib.MIBFromParams(cfg.MIBBlock())
	die("mib", err)
	local, err := cfg.SchedulerRadio.ToPolicy()
	die("scheduler_radio", err)
	toUE, err := sib.RadioResourcesToUEConfig(rrc, sib1, sib.RadioResourcePolicy{
		Local: local, Cell: resolved, DRBLCIDOffset: *cfg.Access.DRBLogicalChannel.LCIDOffset,
	})
	die("radio resources", err)
	keys := make([]string, 0, len(toUE))
	for k := range toUE {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	ordered := make([][2]any, 0, len(keys))
	for _, k := range keys {
		ordered = append(ordered, [2]any{k, toUE[k]})
	}
	out := map[string]any{
		"source":           source,
		"cell":             resolved,
		"mib":              mib,
		"sib1":             sib1,
		"rrc_dedicated":    rrc,
		"scheduler_radio":  local,
		"radio_to_ue":      ordered,
		"scheduler_policy": cfg.Scheduler.ToPolicy(),
		"access":           cfg.Access,
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	die("encode", enc.Encode(out))
}
