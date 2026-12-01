// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package gnb

import (
	"net"
	"strconv"
	"strings"
)

// NetworkConfigData is the merged shape returned by /api/gnb-config:
// every logical key in FieldRegistry plus the eth0-derived gnb_ip.
type NetworkConfigData struct {
	GnbIP             string `json:"gnbIp"`
	ChannelBwMHz      string `json:"bandwidth"`
	FrequencyBand     string `json:"frequency_band"`
	SubCarrierSpacing string `json:"scs"`
	DlCenterFreq      string `json:"frequency"`
	UlCenterFreq      string `json:"ul_frequency"`
	MCC               string `json:"mcc"`
	MNC               string `json:"mnc"`
	SST               string `json:"sst"`
	SD                string `json:"sd"`
	DlMimo            string `json:"mimo"`
	UlMimo            string `json:"ul_mimo"`
	CellID            string `json:"cellId"`
	PCI               string `json:"pci"`
	TAC               string `json:"tac"`
	TxPower           string `json:"txPower"`
	GnbID             string `json:"gnbId"`
	AmfIP             string `json:"amfIp"`
}

// GetNetworkConfigData reads the full set of XML-backed config
// fields plus the eth0 IP. Per-field read errors fall back to "" so
// the page still renders when fields are missing.
func GetNetworkConfigData() NetworkConfigData {
	get := func(k string) string {
		v, _ := ReadConfigValue(k, 0)
		return v
	}
	d := NetworkConfigData{
		ChannelBwMHz:      get("ChannelBwMHz"),
		FrequencyBand:     get("FrequencyBand"),
		SubCarrierSpacing: get("SubCarrierSpacing"),
		DlCenterFreq:      get("DlCenterFreq"),
		UlCenterFreq:      get("UlCenterFreq"),
		MCC:               get("MCC"),
		MNC:               get("MNC"),
		SST:               get("SST"),
		SD:                get("SD"),
		DlMimo:            get("DlMimo"),
		UlMimo:            get("UlMimo"),
		CellID:            get("CellId"),
		PCI:               get("PCI"),
		TAC:               get("TAC"),
		TxPower:           get("TxPower"),
		GnbID:             get("GnbId"),
		AmfIP:             get("AmfIp"),
	}
	d.GnbIP = readETH0IP(Paths().ETH0Path)
	// ChannelBwMHz is stored as "100MHZ" / "20MHZ" in XML; the UI
	// posts it as a bare integer ("100"). Strip the "MHZ" suffix
	// so the form select matches.
	if len(d.ChannelBwMHz) > 3 && d.ChannelBwMHz[len(d.ChannelBwMHz)-3:] == "MHZ" {
		d.ChannelBwMHz = d.ChannelBwMHz[:len(d.ChannelBwMHz)-3]
	}
	return d
}

// NetworkConfigInput is the JSON body of POST /submit-network-config.
type NetworkConfigInput struct {
	GnbIP     string `json:"gnbIp"`
	AmfIP     string `json:"amfIp"`
	Bandwidth string `json:"bandwidth"`
	Frequency string `json:"frequency"`
	MCC       string `json:"mcc"`
	MNC       string `json:"mnc"`
	SST       string `json:"sst"`
	SD        string `json:"sd"`
	MIMO      string `json:"mimo"`
	CellID    string `json:"cellId"`
	PCI       string `json:"pci"`
	TAC       string `json:"tac"`
	TxPower   string `json:"txPower"`
	GnbID     string `json:"gnbId"`
}

// ValidateNetworkConfig returns the list of human-readable errors.
// Empty slice = OK. Mirrors validate_config in the Flask reference.
func ValidateNetworkConfig(d NetworkConfigInput) []string {
	var errs []string
	for _, p := range []struct{ Field, Val string }{
		{"gnbIp", d.GnbIP}, {"amfIp", d.AmfIP},
	} {
		if p.Val != "" {
			if ip := net.ParseIP(p.Val); ip == nil || ip.To4() == nil {
				errs = append(errs, p.Field+" is not a valid IPv4 address")
			}
		}
	}
	checkInt := func(val, label string, lo, hi int) {
		if val == "" {
			return
		}
		v, err := strconv.Atoi(val)
		if err != nil {
			errs = append(errs, label+" must be an integer")
			return
		}
		if v < lo || v > hi {
			errs = append(errs, label+" must be between "+strconv.Itoa(lo)+" and "+strconv.Itoa(hi))
		}
	}
	checkInt(d.PCI, "PCI", 0, 1007)
	checkInt(d.TAC, "TAC", 0, 65535)
	checkInt(d.GnbID, "GNB ID", 0, 268435455)
	// Local TS 23.501 V19.8.0 Table 5.15.2.2-1 standardizes SST 1..7.
	// SD is optional in an S-NSSAI; when present, including 00:00:00, it
	// is exactly 24 bits. Parse and reject rather than masking bad input.
	checkInt(d.SST, "SST", 1, 7)
	if d.SD != "" {
		hex := strings.ReplaceAll(d.SD, ":", "")
		if len(hex) != 6 {
			errs = append(errs, "SD must contain exactly 24 hexadecimal bits")
		} else if _, err := strconv.ParseUint(hex, 16, 24); err != nil {
			errs = append(errs, "SD must be a 24-bit hexadecimal value")
		}
	}

	if d.Bandwidth != "" {
		switch d.Bandwidth {
		case "10", "20", "30", "40", "60", "80", "100":
		default:
			errs = append(errs, "Invalid bandwidth value")
		}
	}
	if d.MIMO != "" && d.MIMO != "2" && d.MIMO != "4" {
		errs = append(errs, "MIMO must be 2 or 4")
	}
	return errs
}

// WriteNetworkConfig flushes the input through the FieldRegistry to
// the XML files. Returns the per-key result map (true = success);
// any false entry means the file/field couldn't be updated.
func WriteNetworkConfig(d NetworkConfigInput) map[string]bool {
	out := map[string]bool{}
	put := func(key, val string) {
		if val == "" {
			return
		}
		out[key] = WriteConfigValue(key, val, 0) == nil
	}
	put("ChannelBwMHz", suffixMHZ(d.Bandwidth))
	put("DlCenterFreq", d.Frequency)
	put("UlCenterFreq", d.Frequency)
	put("MCC", d.MCC)
	put("MNC", d.MNC)
	put("SST", d.SST)
	// Unlike other optional form fields, empty SD is meaningful: it removes
	// the differentiator from the S-NSSAI and must not retain a stale value.
	out["SD"] = WriteConfigValue("SD", d.SD, 0) == nil
	put("DlMimo", d.MIMO)
	put("UlMimo", d.MIMO)
	put("CellId", d.CellID)
	put("PCI", d.PCI)
	put("TAC", d.TAC)
	put("TxPower", d.TxPower)
	put("GnbId", d.GnbID)
	put("AmfIp", d.AmfIP)
	if d.GnbIP != "" {
		out["GnbIp"] = updateETH0IP(Paths().ETH0Path, d.GnbIP) == nil
	}
	return out
}

func suffixMHZ(b string) string {
	if b == "" {
		return ""
	}
	return b + "MHZ"
}
