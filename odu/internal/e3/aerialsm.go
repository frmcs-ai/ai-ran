// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e3

import (
	"fmt"

	sm "github.com/mmt/mmt-studio-gnb/codecs/gen/e3sm-aerial"
	"github.com/mmt/mmt-studio-gnb/odu/internal/e3/accel"
)

// AERIAL-SM registry: RAN function 2, the L1 capture stream.
const (
	RanFunctionAerialL1 = 2

	TelemetryIQCapture = 1
)

// maxIQSamplesPerInd keeps one indication's iqSamples inside the
// Checked-in codecs/api/asn1/e3sm-aerial/E3SM-AERIAL.asn bounds iqSamples at
// 16384 bytes, which is 4096 int16 I,Q pairs.
const maxIQSamplesPerInd = 4096

// AerialFunction serves the AERIAL-SM service model from an
// acceleration provider (CPU pseudo-I/Q or the cuPHY Data Lake).
type AerialFunction struct {
	Provider accel.Provider
	Log      Logger
}

// NewAerialFunction assembles the registerable RanFunction.
func NewAerialFunction(p accel.Provider, log Logger) RanFunction {
	f := &AerialFunction{Provider: p, Log: log}
	return RanFunction{
		ID:           RanFunctionAerialL1,
		TelemetryIDs: []int64{TelemetryIQCapture},
		ControlIDs:   nil, // capture is xApp-configured only (ConfigControl)
		Definition:   []byte("aerial-l1 iq capture"),
		Producer:     f,
		Control:      f,
	}
}

// HelloIndication sends the capture descriptor right after a
// subscription is accepted, so dApps can interpret the stream.
func (f *AerialFunction) HelloIndication() ([]byte, bool) {
	d := f.Provider.Describe()
	ind := sm.AerialIndicationData{
		IndicationPayload: sm.AerialIndicationPayload{
			Present: sm.AerialIndicationPayloadPresentCaptureDescriptor,
			CaptureDescriptor: &sm.AerialCaptureDescriptor{
				SourceName:   []byte(d.SourceName),
				SampleRateHz: d.SampleRateHz,
				Synthetic:    d.Synthetic,
			},
		},
	}
	if d.CenterFreqHz != nil {
		v := *d.CenterFreqHz
		ind.IndicationPayload.CaptureDescriptor.CenterFreqHz = &v
	}
	out, err := ind.MarshalAPER()
	if err != nil {
		f.Log.Errorf("[e3] aerial descriptor encode: %v", err)
		return nil, false
	}
	return out, true
}

// ProduceIndication streams the newest capture block.
func (f *AerialFunction) ProduceIndication(telemetryIDs []int64) ([]byte, bool) {
	rec, ok := f.Provider.Capture(maxIQSamplesPerInd)
	if !ok || len(rec.IQ) == 0 {
		return nil, false
	}
	raw := make([]byte, 2*len(rec.IQ)) // int16 LE interleaved I,Q
	for i, s := range rec.IQ {
		raw[2*i] = byte(uint16(s))
		raw[2*i+1] = byte(uint16(s) >> 8)
	}
	ts := rec.TimestampNs
	sfn := int64(rec.SFN)
	slot := int64(rec.Slot)
	ind := sm.AerialIndicationData{
		IndicationPayload: sm.AerialIndicationPayload{
			Present: sm.AerialIndicationPayloadPresentDataIndication,
			DataIndication: &sm.AerialDataIndication{
				IqSamples:   raw,
				SampleCount: int64(len(rec.IQ) / 2),
				Timestamp:   &ts,
				Sfn:         &sfn,
				Slot:        &slot,
			},
		},
	}
	out, err := ind.MarshalAPER()
	if err != nil {
		f.Log.Errorf("[e3] aerial indication encode: %v", err)
		return nil, false
	}
	return out, true
}

// HandleControl accepts the AERIAL-SM xApp ConfigControl (controlID 0).
func (f *AerialFunction) HandleControl(controlID int64, actionData []byte) error {
	if controlID != 0 {
		return fmt.Errorf("aerial-l1 has no dApp control %d", controlID)
	}
	var c sm.AerialConfigControl
	if err := c.UnmarshalAPER(actionData); err != nil {
		return fmt.Errorf("aerial config decode: %w", err)
	}
	if c.Enable != nil {
		f.Provider.SetEnabled(*c.Enable)
		f.Log.Infof("[e3] aerial capture enabled=%v", *c.Enable)
	}
	if c.SamplingRatio != nil {
		if err := f.Provider.SetSamplingRatio(int(*c.SamplingRatio)); err != nil {
			return fmt.Errorf("aerial sampling ratio: %w", err)
		}
		f.Log.Infof("[e3] aerial sampling ratio=%d", *c.SamplingRatio)
	}
	return nil
}
