// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func rfTestPtr[T any](v T) *T { return &v }

func validRFConfig100MHz() Config {
	return Config{
		Radio: RadioConfig{
			SCSCommon:        rfTestPtr(uint8(1)),
			ChannelRasterKHz: rfTestPtr(uint16(30)),
			DLFrequencyKHz:   rfTestPtr(uint32(3608580)),
			ULFrequencyKHz:   rfTestPtr(uint32(3608580)),
			ARFCNDL:          rfTestPtr(uint32(640572)),
			ARFCNUL:          rfTestPtr(uint32(640572)),
			DLGridSize:       rfTestPtr(uint16(273)),
			ULGridSize:       rfTestPtr(uint16(273)),
			SSBOffsetPointA:  rfTestPtr(uint16(86)),
			SSBSubcarrierOff: rfTestPtr(uint8(0)),
			SSBSCSKHz:        rfTestPtr(uint16(30)),
		},
		SIB1: SIB1Config{Band: rfTestPtr(int64(78))},
		Management: ManagementConfig{Protocols: Extras{
			F1: F1Config{MeasurementTimingCarrierARFCN: rfTestPtr(uint32(638568))},
		}},
	}
}

func TestValidateRuntimeRunsRFGate(t *testing.T) {
	cfg, _, err := LoadDeployment(filepath.Join("..", "..", "..", "deployments", "dev-loopback", "odu.yaml"), shippedDatastore())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Radio.ARFCNDL = rfTestPtr(uint32(640573))
	err = cfg.ValidateRuntime()
	if err == nil || !strings.Contains(err.Error(), "n78 30 kHz raster") {
		t.Fatalf("ValidateRuntime did not run RF gate: %v", err)
	}
}

func TestShippedRFProfilesUseDerivedARFCNs(t *testing.T) {
	root := filepath.Join("..", "..", "..", "deployments")
	for _, tt := range []struct {
		name         string
		path         string
		carrierARFCN uint32
		ssbARFCN     uint32
	}{
		// Every startup document is deployed with the package datastore, which
		// carries the cell: one carrier and one cell-defining SSB.
		{"dev-loopback", filepath.Join(root, "dev-loopback", "odu.yaml"), 640572, 637536},
		{"oai-pnf", filepath.Join(root, "oai-pnf", "odu.yaml"), 640572, 637536},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, _, err := LoadDeployment(tt.path, shippedDatastore())
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Radio.ChannelRasterKHz == nil || *cfg.Radio.ChannelRasterKHz != 30 {
				t.Fatalf("channel_raster_khz = %v, want explicit 30", cfg.Radio.ChannelRasterKHz)
			}
			if cfg.Radio.ARFCNDL == nil || cfg.Radio.ARFCNUL == nil ||
				*cfg.Radio.ARFCNDL != tt.carrierARFCN || *cfg.Radio.ARFCNUL != tt.carrierARFCN {
				t.Fatalf("carrier ARFCNs = %v/%v, want %d", cfg.Radio.ARFCNDL, cfg.Radio.ARFCNUL, tt.carrierARFCN)
			}
			mtc := cfg.Management.Protocols.F1.MeasurementTimingCarrierARFCN
			if mtc == nil || *mtc != tt.ssbARFCN {
				t.Fatalf("cell-defining SSB ARFCN = %v, want %d", mtc, tt.ssbARFCN)
			}
			if err := cfg.ValidateRFFrequencyConsistency(); err != nil {
				t.Fatalf("RF consistency: %v", err)
			}
		})
	}
}

func TestValidateRFFrequencyConsistencyAcceptsDerivedProfiles(t *testing.T) {
	cfg := validRFConfig100MHz()
	if err := cfg.ValidateRFFrequencyConsistency(); err != nil {
		t.Fatalf("100 MHz profile: %v", err)
	}

	cfg.Radio.DLFrequencyKHz = rfTestPtr(uint32(3600120))
	cfg.Radio.ULFrequencyKHz = rfTestPtr(uint32(3600120))
	cfg.Radio.ARFCNDL = rfTestPtr(uint32(640008))
	cfg.Radio.ARFCNUL = rfTestPtr(uint32(640008))
	cfg.Radio.DLGridSize = rfTestPtr(uint16(106))
	cfg.Radio.ULGridSize = rfTestPtr(uint16(106))
	cfg.Management.Protocols.F1.MeasurementTimingCarrierARFCN = rfTestPtr(uint32(640008))
	if err := cfg.ValidateRFFrequencyConsistency(); err != nil {
		t.Fatalf("40 MHz profile: %v", err)
	}
}

func TestValidateRFFrequencyConsistencyRejectsOffRasterAndMismatches(t *testing.T) {
	tests := []struct {
		name string
		edit func(*Config)
		want string
	}{
		{"n78 off raster", func(c *Config) { c.Radio.ARFCNDL = rfTestPtr(uint32(640573)) }, "n78 30 kHz raster"},
		{"carrier center", func(c *Config) { c.Radio.ARFCNDL = rfTestPtr(uint32(640570)) }, "configured carrier center"},
		{"cell defining SSB", func(c *Config) {
			c.Management.Protocols.F1.MeasurementTimingCarrierARFCN = rfTestPtr(uint32(638570))
		}, "cell-defining SSB frequency"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validRFConfig100MHz()
			tt.edit(&cfg)
			err := cfg.ValidateRFFrequencyConsistency()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want substring %q", err, tt.want)
			}
		})
	}
}

func TestValidateRFFrequencyConsistencyRequiresConfiguredN78Raster(t *testing.T) {
	cfg := validRFConfig100MHz()
	cfg.Radio.ChannelRasterKHz = nil
	err := cfg.ValidateRFFrequencyConsistency()
	if err == nil || !strings.Contains(err.Error(), "radio.channel_raster_khz is required") {
		t.Fatalf("missing local n78 raster selection was not rejected: %v", err)
	}
}
