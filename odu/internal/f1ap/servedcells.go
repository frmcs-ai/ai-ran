// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package f1ap

import (
	"fmt"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"
	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// ServedCellConfig is the complete, resolved input for one F1 served cell.
// Every value is supplied by local/SMO configuration or by MIB/SIB generation
// from that configuration; this package does not invent a nominal cell.
type ServedCellConfig struct {
	MCC                            string
	MNC                            string
	NRCellIdentity                 uint64
	PCI                            uint16
	TAC                            uint32
	DLNRARFCN                      int64
	ULNRARFCN                      int64
	NRBand                         int64
	SCS                            uint8
	Duplex                         uint8
	DLNRBs                         uint16
	ULNRBs                         uint16
	MeasurementTimingConfiguration []byte
	MIB                            []byte
	SIB1                           []byte
}

// BuildServedCells builds the mandatory GNBDUServedCellsList used in F1 Setup.
// The checked-in F1AP ASN.1 states that GNB-DU-Served-Cells-List has SIZE
// (1..maxCellingNBDU), and each list item is mandatory with criticality reject.
func BuildServedCells(c ServedCellConfig) (*f1apgen.GNBDUServedCellsList, error) {
	plmn, err := encodeServedCellPLMN(c.MCC, c.MNC)
	if err != nil {
		return nil, err
	}
	if c.NRCellIdentity >= uint64(1)<<36 {
		return nil, fmt.Errorf("f1ap: NR cell identity %d does not fit the local ASN.1 BIT STRING (SIZE(36))", c.NRCellIdentity)
	}
	if c.PCI > 1007 {
		return nil, fmt.Errorf("f1ap: PCI %d is outside the local ASN.1 NRPCI range 0..1007", c.PCI)
	}
	if c.TAC > 0xffffff {
		return nil, fmt.Errorf("f1ap: TAC %#x does not fit FiveGS-TAC", c.TAC)
	}
	if c.DLNRARFCN < 0 || c.DLNRARFCN > 3279165 {
		return nil, fmt.Errorf("f1ap: DL NR-ARFCN %d is outside the local ASN.1 range 0..3279165", c.DLNRARFCN)
	}
	if c.ULNRARFCN < 0 || c.ULNRARFCN > 3279165 {
		return nil, fmt.Errorf("f1ap: UL NR-ARFCN %d is outside the local ASN.1 range 0..3279165", c.ULNRARFCN)
	}
	if c.NRBand < 1 || c.NRBand > 1024 {
		return nil, fmt.Errorf("f1ap: NR band %d is outside the local ASN.1 range 1..1024", c.NRBand)
	}
	// radio.scs_common uses the shared 15/30/60/120-kHz enum. Those four
	// entries have the same ordering in the checked-in RRC and F1AP ASN.1.
	if c.SCS > 3 {
		return nil, fmt.Errorf("f1ap: SCS enum %d is not supported by the shared radio/F1 mapping", c.SCS)
	}
	dlNRB, err := nrNRBForRBCount(c.DLNRBs)
	if err != nil {
		return nil, fmt.Errorf("f1ap: DL bandwidth: %w", err)
	}
	ulNRB, err := nrNRBForRBCount(c.ULNRBs)
	if err != nil {
		return nil, fmt.Errorf("f1ap: UL bandwidth: %w", err)
	}
	if len(c.MeasurementTimingConfiguration) == 0 {
		return nil, fmt.Errorf("f1ap: MeasurementTimingConfiguration is required")
	}
	if len(c.MIB) == 0 || len(c.SIB1) == 0 {
		return nil, fmt.Errorf("f1ap: configured MIB and SIB1 messages are required")
	}

	band := []f1apgen.FreqBandNrItem{{FreqBandIndicatorNr: c.NRBand}}
	dlFreq := f1apgen.NRFreqInfo{NRARFCN: c.DLNRARFCN, FreqBandListNr: band}
	ulFreq := f1apgen.NRFreqInfo{NRARFCN: c.ULNRARFCN, FreqBandListNr: band}
	dlBandwidth := f1apgen.TransmissionBandwidth{
		NRSCS: f1apgen.NRSCS(c.SCS),
		NRNRB: dlNRB,
	}
	ulBandwidth := f1apgen.TransmissionBandwidth{
		NRSCS: f1apgen.NRSCS(c.SCS),
		NRNRB: ulNRB,
	}

	var mode f1apgen.NRModeInfo
	switch c.Duplex {
	case 0:
		mode = f1apgen.NRModeInfo{
			Present: f1apgen.NRModeInfoPresentFDD,
			FDD: &f1apgen.FDDInfo{
				ULNRFreqInfo:            ulFreq,
				DLNRFreqInfo:            dlFreq,
				ULTransmissionBandwidth: ulBandwidth,
				DLTransmissionBandwidth: dlBandwidth,
			},
		}
	case 1:
		if c.DLNRARFCN != c.ULNRARFCN {
			return nil, fmt.Errorf("f1ap: TDD served cell requires equal DL/UL NR-ARFCN")
		}
		if c.DLNRBs != c.ULNRBs {
			return nil, fmt.Errorf("f1ap: TDD served cell requires equal DL/UL resource-block counts")
		}
		mode = f1apgen.NRModeInfo{
			Present: f1apgen.NRModeInfoPresentTDD,
			TDD: &f1apgen.TDDInfo{
				NRFreqInfo:            dlFreq,
				TransmissionBandwidth: dlBandwidth,
			},
		}
	default:
		return nil, fmt.Errorf("f1ap: duplex enum %d is not 0 (FDD) or 1 (TDD)", c.Duplex)
	}

	tac := f1apgen.FiveGSTAC([]byte{
		byte(c.TAC >> 16),
		byte(c.TAC >> 8),
		byte(c.TAC),
	})
	item := &f1apgen.GNBDUServedCellsItem{
		ServedCellInformation: f1apgen.ServedCellInformation{
			NRCGI: f1apgen.NRCGI{
				PLMNIdentity:   f1apgen.PLMNIdentity(append([]byte(nil), plmn[:]...)),
				NRCellIdentity: f1apgen.NRCellIdentity(bitStringFromConfiguredUint(c.NRCellIdentity, 36)),
			},
			NRPCI:     f1apgen.NRPCI(c.PCI),
			FiveGSTAC: &tac,
			ServedPLMNs: f1apgen.ServedPLMNsList{{
				PLMNIdentity: f1apgen.PLMNIdentity(append([]byte(nil), plmn[:]...)),
			}},
			NRModeInfo:                     mode,
			MeasurementTimingConfiguration: append([]byte(nil), c.MeasurementTimingConfiguration...),
		},
		GNBDUSystemInformation: &f1apgen.GNBDUSystemInformation{
			MIBMessage:  f1apgen.MIBMessage(append([]byte(nil), c.MIB...)),
			SIB1Message: f1apgen.SIB1Message(append([]byte(nil), c.SIB1...)),
		},
	}
	list := f1apgen.GNBDUServedCellsList{{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUServedCellsItem),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.GNBDUServedCellsItemIEsValue{
			Present:              f1apgen.GNBDUServedCellsItemIEsValuePresentGNBDUServedCellsItem,
			GNBDUServedCellsItem: item,
		},
	}}
	return &list, nil
}

