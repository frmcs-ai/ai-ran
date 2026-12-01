// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kpm

import (
	"encoding/binary"
	"fmt"
	"sort"
	"strings"
	"time"

	kpmgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2sm-kpm"
)

// E2SM-KPM ASN.1 Indication encoding from the checked-in
// codecs/api/asn1/e2sm-kpm schema.
//
// Local authority: O-RAN.WG3.TS.E2SM-KPM-R005-v08.00. This encoder is checked
// against the local ASN.1 source under codecs/api/asn1/e2sm-kpm. Format 1 is chosen
// because:
//   - Header Format 1 carries collection start time + sender info,
//     matching what cpcounters has available
//   - Message Format 1 carries a flat MeasurementData list keyed by
//     MeasurementInfoList, which is the natural shape of our
//     counter snapshot map
//
// BuildHeaderASN1 encodes an E2SM-KPM Indication Header Format 1
// with the collection start time set to `at` and the sender
// identity.
//
// Sender identity is mandatory local deployment policy. Exact local ASN.1
// text in E2SM-KPM-IEs.asn declares senderName, senderType, and vendorName as
// PrintableString fields; this implementation deliberately supplies all three.
//
// Convention note: the spec wraps Format 1 inside a top-level
// E2SMKPMIndicationHeader CHOICE; the local codec runtime doesn't
// support raw `interface{}` CHOICE fields, so we encode the Format 1
// struct directly — same convention used by the DU-side KPM source
// (odu/internal/e2ap/sm/kpm). Format 1 is the only form we emit, so
// receivers decode it directly via E2SMKPMIndicationHeaderFormat1.
func BuildHeaderASN1(at time.Time, senderName, senderType, vendorName string) ([]byte, error) {
	if strings.TrimSpace(senderName) == "" || strings.TrimSpace(senderType) == "" || strings.TrimSpace(vendorName) == "" {
		return nil, fmt.Errorf("kpm header: sender name, type, and vendor are required")
	}
	// TimeStamp is an 8-octet OCTET STRING. We encode unix-ns big
	// endian — RIC consumers (or our decode helper) read it back.
	ts := make(kpmgen.TimeStamp, 8)
	binary.BigEndian.PutUint64(ts, uint64(at.UnixNano()))

	hdr1 := &kpmgen.E2SMKPMIndicationHeaderFormat1{
		ColletStartTime: ts,
		SenderName:      &senderName,
		SenderType:      &senderType,
		VendorName:      &vendorName,
	}
	return hdr1.MarshalAPER()
}

// BuildSingleMeasurementASN1 encodes one E2SM-KPM Indication
// Message Format 1 carrying exactly ONE measurement
// (name, value). The producer calls this per counter and emits
// one Indication per counter so each Indication is consumable on
// its own (one MeasInfoItem + one MeasDataItem).
//
// Background on the per-counter pattern: the local codec runtime
// has a bug encoding multi-item extensible SEQUENCE OFs (the
// second and later items don't round-trip cleanly), so we keep
// each Indication to a single measurement. Spec-wise this is
// fully legal — RIC consumers happily handle N indications
// covering N counters.
func BuildSingleMeasurementASN1(name string, value uint64) ([]byte, error) {
	measName := kpmgen.MeasurementTypeName(name)
	noLabel := int64(0)
	infoList := kpmgen.MeasurementInfoList{{
		MeasType: kpmgen.MeasurementType{
			Present:  kpmgen.MeasurementTypePresentMeasName,
			MeasName: &measName,
		},
		LabelInfoList: kpmgen.LabelInfoList{{
			MeasLabel: kpmgen.MeasurementLabel{NoLabel: &noLabel},
		}},
	}}
	v := int64(value)
	dataList := kpmgen.MeasurementData{{
		MeasRecord: kpmgen.MeasurementRecord{{
			Present: kpmgen.MeasurementRecordItemPresentInteger,
			Integer: &v,
		}},
	}}
	msg1 := &kpmgen.E2SMKPMIndicationMessageFormat1{
		MeasData:     dataList,
		MeasInfoList: &infoList,
	}
	// Same convention as Header: encode Format 1 directly. See
	// BuildHeaderASN1 doc for why we skip the CHOICE wrapper.
	return msg1.MarshalAPER()
}

// BuildMessagesASN1 returns one encoded Indication-Message per
// counter, in deterministic name-sorted order. The producer
// iterates and emits one Indication per element.
func BuildMessagesASN1(snap map[string]uint64) ([]NamedMessage, error) {
	names := make([]string, 0, len(snap))
	for k := range snap {
		names = append(names, k)
	}
	sort.Strings(names)
	out := make([]NamedMessage, 0, len(names))
	for _, name := range names {
		enc, err := BuildSingleMeasurementASN1(name, snap[name])
		if err != nil {
			return nil, err
		}
		out = append(out, NamedMessage{Name: name, Value: snap[name], Encoded: enc})
	}
	return out, nil
}

// NamedMessage pairs a counter name + value with its encoded
// single-measurement Indication-Message payload.
type NamedMessage struct {
	Name    string
	Value   uint64
	Encoded []byte
}

// DecodeSingleMeasurementASN1 is the inverse of
// BuildSingleMeasurementASN1 — extracts the (name, value) pair
// from a single-measurement Format-1 Indication Message.
//
// Returns "", 0 for absent fields; non-Integer records map to 0
// with the name preserved.
func DecodeSingleMeasurementASN1(enc []byte) (string, uint64, error) {
	msg1 := &kpmgen.E2SMKPMIndicationMessageFormat1{}
	if err := msg1.UnmarshalAPER(enc); err != nil {
		return "", 0, err
	}
	if msg1.MeasInfoList == nil || len(*msg1.MeasInfoList) == 0 {
		return "", 0, nil
	}
	info := (*msg1.MeasInfoList)[0]
	var name string
	if info.MeasType.Present == kpmgen.MeasurementTypePresentMeasName && info.MeasType.MeasName != nil {
		name = string(*info.MeasType.MeasName)
	}
	if len(msg1.MeasData) == 0 || len(msg1.MeasData[0].MeasRecord) == 0 {
		return name, 0, nil
	}
	r := msg1.MeasData[0].MeasRecord[0]
	if r.Present == kpmgen.MeasurementRecordItemPresentInteger && r.Integer != nil {
		return name, uint64(*r.Integer), nil
	}
	return name, 0, nil
}

// DecodeHeaderASN1 returns the collection start time + sender info
// from a Format-1 header.
type HeaderInfo struct {
	At         time.Time
	SenderName string
	SenderType string
	VendorName string
}

func DecodeHeaderASN1(enc []byte) (HeaderInfo, error) {
	hdr1 := &kpmgen.E2SMKPMIndicationHeaderFormat1{}
	if err := hdr1.UnmarshalAPER(enc); err != nil {
		return HeaderInfo{}, err
	}
	var out HeaderInfo
	if len(hdr1.ColletStartTime) >= 8 {
		ns := binary.BigEndian.Uint64(hdr1.ColletStartTime[:8])
		out.At = time.Unix(0, int64(ns))
	}
	if hdr1.SenderName != nil {
		out.SenderName = *hdr1.SenderName
	}
	if hdr1.SenderType != nil {
		out.SenderType = *hdr1.SenderType
	}
	if hdr1.VendorName != nil {
		out.VendorName = *hdr1.VendorName
	}
	return out, nil
}
