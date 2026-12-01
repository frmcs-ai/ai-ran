// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package sib

import (
	"bytes"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
	"gopkg.in/yaml.v3"
)

// DefaultMIBConfig is TEST-ONLY and lives in a _test.go file on
// purpose: the builder no longer has a default, and nothing outside a
// test binary can reach this. It exists so the tests in this package
// that pin the REFERENCE cell — this file's byte-exactness oracle, and
// the radio-override test in fromradio_test.go — can still say which
// MIB they are pinning. A test stating the configuration it asserts on
// is honest; a builder carrying it is not, because at runtime nothing
// can tell such a value from one an operator chose.
//
// The values come from the dumper, so the oracle and the YAML block
// shipped to deployments cannot drift apart: there is one source.
func DefaultMIBConfig() MIBConfig { return referenceMIBConfig() }

// referenceBCHPayload is the PBCH payload of the cell we intend to
// configure: UPER bytes little-endian in the u32, with the SFN's six
// MSBs spliced into UPER byte 0, the way the broadcaster packs it
// (oai_sched_bcast.c mib_bch_payload).
//
// PROVENANCE, and it moved: this used to be the O-DU's historical
// hand-packed constant, 06 06 with the SFN in byte 0. It is now 06 04,
// because intraFreqReselection changed from 1 (notAllowed) to 0
// (ALLOWED) — the value carried by BOTH the vendor reference DU
// configuration and the packet capture of the live band-78 gNB, which
// agree with each other and disagreed with this codebase. The MIB at
// SFN 0 is therefore 01 06 04 where it was 01 06 06. See
// reference_mib_test.go for the full provenance, including why
// controlResourceSetZero and searchSpaceZero did NOT take the capture's
// 0 and 2.
//
// The oracle is stated here, in the test, on purpose: a test that says
// which cell it pins is honest, while a builder carrying the same
// numbers would be a default nobody chose.
func referenceBCHPayload(sfn uint16) uint32 {
	b0 := uint32(0x14) // coreset0 low bit 0, searchSpace0 2, cellBarred=notBarred, intraFreqReselection=allowed
	b1 := uint32(0x00) // ssb-SubcarrierOffset=0, pos2, coreset0 index 0 (high bits)
	b2 := (((uint32(sfn) >> 4) & 0x3f) << 1) | 1
	return (b0 << 16) | (b1 << 8) | b2
}

// genBCHPayload mirrors the C-side splice over the generated template:
// UPER byte 0 keeps the CHOICE bit (0x80) and the scsCommon bit (0x01),
// and takes the SFN's six MSBs at bits 6..1.
func genBCHPayload(tpl []byte, sfn uint16) uint32 {
	b0 := (uint32(tpl[0]) & 0x81) | ((uint32(sfn)>>4)&0x3f)<<1
	return (uint32(tpl[2]) << 16) | (uint32(tpl[1]) << 8) | b0
}

// The generated MIB template must reproduce the reference cell's PBCH
// payload bit-for-bit at every SFN — proving the codec encodes the cell
// we decided on, and that the SFN splice the broadcaster performs is
// exactly the one the codec would.
func TestBuildMIBReproducesReference(t *testing.T) {
	tpl, err := BuildMIB(DefaultMIBConfig())
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	want := []byte{0x01, 0x00, 0x14} // UPER(MIB) with sfn=0: coreset0 0, searchSpace0 2 (was 01 06 04)
	if !bytes.Equal(tpl, want) {
		t.Fatalf("MIB template mismatch: got %x want %x", tpl, want)
	}
	for _, sfn := range []uint16{0, 1, 15, 16, 17, 128, 512, 1023} {
		if g, l := genBCHPayload(tpl, sfn), referenceBCHPayload(sfn); g != l {
			t.Fatalf("sfn %d: payload %06x != reference %06x", sfn, g, l)
		}
	}
}

// tableBCHPayload assembles the SSB bchPayload u32 the way the O-DU
// scheduler does from a table entry: the three UPER bytes little-endian.
func tableBCHPayload(entry []byte) uint32 {
	return uint32(entry[0]) | uint32(entry[1])<<8 | uint32(entry[2])<<16
}