// BuildMeasurementTimingConfiguration produces the UPER-encoded RRC
// MeasurementTimingConfiguration carried by F1AP. The checked-in RRC ASN.1
// defines SSB-MTC periodicityAndOffset as sf5/sf10/sf20/sf40/sf80/sf160 and
// duration as sf1..sf5. The public inputs retain the corresponding config
// enums: ssbPeriod 0..5, durationSubframes 1..5.
func BuildMeasurementTimingConfiguration(
	carrierARFCN int64,
	scs uint8,
	ssbPeriod uint8,
	offset uint16,
	durationSubframes uint8,
) ([]byte, error) {
	if carrierARFCN < 0 || carrierARFCN > 3279165 {
		return nil, fmt.Errorf("f1ap: measurement carrier NR-ARFCN %d is outside 0..3279165", carrierARFCN)
	}
	if scs > 4 {
		return nil, fmt.Errorf("f1ap: measurement SSB SCS enum %d is outside kHz15..kHz240", scs)
	}
	if durationSubframes < 1 || durationSubframes > 5 {
		return nil, fmt.Errorf("f1ap: measurement duration %d is outside sf1..sf5", durationSubframes)
	}

	offsetValue := int64(offset)
	periodicity := rrcgen.SSBMTCPeriodicityAndOffset{}
	switch ssbPeriod {
	case 0:
		if offset > 4 {
			return nil, fmt.Errorf("f1ap: sf5 measurement offset %d is outside 0..4", offset)
		}
		periodicity.Present = rrcgen.SSBMTCPeriodicityAndOffsetPresentSf5
		periodicity.Sf5 = &offsetValue
	case 1:
		if offset > 9 {
			return nil, fmt.Errorf("f1ap: sf10 measurement offset %d is outside 0..9", offset)
		}
		periodicity.Present = rrcgen.SSBMTCPeriodicityAndOffsetPresentSf10
		periodicity.Sf10 = &offsetValue
	case 2:
		if offset > 19 {
			return nil, fmt.Errorf("f1ap: sf20 measurement offset %d is outside 0..19", offset)
		}
		periodicity.Present = rrcgen.SSBMTCPeriodicityAndOffsetPresentSf20
		periodicity.Sf20 = &offsetValue
	case 3:
		if offset > 39 {
			return nil, fmt.Errorf("f1ap: sf40 measurement offset %d is outside 0..39", offset)
		}
		periodicity.Present = rrcgen.SSBMTCPeriodicityAndOffsetPresentSf40
		periodicity.Sf40 = &offsetValue
	case 4:
		if offset > 79 {
			return nil, fmt.Errorf("f1ap: sf80 measurement offset %d is outside 0..79", offset)
		}
		periodicity.Present = rrcgen.SSBMTCPeriodicityAndOffsetPresentSf80
		periodicity.Sf80 = &offsetValue
	case 5:
		if offset > 159 {
			return nil, fmt.Errorf("f1ap: sf160 measurement offset %d is outside 0..159", offset)
		}
		periodicity.Present = rrcgen.SSBMTCPeriodicityAndOffsetPresentSf160
		periodicity.Sf160 = &offsetValue
	default:
		return nil, fmt.Errorf("f1ap: SSB period enum %d is outside ms5..ms160", ssbPeriod)
	}

	frequencyAndTiming := &struct {
		CarrierFreq                       rrcgen.ARFCNValueNR      `aper:"valueLB:0,valueUB:3279165"`
		SsbSubcarrierSpacing              rrcgen.SubcarrierSpacing `aper:"valueLB:0,valueUB:7"`
		SsbMeasurementTimingConfiguration rrcgen.SSBMTC
		SsRSSIMeasurement                 *rrcgen.SSRSSIMeasurement `aper:"optional"`
	}{
		CarrierFreq:          rrcgen.ARFCNValueNR(carrierARFCN),
		SsbSubcarrierSpacing: rrcgen.SubcarrierSpacing(scs),
		SsbMeasurementTimingConfiguration: rrcgen.SSBMTC{
			PeriodicityAndOffset: periodicity,
			Duration:             int64(durationSubframes - 1),
		},
	}
	timingList := rrcgen.MeasTimingList{{FrequencyAndTiming: frequencyAndTiming}}
	message := rrcgen.MeasurementTimingConfiguration{
		CriticalExtensions: rrcgen.MeasurementTimingConfigurationCriticalExtensions{
			Present: rrcgen.MeasurementTimingConfigurationCriticalExtensionsPresentC1,
			C1: &rrcgen.MeasurementTimingConfigurationCriticalExtensionsC1{
				Present: rrcgen.MeasurementTimingConfigurationCriticalExtensionsC1PresentMeasTimingConf,
				MeasTimingConf: &rrcgen.MeasurementTimingConfigurationIEs{
					MeasTiming: &timingList,
				},
			},
		},
	}
	encoded, err := message.MarshalUPER()
	if err != nil {
		return nil, fmt.Errorf("f1ap: encode MeasurementTimingConfiguration: %w", err)
	}
	return encoded, nil
}

