// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Command nfapigen generates nFAPI/FAPI codec source from the
// declarative SCF / 3GPP field-table definitions in definitions/.
//
// No codec source in this project is hand-written: every P5/P7/P19
// message, PDU body and DCI format is described in a definition file
// and emitted from it, so a spec revision is a diff in definitions/,
// never an edit of generated code.
//
//	# P7 PDU bodies
//	go run ./cmd/nfapigen -def definitions/p7_pdus.json \
//	    -header ../../../odu/c/include/nfapi/nfapi_pdu.h \
//	    -source ../../../odu/c/src/nfapi/nfapi_pdu.c
//
//	# DCI formats
//	go run ./cmd/nfapigen -kind dci -def definitions/dci_formats.json \
//	    -header ../../../odu/c/include/nfapi/nfapi_dci.h \
//	    -source ../../../odu/c/src/nfapi/nfapi_dci.c
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/makemytechnology/nfapigen/pkg/codegen"
	"github.com/makemytechnology/nfapigen/pkg/overlay"
	"github.com/makemytechnology/nfapigen/pkg/schema"
)

func main() {
	kind := flag.String("kind", "pdu", "definition kind: pdu | decode | dci | p5 | fapi | msg")
	def := flag.String("def", "definitions/p7_pdus.json", "definition file")
	// The P5 TLV primitives are package-level: when several P5
	// definitions generate into one Go package, exactly one file may
	// carry them.
	p5Helpers := flag.Bool("helpers", true, "p5: emit the shared TLV primitives")
	// A vendor profile is a delta on an SCF baseline, not a second
	// full transcription. Composition happens on the JSON document
	// before any kind-specific loading, so this works for every -kind.
	overlayPath := flag.String("overlay", "", "vendor profile overlay to compose onto -def")
	hdr := flag.String("header", "", "output C header path")
	src := flag.String("source", "", "output C source path")
	flag.Parse()

	var header, source, spec string
	var count int

	if *overlayPath != "" {
		merged, err := composeOverlay(*def, *overlayPath)
		die(err)
		def = &merged
	}

	switch *kind {
	case "pdu":
		f, err := schema.Load(*def)
		die(err)
		guard := "GNB_" + upperSnake(filepath.Base(*hdr))
		header = codegen.EmitHeader(f, guard, filepath.Base(*hdr))
		source = codegen.EmitSource(f, "nfapi/"+filepath.Base(*hdr))
		spec, count = f.Spec, len(f.PDUs)
	case "decode":
		// Uplink indications: the PHY sends these, so what we need is a
		// DECODER. Same field tables, same struct emitter -- only the
		// direction differs.
		f, err := schema.Load(*def)
		die(err)
		guard := "GNB_" + upperSnake(filepath.Base(*hdr))
		header = codegen.EmitDecodeHeader(f, guard, filepath.Base(*hdr))
		source = codegen.EmitDecodeSource(f, "nfapi/"+filepath.Base(*hdr))
		spec, count = f.Spec, len(f.PDUs)
	case "dci":
		f, err := schema.LoadDCI(*def)
		die(err)
		guard := "GNB_" + upperSnake(filepath.Base(*hdr))
		header = codegen.EmitDCIHeader(f, guard, filepath.Base(*hdr))
		source = codegen.EmitDCISource(f, "nfapi/"+filepath.Base(*hdr))
		spec, count = f.Spec, len(f.Formats)
	case "p5":
		f, err := schema.LoadP5(*def)
		die(err)
		header = ""
		source = codegen.EmitP5Go(f, filepath.Base(*def), *p5Helpers)
		spec, count = f.Spec, len(f.TLVs)
	case "msg":
		f, err := codegen.LoadMSG(*def)
		die(err)
		guard := "GNB_" + upperSnake(filepath.Base(*hdr))
		header = codegen.EmitMSGHeader(f, guard, filepath.Base(*hdr))
		source = codegen.EmitMSGSource(f, "nfapi/"+filepath.Base(*hdr))
		spec, count = f.Spec, len(f.Messages)
	case "fapi":
		f, err := schema.LoadFAPI(*def)
		die(err)
		guard := "GNB_" + upperSnake(filepath.Base(*hdr))
		header = codegen.EmitFAPIHeader(f, guard, filepath.Base(*hdr))
		source = ""
		spec, count = f.Spec, len(f.Structs)
	default:
		die(fmt.Errorf("unknown -kind %q", *kind))
	}

	if *hdr != "" {
		die(os.WriteFile(*hdr, []byte(header), 0o644))
		fmt.Println("wrote", *hdr)
	}
	if *src != "" {
		die(os.WriteFile(*src, []byte(source), 0o644))
		fmt.Println("wrote", *src)
	}
	fmt.Printf("generated %d %s definitions from %s (%s)\n", count, *kind, *def, spec)
}

func die(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "nfapigen:", err)
		os.Exit(1)
	}
}

func upperSnake(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
			out = append(out, r-32)
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			out = append(out, r)
		default:
			out = append(out, '_')
		}
	}
	return string(out)
}

// composeOverlay applies a profile overlay to a baseline definition and
// writes the result next to the baseline, returning the merged path.
//
// The merged file is kept rather than piped through memory so that a
// composition can be read and diffed. It is a build artifact: regen.sh
// removes it, and it must never be edited or committed.
func composeOverlay(defPath, overlayPath string) (string, error) {
	ov, err := overlay.Load(overlayPath)
	if err != nil {
		return "", err
	}
	// `extends` names the baseline the overlay was written against;
	// composing it onto a different one silently produces a definition
	// nobody reviewed.
	if want := filepath.Base(ov.Extends); want != filepath.Base(defPath) {
		return "", fmt.Errorf("%s extends %q but -def is %q",
			overlayPath, ov.Extends, filepath.Base(defPath))
	}
	base, err := os.ReadFile(defPath)
	if err != nil {
		return "", err
	}
	merged, err := overlay.Apply(base, ov)
	if err != nil {
		return "", err
	}
	out := strings.TrimSuffix(defPath, ".json") + ".merged.json"
	if err := os.WriteFile(out, append(merged, '\n'), 0o644); err != nil {
		return "", err
	}
	fmt.Printf("composed %s + %s (%d op%s)\n", filepath.Base(defPath),
		filepath.Base(overlayPath), len(ov.Operations),
		map[bool]string{true: "", false: "s"}[len(ov.Operations) == 1])
	return out, nil
}