// The codec-generated MIB table must reproduce the reference cell's
// PBCH payload for every one of the 64 distinct systemFrameNumber
// values — so the production path (per-SFN codec encoding, runtime
// table lookup) puts the intended MIB on the air at every frame, with
// no bit-splicing on the fast path.
func TestBuildMIBTableMatchesReference(t *testing.T) {
	tbl, err := BuildMIBTable(DefaultMIBConfig())
	if err != nil {
		t.Fatalf("table: %v", err)
	}
	if len(tbl) != MIBSFNCount*3 {
		t.Fatalf("table length %d, want %d", len(tbl), MIBSFNCount*3)
	}
	for i := 0; i < MIBSFNCount; i++ {
		sfn := uint16(i) << 4 // any SFN whose six MSBs equal i
		entry := tbl[i*3 : i*3+3]
		if got, want := tableBCHPayload(entry), referenceBCHPayload(sfn); got != want {
			t.Fatalf("sfn-msb %d (sfn %d): table payload %06x != reference %06x",
				i, sfn, got, want)
		}
	}
	// Every LSB within a 16-frame block maps to the same table entry.
	for _, sfn := range []uint16{0, 5, 15, 16, 31, 512, 1023} {
		entry := tbl[int((sfn>>4)&0x3f)*3:]
		if got, want := tableBCHPayload(entry[:3]), referenceBCHPayload(sfn); got != want {
			t.Fatalf("sfn %d: indexed payload %06x != reference %06x", sfn, got, want)
		}
	}
}

// scsCommentRE finds the radio.scs_common value the dump names in its
// header comment. subCarrierSpacingCommon is the one MIB value that is
// not a mib: key -- it is the cell's SSB subcarrier spacing, configured
// once under radio: -- so the dump has to tell the operator where to
// put it, and this asserts it does.
var scsCommentRE = regexp.MustCompile(`(?m)^#\s+scs_common:\s*(\d+)`)

// The whole point of dumping the block is that the shipped file is
// GENERATED from the reference values, not retyped from them. That is only true if the dump loads: this feeds the dumper's
// own output back through the YAML loader, the required-field check and
// the builder, and asserts the reference cell's 3 UPER bytes come out
// the far end. A block that looks right but does not parse -- a wrong
// key, a wrong indent -- fails here rather than on a cell that no UE
// can find.
func TestDumpedMIBYAMLRebuildsTheReferenceMIB(t *testing.T) {
	dump := dumpMIBConfigYAML()
	// Loaded into the REAL section types (the mib: and radio: fragments
	// bind config.MIBConfig and config.RadioConfig, the structs the O1
	// mmtMib / mmtCellRadio containers are generated from): a key the
	// sections do not bind is a value an operator would set and the cell
	// would never read.
	var doc struct {
		MIB   config.MIBConfig   `yaml:"mib"`
		Radio config.RadioConfig `yaml:"radio"`
	}
	if err := yaml.Unmarshal([]byte(dump), &doc); err != nil {
		t.Fatalf("the dumped mib: block is not loadable YAML: %v\n%s", err, dump)
	}
	file := config.Config{MIB: doc.MIB, Radio: doc.Radio}
	params := file.MIBBlock()
	// Every mib: key must have arrived; radio.scs_common is expected to
	// be the only one outstanding, because the block deliberately does
	// not carry a second copy of an SMO-owned parameter.
	if miss := params.Missing(); len(miss) != 1 || miss[0] != "radio.scs_common" {
		t.Fatalf("after loading the dump, Missing() = %v, want [radio.scs_common]", miss)
	}
	sub := scsCommentRE.FindStringSubmatch(dump)
	if sub == nil {
		t.Fatalf("the dump never says what radio.scs_common must be:\n%s", dump)
	}
	n, err := strconv.ParseUint(sub[1], 10, 8)
	if err != nil {
		t.Fatalf("radio.scs_common in the dump is not a number: %v", err)
	}
	scs := uint8(n)
	file.Radio.SCSCommon = &scs
	params = file.MIBBlock()
	if miss := params.Missing(); len(miss) != 0 {
		t.Fatalf("with radio.scs_common set, Missing() = %v, want none", miss)
	}

	got, err := MIBFromParams(params)
	if err != nil {
		t.Fatalf("the dumped configuration was rejected by the builder: %v", err)
	}
	if want := referenceMIBConfig(); got != want {
		t.Fatalf("configuration round-trip changed the MIB:\n got %+v\nwant %+v", got, want)
	}
	raw, err := BuildMIB(got)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if want := []byte{0x01, 0x00, 0x14}; !bytes.Equal(raw, want) {
		t.Fatalf("MIB from the dumped configuration: got %x want %x", raw, want)
	}
}

