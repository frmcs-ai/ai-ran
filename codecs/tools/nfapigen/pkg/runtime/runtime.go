// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package runtime — byte-level primitives for SCF 222.10.x nFAPI.
//
// All multi-byte fields are big-endian (§3.1.2).
//
// nFAPI common message header (8 bytes, §3.1.1):
//
//	+----+----+----+----+----+----+----+----+
//	| PhyId   | MsgId   | MessageLength     |
//	+----+----+----+----+----+----+----+----+
//
// P7 slot-timed messages add a 4-byte sub-header (SFN + Slot) after
// the common header. TLV encoding (§3.1.3):
//
//	+----+----+----+----+--------...--------+
//	| Tag     | Len     | Value (Len bytes) |
//	+----+----+----+----+-------------------+
//
// TLV values are zero-padded to a 4-byte alignment boundary; the pad
// bytes are NOT counted in Len.
package runtime

import (
	"encoding/binary"
	"errors"
	"fmt"
)

var (
	ErrShortRead     = errors.New("nfapi: short read")
	ErrBadLength     = errors.New("nfapi: bad length")
	ErrUnknownMsgID  = errors.New("nfapi: unknown message id")
	ErrBadAlignment  = errors.New("nfapi: TLV alignment violation")
	ErrBodyOverflow  = errors.New("nfapi: body exceeds header length")
)

// HeaderLen is the nFAPI common header length in bytes.
const HeaderLen = 8

// P7SubHeaderLen is the slot-timed sub-header length (SFN + Slot).
const P7SubHeaderLen = 4

// Header is the nFAPI common message header.
type Header struct {
	PhyID         uint16
	MsgID         uint16
	MessageLength uint32 // total length including this header
}

// Encode appends the 8-byte header to dst.
func (h Header) Encode(dst []byte) []byte {
	var b [HeaderLen]byte
	binary.BigEndian.PutUint16(b[0:2], h.PhyID)
	binary.BigEndian.PutUint16(b[2:4], h.MsgID)
	binary.BigEndian.PutUint32(b[4:8], h.MessageLength)
	return append(dst, b[:]...)
}

// DecodeHeader reads the common header from src. The remaining body
// slice points into src.
func DecodeHeader(src []byte) (Header, []byte, error) {
	if len(src) < HeaderLen {
		return Header{}, nil, ErrShortRead
	}
	h := Header{
		PhyID:         binary.BigEndian.Uint16(src[0:2]),
		MsgID:         binary.BigEndian.Uint16(src[2:4]),
		MessageLength: binary.BigEndian.Uint32(src[4:8]),
	}
	if uint32(len(src)) < h.MessageLength {
		return Header{}, nil, ErrShortRead
	}
	if h.MessageLength < HeaderLen {
		return Header{}, nil, ErrBadLength
	}
	return h, src[HeaderLen:h.MessageLength], nil
}

// Encoder accumulates bytes in BE wire order.
type Encoder struct{ Buf []byte }

func NewEncoder() *Encoder         { return &Encoder{Buf: make([]byte, 0, 256)} }
func (e *Encoder) Len() int        { return len(e.Buf) }
func (e *Encoder) Bytes() []byte   { return e.Buf }
func (e *Encoder) U8(v uint8)      { e.Buf = append(e.Buf, v) }
func (e *Encoder) U16(v uint16)    {
	e.Buf = binary.BigEndian.AppendUint16(e.Buf, v)
}
func (e *Encoder) U32(v uint32) {
	e.Buf = binary.BigEndian.AppendUint32(e.Buf, v)
}
func (e *Encoder) I8(v int8)        { e.Buf = append(e.Buf, byte(v)) }
func (e *Encoder) I16(v int16)      { e.U16(uint16(v)) }
func (e *Encoder) I32(v int32)      { e.U32(uint32(v)) }
func (e *Encoder) Bytes8(b []byte)  { e.Buf = append(e.Buf, b...) }
func (e *Encoder) PadTo4() {
	for len(e.Buf)%4 != 0 {
		e.Buf = append(e.Buf, 0)
	}
}

// TLV emits Tag + Length + Value with §3.1.3 zero-pad-to-4 alignment.
func (e *Encoder) TLV(tag uint16, value []byte) {
	e.U16(tag)
	if len(value) > 0xFFFF {
		panic(fmt.Sprintf("nfapi: TLV %#x value too long (%d)", tag, len(value)))
	}
	e.U16(uint16(len(value)))
	e.Buf = append(e.Buf, value...)
	e.PadTo4()
}

// Decoder walks a byte stream in BE wire order.
type Decoder struct {
	Buf []byte
	Pos int
}

func NewDecoder(b []byte) *Decoder { return &Decoder{Buf: b} }

func (d *Decoder) Remaining() int { return len(d.Buf) - d.Pos }

func (d *Decoder) U8() (uint8, error) {
	if d.Remaining() < 1 {
		return 0, ErrShortRead
	}
	v := d.Buf[d.Pos]
	d.Pos++
	return v, nil
}
func (d *Decoder) U16() (uint16, error) {
	if d.Remaining() < 2 {
		return 0, ErrShortRead
	}
	v := binary.BigEndian.Uint16(d.Buf[d.Pos:])
	d.Pos += 2
	return v, nil
}
func (d *Decoder) U32() (uint32, error) {
	if d.Remaining() < 4 {
		return 0, ErrShortRead
	}
	v := binary.BigEndian.Uint32(d.Buf[d.Pos:])
	d.Pos += 4
	return v, nil
}
func (d *Decoder) I8() (int8, error)   { v, err := d.U8(); return int8(v), err }
func (d *Decoder) I16() (int16, error) { v, err := d.U16(); return int16(v), err }
func (d *Decoder) I32() (int32, error) { v, err := d.U32(); return int32(v), err }

// Slice returns n bytes without copying; the returned slice aliases
// the decoder's buffer.
func (d *Decoder) Slice(n int) ([]byte, error) {
	if n < 0 || d.Remaining() < n {
		return nil, ErrShortRead
	}
	v := d.Buf[d.Pos : d.Pos+n]
	d.Pos += n
	return v, nil
}

// SkipPadTo4 advances past zero-padding so the next read is 4-byte
// aligned relative to `base`. `base` is typically the position where
// a TLV value started (or 0 when the whole message is aligned).
func (d *Decoder) SkipPadTo4(base int) {
	for (d.Pos-base)%4 != 0 && d.Remaining() > 0 {
		d.Pos++
	}
}

// TLV reads a Tag/Length/Value triple; the value slice aliases Buf.
// Advances past the §3.1.3 4-byte pad.
func (d *Decoder) TLV() (tag uint16, value []byte, err error) {
	start := d.Pos
	tag, err = d.U16()
	if err != nil {
		return 0, nil, err
	}
	l, err := d.U16()
	if err != nil {
		return 0, nil, err
	}
	if d.Remaining() < int(l) {
		return 0, nil, ErrShortRead
	}
	value = d.Buf[d.Pos : d.Pos+int(l)]
	d.Pos += int(l)
	d.SkipPadTo4(start)
	return tag, value, nil
}
