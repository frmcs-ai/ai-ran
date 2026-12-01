// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package p5

import (
	"github.com/makemytechnology/nfapigen/pkg/runtime"
)

// Param — a decoded P5 TLV.
type Param struct {
	Tag   uint16
	Value []byte
}

// ─── Request / response frames ─────────────────────────────────

// ParamReq has no body parameters — the PNF answers with its
// capabilities via PARAM.rsp.
type ParamReq struct{}

func (m *ParamReq) Encode(phyID uint16) []byte {
	return wrap(phyID, MsgIDParamReq, nil)
}
func (m *ParamReq) Decode(_ []byte) error { return nil }

// ParamRsp carries the PNF's advertised capability TLVs. Params are
// opaque at this layer — the state machine inspects them.
type ParamRsp struct {
	ErrorCode uint8 // 0 = success
	Params    []Param
}

func (m *ParamRsp) Encode(phyID uint16) []byte {
	e := runtime.NewEncoder()
	e.U8(m.ErrorCode)
	e.U8(0); e.U16(0) /* reserved pad to 4B */
	for _, p := range m.Params {
		e.TLV(p.Tag, p.Value)
	}
	return wrap(phyID, MsgIDParamRsp, e.Bytes())
}

func (m *ParamRsp) Decode(body []byte) error {
	d := runtime.NewDecoder(body)
	var err error
	if m.ErrorCode, err = d.U8(); err != nil {
		return err
	}
	if _, err = d.U8(); err != nil {
		return err
	}
	if _, err = d.U16(); err != nil {
		return err
	}
	return decodeParams(d, &m.Params)
}

// ConfigReq carries the VNF's configuration TLVs.
type ConfigReq struct {
	Params []Param
}

func (m *ConfigReq) Encode(phyID uint16) []byte {
	e := runtime.NewEncoder()
	for _, p := range m.Params {
		e.TLV(p.Tag, p.Value)
	}
	return wrap(phyID, MsgIDConfigReq, e.Bytes())
}
func (m *ConfigReq) Decode(body []byte) error {
	return decodeParams(runtime.NewDecoder(body), &m.Params)
}

// ConfigRsp reports per-TLV success or failure.
type ConfigRsp struct {
	ErrorCode uint8
	Params    []Param // echo or error list
}

func (m *ConfigRsp) Encode(phyID uint16) []byte {
	e := runtime.NewEncoder()
	e.U8(m.ErrorCode)
	e.U8(0); e.U16(0)
	for _, p := range m.Params {
		e.TLV(p.Tag, p.Value)
	}
	return wrap(phyID, MsgIDConfigRsp, e.Bytes())
}
func (m *ConfigRsp) Decode(body []byte) error {
	d := runtime.NewDecoder(body)
	var err error
	if m.ErrorCode, err = d.U8(); err != nil {
		return err
	}
	if _, err = d.U8(); err != nil {
		return err
	}
	if _, err = d.U16(); err != nil {
		return err
	}
	return decodeParams(d, &m.Params)
}

// StartReq / StartRsp / StopReq / StopRsp — thin bodies.
type StartReq struct{}

func (m *StartReq) Encode(phyID uint16) []byte  { return wrap(phyID, MsgIDStartReq, nil) }
func (m *StartReq) Decode(_ []byte) error        { return nil }

type StartRsp struct{ ErrorCode uint8 }

func (m *StartRsp) Encode(phyID uint16) []byte {
	body := []byte{m.ErrorCode, 0, 0, 0}
	return wrap(phyID, MsgIDStartRsp, body)
}
func (m *StartRsp) Decode(body []byte) error {
	if len(body) < 1 {
		return runtime.ErrShortRead
	}
	m.ErrorCode = body[0]
	return nil
}

type StopReq struct{}

func (m *StopReq) Encode(phyID uint16) []byte { return wrap(phyID, MsgIDStopReq, nil) }
func (m *StopReq) Decode(_ []byte) error       { return nil }

type StopRsp struct{ ErrorCode uint8 }

func (m *StopRsp) Encode(phyID uint16) []byte {
	body := []byte{m.ErrorCode, 0, 0, 0}
	return wrap(phyID, MsgIDStopRsp, body)
}
func (m *StopRsp) Decode(body []byte) error {
	if len(body) < 1 {
		return runtime.ErrShortRead
	}
	m.ErrorCode = body[0]
	return nil
}

// ErrorInd carries asynchronous error from PNF to VNF.
type ErrorInd struct {
	ErrorCode uint8
	SubCode   uint8
	Params    []Param
}

func (m *ErrorInd) Encode(phyID uint16) []byte {
	e := runtime.NewEncoder()
	e.U8(m.ErrorCode)
	e.U8(m.SubCode)
	e.U16(0)
	for _, p := range m.Params {
		e.TLV(p.Tag, p.Value)
	}
	return wrap(phyID, MsgIDErrorInd, e.Bytes())
}
func (m *ErrorInd) Decode(body []byte) error {
	d := runtime.NewDecoder(body)
	var err error
	if m.ErrorCode, err = d.U8(); err != nil {
		return err
	}
	if m.SubCode, err = d.U8(); err != nil {
		return err
	}
	if _, err = d.U16(); err != nil {
		return err
	}
	return decodeParams(d, &m.Params)
}

// ─── Helpers ───────────────────────────────────────────────────

func wrap(phyID, msgID uint16, body []byte) []byte {
	total := uint32(runtime.HeaderLen + len(body))
	h := runtime.Header{PhyID: phyID, MsgID: msgID, MessageLength: total}
	out := make([]byte, 0, int(total))
	out = h.Encode(out)
	out = append(out, body...)
	return out
}

// Split returns the common header + body slice of a raw P5 frame.
func Split(src []byte) (runtime.Header, []byte, error) {
	return runtime.DecodeHeader(src)
}

func decodeParams(d *runtime.Decoder, out *[]Param) error {
	for d.Remaining() > 0 {
		tag, value, err := d.TLV()
		if err != nil {
			return err
		}
		vcopy := make([]byte, len(value))
		copy(vcopy, value)
		*out = append(*out, Param{Tag: tag, Value: vcopy})
	}
	return nil
}
