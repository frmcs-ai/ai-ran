// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package gnb

// EEPROM access depends on Linux I2C ioctls (I2C_SLAVE 0x0703) and
// hand-coded struct layouts on the gNB board. The Flask reference
// reads from /dev/i2c-1 at device 0x50 (board configs) and 0x54
// (serial number).
//
// Porting that to Go is mechanical (golang.org/x/sys/unix.IoctlSetInt
// + sequential read of the section table) but the section-table data
// is bound to the Tarang7801 hardware revision. Until the ME team
// re-publishes the board+serial section schemas as a portable file
// (likely YAML or JSON next to the binary), this layer returns the
// section names but no values.
//
// API contract preserved so the existing /eeprom JS works unchanged:
//
//   GET /api/eeprom              → {"sections":["board_configs","board_serial_num"]}
//   GET /api/eeprom/<section>    → 501 (not implemented in this slice)

// EEPROMSections is the well-known list surfaced to the EMS UI.
// Mirrors the keys ems-gnb's models/eeprom_board.py exposed.
var EEPROMSections = []string{
	"board_configs",
	"board_serial_num",
}

// EEPROMSectionImplemented reports whether the named section can be
// read on the current build. Today: false. When the I2C reader lands,
// flip on a per-section basis here.
func EEPROMSectionImplemented(name string) bool {
	_ = name
	return false
}