// nrNRBForRBCount maps a configured physical RB count to the exact NRNRB
// ENUMERATED value in the checked-in F1AP ASN.1. It is codec mapping, not a
// deployment default; an unlisted count is rejected.
func nrNRBForRBCount(n uint16) (f1apgen.NRNRB, error) {
	values := map[uint16]f1apgen.NRNRB{
		11: f1apgen.NRNRB_Nrb11, 18: f1apgen.NRNRB_Nrb18,
		24: f1apgen.NRNRB_Nrb24, 25: f1apgen.NRNRB_Nrb25,
		31: f1apgen.NRNRB_Nrb31, 32: f1apgen.NRNRB_Nrb32,
		38: f1apgen.NRNRB_Nrb38, 51: f1apgen.NRNRB_Nrb51,
		52: f1apgen.NRNRB_Nrb52, 65: f1apgen.NRNRB_Nrb65,
		66: f1apgen.NRNRB_Nrb66, 78: f1apgen.NRNRB_Nrb78,
		79: f1apgen.NRNRB_Nrb79, 93: f1apgen.NRNRB_Nrb93,
		106: f1apgen.NRNRB_Nrb106, 107: f1apgen.NRNRB_Nrb107,
		121: f1apgen.NRNRB_Nrb121, 132: f1apgen.NRNRB_Nrb132,
		133: f1apgen.NRNRB_Nrb133, 135: f1apgen.NRNRB_Nrb135,
		160: f1apgen.NRNRB_Nrb160, 162: f1apgen.NRNRB_Nrb162,
		189: f1apgen.NRNRB_Nrb189, 216: f1apgen.NRNRB_Nrb216,
		217: f1apgen.NRNRB_Nrb217, 245: f1apgen.NRNRB_Nrb245,
		264: f1apgen.NRNRB_Nrb264, 270: f1apgen.NRNRB_Nrb270,
		273: f1apgen.NRNRB_Nrb273, 33: f1apgen.NRNRB_Nrb33,
		62: f1apgen.NRNRB_Nrb62, 124: f1apgen.NRNRB_Nrb124,
		148: f1apgen.NRNRB_Nrb148, 248: f1apgen.NRNRB_Nrb248,
		44: f1apgen.NRNRB_Nrb44, 58: f1apgen.NRNRB_Nrb58,
		92: f1apgen.NRNRB_Nrb92, 119: f1apgen.NRNRB_Nrb119,
		188: f1apgen.NRNRB_Nrb188, 242: f1apgen.NRNRB_Nrb242,
		15: f1apgen.NRNRB_Nrb15, 35: f1apgen.NRNRB_Nrb35,
	}
	v, ok := values[n]
	if !ok {
		return 0, fmt.Errorf("%d RB is not an NRNRB value in the local F1AP ASN.1", n)
	}
	return v, nil
}

