// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package gnb

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ProductInfo is the static identity of the gNB host: software
// version, model, and serial number. Surfaces at /api/gnb-info.
//
// The Flask reference reads three sources:
//   - kernel version via `uname -r`
//   - software version from a config-pointed text file
//   - model+serial from the EEPROM "board_configs" section
//
// EEPROM access lives in eeprom.go (port pending); for the first
// slice we surface kernel + sw version and leave model/serial as the
// "Unknown"/"Unavailable" defaults Flask uses when EEPROM probe fails.
type ProductInfo struct {
	Version string `json:"version"`
	Model   string `json:"model"`
	Serial  string `json:"serial"`
}

// ProductInfoSource lets tests inject deterministic responses.
type ProductInfoSource interface {
	KernelVersion() (string, error)
	SoftwareVersion() (string, error)
	ModelAndSerial() (model, serial string, err error)
}

// ProductInfoPaths drives the production source.
type ProductInfoPaths struct {
	SoftwareVersionFile string // "/raptor/etc/raptor2_software_version.txt"
	CommandTimeout      time.Duration
}

// DefaultProductInfoPaths matches the Flask defaults.
func DefaultProductInfoPaths() ProductInfoPaths {
	return ProductInfoPaths{
		SoftwareVersionFile: "/raptor/etc/raptor2_software_version.txt",
		CommandTimeout:      0, // host configuration is required before command execution
	}
}

type productInfoFileSource struct{ p ProductInfoPaths }

// NewProductInfoFileSource returns the host-local default source.
func NewProductInfoFileSource(p ProductInfoPaths) ProductInfoSource {
	return &productInfoFileSource{p: p}
}

func (s *productInfoFileSource) KernelVersion() (string, error) {
	to := s.p.CommandTimeout
	if to <= 0 {
		return "", errors.New("product-info command timeout is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), to)
	defer cancel()
	out, err := exec.CommandContext(ctx, "uname", "-r").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (s *productInfoFileSource) SoftwareVersion() (string, error) {
	b, err := os.ReadFile(s.p.SoftwareVersionFile)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// ModelAndSerial: EEPROM probe lands with the eeprom.go port. Until
// then, return the same fallbacks the Flask code uses on EEPROM
// error so /api/gnb-info renders without 500ing.
func (s *productInfoFileSource) ModelAndSerial() (string, string, error) {
	return "", "", errors.New("eeprom probe not implemented in this slice")
}

// ProductInfoOf returns the assembled struct for /api/gnb-info. On
// per-source error the Flask fallbacks are preserved: "Unavailable"
// for missing version, "Unknown"/"Unavailable" for missing EEPROM.
func ProductInfoOf(src ProductInfoSource) ProductInfo {
	pi := ProductInfo{Version: "Unavailable", Model: "Unknown", Serial: "Unavailable"}
	kernel, kerr := src.KernelVersion()
	sw, serr := src.SoftwareVersion()
	if kerr == nil && serr == nil {
		pi.Version = kernel + "/" + sw
	} else if kerr == nil {
		pi.Version = kernel
	}
	if model, serial, err := src.ModelAndSerial(); err == nil {
		if model != "" {
			pi.Model = model
		}
		if serial != "" {
			pi.Serial = serial
		}
	}
	return pi
}

// DefaultProductInfo is the package singleton wired to host probes.
var DefaultProductInfo = NewProductInfoFileSource(DefaultProductInfoPaths())
