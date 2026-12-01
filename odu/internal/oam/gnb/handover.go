// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package gnb

import (
	"errors"
	"fmt"
	"net"
	"strconv"

	"github.com/beevik/etree"
)

// IntraNeighbor is one entry in the intra-frequency neighbor list.
// Fields match the Flask wire format so the existing JS posts work
// unchanged.
type IntraNeighbor struct {
	GnbID      int    `json:"gnb_id"`
	CellID     int    `json:"cell_id"`
	PCI        int    `json:"pci"`
	NeighborIP string `json:"neighbor_ip"`
	NRTCI      int64  `json:"nrtci"`
}

// InterNeighbor extends IntraNeighbor with a frequency field. The
// Flask reference uses the LAST neighbor's frequency as a global
// downlink/uplink center frequency — we do the same.
type InterNeighbor struct {
	IntraNeighbor
	Frequency int `json:"frequency"`
}

// CalculateNRTCI: ((gnbID << 4 | cellID) << 28) | (pci << 18).
func CalculateNRTCI(gnbID, cellID, pci int) int64 {
	return (int64(gnbID)<<4|int64(cellID))<<28 | int64(pci)<<18
}

// DecodeNRTCI returns (gnbID, cellID, pci).
func DecodeNRTCI(n int64) (int, int, int) {
	pci := int((n >> 18) & 0x3FF)
	cellID := int((n >> 28) & 0xF)
	gnbID := int((n >> 32) & 0x3FF)
	return gnbID, cellID, pci
}

// ValidateIntra returns errors found in `n`. Empty slice = OK.
func ValidateIntra(n *IntraNeighbor) []string {
	var errs []string
	if n.GnbID < 0 || n.GnbID > 1023 {
		errs = append(errs, "gNB ID must be 0-1023")
	}
	if n.CellID < 0 || n.CellID > 15 {
		errs = append(errs, "Cell ID must be 0-15")
	}
	if n.PCI < 0 || n.PCI > 1007 {
		errs = append(errs, "PCI must be 0-1007")
	}
	if ip := net.ParseIP(n.NeighborIP); ip == nil || ip.To4() == nil {
		errs = append(errs, "Neighbor IP must be a valid IPv4 address")
	}
	if len(errs) == 0 {
		// server-side recompute (don't trust client)
		n.NRTCI = CalculateNRTCI(n.GnbID, n.CellID, n.PCI)
	}
	return errs
}

// ValidateInter is ValidateIntra + frequency range check.
func ValidateInter(n *InterNeighbor) []string {
	errs := ValidateIntra(&n.IntraNeighbor)
	if n.Frequency < 0 || n.Frequency > 3279165 {
		errs = append(errs, "Frequency must be 0-3279165")
	}
	return errs
}

// WriteIntraNeighbors writes the slice into the CU gNB config XML.
// Each neighbor populates the i-th ExternalNRCellCU + ExternalGNBCUFunction.
func WriteIntraNeighbors(neighbors []IntraNeighbor) error {
	cuPath := Paths().CUGNBConfigFile
	if cuPath == "" {
		return errors.New("CU config file not configured")
	}
	for i, n := range neighbors {
		if err := WriteXMLField(cuPath, "ExternalNRCellCU", "nRTCI",
			strconv.FormatInt(n.NRTCI, 10), i); err != nil {
			return fmt.Errorf("neighbor %d nRTCI: %w", i+1, err)
		}
		if err := WriteXMLField(cuPath, "ExternalGNBCUFunction", "nrNeighbourGnbIpAddr",
			n.NeighborIP, i); err != nil {
			return fmt.Errorf("neighbor %d ip: %w", i+1, err)
		}
	}
	return nil
}

// ReadIntraNeighbors enumerates the CU XML for the current intra
// neighbor list. Returns an empty slice on missing file (matches
// Flask behaviour).
func ReadIntraNeighbors() ([]IntraNeighbor, error) {
	cuPath := Paths().CUGNBConfigFile
	if cuPath == "" {
		return []IntraNeighbor{}, nil
	}
	doc := etree.NewDocument()
	if err := doc.ReadFromFile(cuPath); err != nil {
		return []IntraNeighbor{}, nil
	}
	out := []IntraNeighbor{}
	for _, gnb := range findByLocalName(doc.Root(), "ExternalGNBCUFunction") {
		ipEl := firstChildByLocalName(gnb, "nrNeighbourGnbIpAddr")
		if ipEl == nil {
			continue
		}
		ip := ipEl.Text()
		for _, cell := range findByLocalName(gnb, "ExternalNRCellCU") {
			nrtciEl := firstChildByLocalName(cell, "nRTCI")
			if nrtciEl == nil {
				continue
			}
			n, err := strconv.ParseInt(nrtciEl.Text(), 10, 64)
			if err != nil {
				continue
			}
			gnbID, cellID, pci := DecodeNRTCI(n)
			out = append(out, IntraNeighbor{
				GnbID: gnbID, CellID: cellID, PCI: pci,
				NeighborIP: ip, NRTCI: n,
			})
		}
	}
	return out, nil
}

// WriteInterFrequency sets nDlCenterFreq + nUlCenterFreq on the DU
// XML using the given frequency value (validation is the caller's
// responsibility — see ValidateInter).
func WriteInterFrequency(freq int) error {
	duPath := Paths().DUGNBConfigFile
	if duPath == "" {
		return errors.New("DU config file not configured")
	}
	v := strconv.Itoa(freq)
	if err := WriteXMLField(duPath, "NRCellDU", "nDlCenterFreq", v, 0); err != nil {
		return err
	}
	return WriteXMLField(duPath, "NRCellDU", "nUlCenterFreq", v, 0)
}

// ReadInterFrequency returns the current global DL center freq (or
// "" when the file is missing — Flask returns null in that case).
func ReadInterFrequency() string {
	duPath := Paths().DUGNBConfigFile
	if duPath == "" {
		return ""
	}
	v, err := ReadXMLField(duPath, "NRCellDU", "nDlCenterFreq", 0)
	if err != nil {
		return ""
	}
	return v
}
