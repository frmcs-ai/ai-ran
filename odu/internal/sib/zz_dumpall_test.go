package sib

import (
	"os"
	"testing"
)

// Emit every configuration block this package can produce, so the
// shipped deployment file is GENERATED from the builders' own values
// rather than transcribed by hand. Transcription is how a config file
// and the code it configures come to disagree.
func TestDumpAllConfigBlocks(t *testing.T) {
	out := os.Getenv("GNB_DUMP_ALL")
	if out == "" {
		t.Skip("set GNB_DUMP_ALL=<path>")
	}
	all := dumpMIBConfigYAML() + "\n" +
		dumpSIB1ConfigYAML() + "\n" +
		dumpOtherSIConfigYAML() + "\n" +
		dumpRRCDedicatedConfigYAML() + "\n"
	if err := os.WriteFile(out, []byte(all), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %d bytes to %s", len(all), out)
}
