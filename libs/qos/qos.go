// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package qos exposes only standardized 5QI characteristics from the
// checked-in TS 23.501. It deliberately does not infer ARP, RLC mode, PDCP
// duplication, scheduler policy, admission thresholds, or a deployment use
// case from 5QI. TS 23.501 v19.8.0 clauses 5.7.2.1 and 5.7.3.1 describe those
// as signalled profile values or node-specific parameters; their owning
// NGAP/configuration paths must provide them explicitly.
package qos

// ResourceType is TS 23.501 v19.8.0 clause 5.7.3.2.
type ResourceType uint8

const (
	// Zero is intentionally invalid so an uninitialized Behavior cannot be
	// mistaken for standardized Non-GBR evidence.
	ResourceTypeUnknown ResourceType = iota
	ResourceTypeNonGBR
	ResourceTypeGBR
	ResourceTypeDelayCriticalGBR
)

func (r ResourceType) String() string {
	switch r {
	case ResourceTypeUnknown:
		return "unknown"
	case ResourceTypeNonGBR:
		return "non-GBR"
	case ResourceTypeGBR:
		return "GBR"
	case ResourceTypeDelayCriticalGBR:
		return "delay-critical-GBR"
	default:
		return "invalid"
	}
}

// Behavior is one row of TS 23.501 v19.8.0 Table 5.7.4-1. Zero for
// MaximumDataBurstVolumeBytes or AveragingWindowMs means the table says N/A.
// Label is the table's example-service summary and is never used as policy.
type Behavior struct {
	FiveQI                      uint8
	Resource                    ResourceType
	PriorityLevel               uint8
	PacketDelayBudgetMs         uint16
	PacketErrorRate             string
	MaximumDataBurstVolumeBytes uint32
	AveragingWindowMs           uint16
	Label                       string
}

// IsDelayCriticalGBR reports the resource type carried by the standardized
// table row. It deliberately does not rename that evidence to an operator
// service, UE category, or slice classification.
func (b Behavior) IsDelayCriticalGBR() bool {
	return b.Resource == ResourceTypeDelayCriticalGBR
}

// Lookup returns a checked-in standardized row. A non-standardized or
// unsupported 5QI is rejected because TS 23.501 clauses 5.7.2.1 and 5.7.3.1
// require its complete characteristics to be configured/signalled; silently
// substituting a standardized row would discard the network-provided profile.
func Lookup(fiveQI uint8) (Behavior, bool) {
	b, ok := table[fiveQI]
	return b, ok
}

func Known(fiveQI uint8) bool {
	_, ok := table[fiveQI]
	return ok
}

// All returns the standardized rows implemented here in ascending 5QI order.
func All() []Behavior {
	out := make([]Behavior, 0, len(table))
	for q := uint16(0); q <= 255; q++ {
		if b, ok := table[uint8(q)]; ok {
			out = append(out, b)
		}
	}
	return out
}

// Values below are copied from local TS 23.501 v19.8.0 Table 5.7.4-1
// (PDF pages 209-213). They are specification constants, not operator
// defaults. The table does not define ARP, RLC mode, or PDCP duplication.
var table = map[uint8]Behavior{
	1:  {1, ResourceTypeGBR, 20, 100, "10^-2", 0, 2000, "conversational-voice"},
	2:  {2, ResourceTypeGBR, 40, 150, "10^-3", 0, 2000, "conversational-video"},
	3:  {3, ResourceTypeGBR, 30, 50, "10^-3", 0, 2000, "real-time-gaming-v2x"},
	4:  {4, ResourceTypeGBR, 50, 300, "10^-6", 0, 2000, "non-conversational-video"},
	5:  {5, ResourceTypeNonGBR, 10, 100, "10^-6", 0, 0, "ims-signalling"},
	6:  {6, ResourceTypeNonGBR, 60, 300, "10^-6", 0, 0, "buffered-video-tcp"},
	7:  {7, ResourceTypeNonGBR, 70, 100, "10^-3", 0, 0, "voice-live-video-gaming"},
	8:  {8, ResourceTypeNonGBR, 80, 300, "10^-6", 0, 0, "buffered-video-tcp"},
	9:  {9, ResourceTypeNonGBR, 90, 300, "10^-6", 0, 0, "buffered-video-tcp"},
	10: {10, ResourceTypeNonGBR, 90, 1100, "10^-6", 0, 0, "satellite-buffered-video-tcp"},

	65: {65, ResourceTypeGBR, 7, 75, "10^-2", 0, 2000, "mission-critical-ptt-voice"},
	66: {66, ResourceTypeGBR, 20, 100, "10^-2", 0, 2000, "non-mission-critical-ptt-voice"},
	67: {67, ResourceTypeGBR, 15, 100, "10^-3", 0, 2000, "mission-critical-video"},
	69: {69, ResourceTypeNonGBR, 5, 60, "10^-6", 0, 0, "mission-critical-signalling"},
	70: {70, ResourceTypeNonGBR, 55, 200, "10^-6", 0, 0, "mission-critical-data"},
	71: {71, ResourceTypeGBR, 56, 150, "10^-6", 0, 2000, "live-uplink-streaming"},
	72: {72, ResourceTypeGBR, 56, 300, "10^-4", 0, 2000, "live-uplink-streaming"},
	73: {73, ResourceTypeGBR, 56, 300, "10^-8", 0, 2000, "live-uplink-streaming"},
	74: {74, ResourceTypeGBR, 56, 500, "10^-8", 0, 2000, "live-uplink-streaming"},
	75: {75, ResourceTypeGBR, 25, 50, "10^-2", 0, 2000, "v2x-a2x-messages"},
	76: {76, ResourceTypeGBR, 56, 500, "10^-4", 0, 2000, "live-uplink-streaming"},
	79: {79, ResourceTypeNonGBR, 65, 50, "10^-2", 0, 0, "v2x-messages"},
	80: {80, ResourceTypeNonGBR, 68, 10, "10^-6", 0, 0, "low-latency-embb"},

	82: {82, ResourceTypeDelayCriticalGBR, 19, 10, "10^-4", 255, 2000, "discrete-automation"},
	83: {83, ResourceTypeDelayCriticalGBR, 22, 10, "10^-4", 1354, 2000, "discrete-automation-v2x"},
	84: {84, ResourceTypeDelayCriticalGBR, 24, 30, "10^-5", 1354, 2000, "intelligent-transport"},
	85: {85, ResourceTypeDelayCriticalGBR, 21, 5, "10^-5", 255, 2000, "electricity-distribution-v2x"},
	86: {86, ResourceTypeDelayCriticalGBR, 18, 5, "10^-4", 1354, 2000, "v2x-messages"},
	87: {87, ResourceTypeDelayCriticalGBR, 25, 5, "10^-3", 500, 2000, "interactive-motion-tracking"},
	88: {88, ResourceTypeDelayCriticalGBR, 25, 10, "10^-3", 1125, 2000, "interactive-motion-tracking-ai-ml"},
	89: {89, ResourceTypeDelayCriticalGBR, 25, 15, "10^-4", 17000, 2000, "cloud-edge-rendering"},
	90: {90, ResourceTypeDelayCriticalGBR, 25, 20, "10^-4", 63000, 2000, "cloud-edge-rendering"},
}
