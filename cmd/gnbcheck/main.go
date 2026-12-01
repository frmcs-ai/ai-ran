// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Command gnbcheck cross-validates a deployment's binary configs.
// Each binary only ever parses its own YAML, so an F1/E2 endpoint
// disagreement between the DU, CU and RIC is invisible until the SCTP
// association silently never comes up. gnbcheck loads any subset of
// the odu / ocu / ric configs and reports:
//
//   - malformed listen/dial addresses (per config), and
//   - endpoint mismatches across configs: the DU's F1 target vs the
//     CU's F1 listener, the DU's and CU's E2 targets vs the RIC's E2
//     listener.
//
// It parses only the transport-endpoint slice of each YAML (not the
// full config structs, which live in per-tree internal/ packages the
// Go visibility rules keep out of a shared tool), so the shapes here
// mirror the yaml tags in odu/ocu/ric internal/config.
//
// Exit 0 when clean (warnings allowed), 1 on any error, 2 on a load
// failure. Intended for CI / pre-deploy gating.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/mmt/mmt-studio-gnb/internal/confcheck"
	"gopkg.in/yaml.v3"
)

// ── Minimal endpoint views of each binary's config YAML ───────────

type oduConf struct {
	Management struct {
		Protocols struct {
			F1 struct {
				Enable bool     `yaml:"enable"`
				CU     []string `yaml:"cu"`
			} `yaml:"f1"`
			E2 struct {
				Enable bool     `yaml:"enable"`
				RIC    []string `yaml:"ric"`
			} `yaml:"e2"`
		} `yaml:"protocols"`
	} `yaml:"management"`
}

type ocuConf struct {
	F1AP struct {
		Enable   bool   `yaml:"enable"`
		BindAddr string `yaml:"bind_addr"`
	} `yaml:"f1ap"`
	E2AP struct {
		Enable bool     `yaml:"enable"`
		RIC    []string `yaml:"ric"`
	} `yaml:"e2ap"`
}

type ricConf struct {
	E2AP struct {
		Enable   bool   `yaml:"enable"`
		BindAddr string `yaml:"bind_addr"`
	} `yaml:"e2ap"`
}

func loadYAML(path string, dst any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return yaml.Unmarshal(b, dst)
}

func main() {
	oduPath := flag.String("odu", "", "path to O-DU YAML config")
	ocuPath := flag.String("ocu", "", "path to O-CU YAML config")
	ricPath := flag.String("ric", "", "path to Near-RT RIC YAML config")
	flag.Parse()

	if *oduPath == "" && *ocuPath == "" && *ricPath == "" {
		fmt.Fprintln(os.Stderr, "gnbcheck: give at least one of -odu/-ocu/-ric")
		os.Exit(2)
	}

	var (
		odu *oduConf
		ocu *ocuConf
		ric *ricConf
	)

	if *oduPath != "" {
		var c oduConf
		if err := loadYAML(*oduPath, &c); err != nil {
			fmt.Fprintf(os.Stderr, "gnbcheck: load odu %s: %v\n", *oduPath, err)
			os.Exit(2)
		}
		odu = &c
	}
	if *ocuPath != "" {
		var c ocuConf
		if err := loadYAML(*ocuPath, &c); err != nil {
			fmt.Fprintf(os.Stderr, "gnbcheck: load ocu %s: %v\n", *ocuPath, err)
			os.Exit(2)
		}
		ocu = &c
	}
	if *ricPath != "" {
		var c ricConf
		if err := loadYAML(*ricPath, &c); err != nil {
			fmt.Fprintf(os.Stderr, "gnbcheck: load ric %s: %v\n", *ricPath, err)
			os.Exit(2)
		}
		ric = &c
	}

	rep := checkDeployment(odu, ocu, ric)
	for _, i := range rep {
		fmt.Println(i)
	}
	if rep.HasErrors() {
		fmt.Fprintf(os.Stderr, "gnbcheck: FAILED (%d issue(s))\n", len(rep))
		os.Exit(1)
	}
	fmt.Printf("gnbcheck: OK (%d warning(s))\n", len(rep))
}

// checkDeployment runs per-config address validation and the
// cross-binary endpoint reconciliations for whichever configs are
// present.
func checkDeployment(odu *oduConf, ocu *ocuConf, ric *ricConf) confcheck.Report {
	var rep confcheck.Report

	// Per-config listener sanity.
	if ocu != nil && ocu.F1AP.Enable {
		rep = append(rep, confcheck.ValidateAddr("cu.f1ap.bind_addr", ocu.F1AP.BindAddr, true)...)
	}
	if ric != nil && ric.E2AP.Enable {
		rep = append(rep, confcheck.ValidateAddr("ric.e2ap.bind_addr", ric.E2AP.BindAddr, true)...)
	}

	// DU → CU over F1-C.
	if odu != nil && odu.Management.Protocols.F1.Enable {
		if ocu != nil {
			rep = append(rep, confcheck.ReconcileDial(
				"du.f1.cu", odu.Management.Protocols.F1.CU,
				"cu.f1ap.bind_addr", ocu.F1AP.BindAddr)...)
		} else {
			rep = append(rep, confcheck.ValidateAddrs("du.f1.cu", odu.Management.Protocols.F1.CU, true)...)
		}
	}

	// DU → RIC over E2.
	if odu != nil && odu.Management.Protocols.E2.Enable {
		if ric != nil {
			rep = append(rep, confcheck.ReconcileDial(
				"du.e2.ric", odu.Management.Protocols.E2.RIC,
				"ric.e2ap.bind_addr", ric.E2AP.BindAddr)...)
		} else {
			rep = append(rep, confcheck.ValidateAddrs("du.e2.ric", odu.Management.Protocols.E2.RIC, true)...)
		}
	}

	// CU → RIC over E2.
	if ocu != nil && ocu.E2AP.Enable {
		if ric != nil {
			rep = append(rep, confcheck.ReconcileDial(
				"cu.e2.ric", ocu.E2AP.RIC,
				"ric.e2ap.bind_addr", ric.E2AP.BindAddr)...)
		} else {
			rep = append(rep, confcheck.ValidateAddrs("cu.e2.ric", ocu.E2AP.RIC, true)...)
		}
	}

	return rep
}