func encodeServedCellPLMN(mcc, mnc string) ([3]byte, error) {
	var out [3]byte
	if len(mcc) != 3 || (len(mnc) != 2 && len(mnc) != 3) {
		return out, fmt.Errorf("f1ap: MCC must have 3 digits and MNC 2 or 3 digits")
	}
	for _, s := range []string{mcc, mnc} {
		for _, c := range []byte(s) {
			if c < '0' || c > '9' {
				return out, fmt.Errorf("f1ap: MCC/MNC must contain decimal digits")
			}
		}
	}
	d := func(c byte) byte { return c - '0' }
	mnc3 := byte(0xf)
	if len(mnc) == 3 {
		mnc3 = d(mnc[2])
	}
	out[0] = d(mcc[1])<<4 | d(mcc[0])
	out[1] = mnc3<<4 | d(mcc[2])
	out[2] = d(mnc[1])<<4 | d(mnc[0])
	return out, nil
}

func bitStringFromConfiguredUint(v uint64, bits uint8) runtime.BitString {
	nbytes := (int(bits) + 7) / 8
	out := make([]byte, nbytes)
	v <<= uint(nbytes*8) - uint(bits)
	for i := 0; i < nbytes; i++ {
		out[nbytes-1-i] = byte(v >> (8 * uint(i)))
	}
	return runtime.BitString{Bytes: out, BitLength: uint64(bits)}
}