// The dump is only a migration if its keys are the keys the loader
// reads. Checked against the struct rather than against a list here,
// because a list would be a third place to keep in step.
func TestDumpedMIBYAMLKeysMatchSchema(t *testing.T) {
	dump := dumpMIBConfigYAML()
	rt := reflect.TypeOf(config.MIBParams{})
	want := map[string]bool{}
	for i := 0; i < rt.NumField(); i++ {
		tag := strings.Split(rt.Field(i).Tag.Get("yaml"), ",")[0]
		if tag == "" || tag == "-" {
			continue // not settable from the mib: block
		}
		want[tag] = true
		if !strings.Contains(dump, "\n  "+tag+":") {
			t.Errorf("mib: block omits %s, so a deployment generated from it "+
				"would refuse to start", tag)
		}
	}
	// And nothing extra: a key the schema does not read is a value an
	// operator would set and the cell would ignore.
	for _, line := range strings.Split(dump, "\n") {
		if !strings.HasPrefix(line, "  ") || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		key := strings.TrimSpace(strings.SplitN(line, ":", 2)[0])
		if key != "" && !want[key] {
			t.Errorf("mib: block sets %q, which config.MIBParams does not read", key)
		}
	}
}

// An unconfigured MIB must stop the cell and say what is missing. The
// count matters as much as the failure: naming one key at a time turns
// a single edit into seven restarts.
func TestMIBFromParamsNamesEveryMissingValue(t *testing.T) {
	_, err := MIBFromParams(config.MIBParams{})
	if err == nil {
		t.Fatal("an empty MIB configuration was accepted; the cell would " +
			"broadcast cellBarred=barred and every UE would abandon it")
	}
	for _, name := range []string{
		"radio.scs_common",
		"mib.ssb_subcarrier_offset",
		"mib.dmrs_type_a_position",
		"mib.coreset0_index",
		"mib.search_space0",
		"mib.cell_barred",
		"mib.intra_freq_reselection",
	} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("bring-up failure does not name %s: %v", name, err)
		}
	}
	// A configured ZERO is a setting, not an omission: cell_barred = 0
	// means BARRED and dmrs_type_a_position = 0 means pos2.
	zero := uint8(0)
	full := config.MIBParams{
		SCSCommon: &zero, SSBSubcarrierOffset: &zero, DMRSTypeAPosition: &zero,
		Coreset0Index: &zero, SearchSpace0: &zero, CellBarred: &zero,
		IntraFreqReselection: &zero,
	}
	if miss := full.Missing(); len(miss) != 0 {
		t.Errorf("a MIB configured entirely to zero read as unconfigured: %v", miss)
	}
	if _, err := MIBFromParams(full); err != nil {
		t.Errorf("an all-zero MIB configuration was rejected: %v", err)
	}
}

// TestDumpMIBConfigYAML writes the mib: block to the path in
// GNB_DUMP_MIB so the shipped configuration can be assembled from the
// values themselves rather than retyped. Skipped unless the variable is
// set (the same shape as TestDumpCellGroupHex).
func TestDumpMIBConfigYAML(t *testing.T) {
	out := os.Getenv("GNB_DUMP_MIB")
	if out == "" {
		t.Skip("set GNB_DUMP_MIB=<path> to dump the mib: block")
	}
	if err := os.WriteFile(out, []byte(dumpMIBConfigYAML()), 0o644); err != nil {
		t.Fatalf("write %s: %v", out, err)
	}
	t.Logf("wrote the mib: block to %s:\n%s", out, dumpMIBConfigYAML())
}
