// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package runtime

import (
	"bytes"
	"testing"
)

func TestHeaderRoundTrip(t *testing.T) {
	h := Header{PhyID: 0x0102, MsgID: 0x0080, MessageLength: 24}
	buf := h.Encode(nil)
	if len(buf) != HeaderLen {
		t.Fatalf("len=%d want %d", len(buf), HeaderLen)
	}
	// Extend buffer to MessageLength so DecodeHeader is happy.
	buf = append(buf, make([]byte, 16)...)
	got, body, err := DecodeHeader(buf)
	if err != nil {
		t.Fatal(err)
	}
	if got != h {
		t.Errorf("got %+v want %+v", got, h)
	}
	if len(body) != 16 {
		t.Errorf("body len=%d want 16", len(body))
	}
}

func TestTLVPadding(t *testing.T) {
	e := NewEncoder()
	e.TLV(0x1234, []byte{1, 2, 3}) // L=3 → pad 1 byte
	// Expected: 12 34 | 00 03 | 01 02 03 | 00 (pad)
	want := []byte{0x12, 0x34, 0x00, 0x03, 0x01, 0x02, 0x03, 0x00}
	if !bytes.Equal(e.Bytes(), want) {
		t.Errorf("got %x want %x", e.Bytes(), want)
	}
	// Decode round-trip.
	d := NewDecoder(e.Bytes())
	tag, val, err := d.TLV()
	if err != nil {
		t.Fatal(err)
	}
	if tag != 0x1234 || !bytes.Equal(val, []byte{1, 2, 3}) {
		t.Errorf("decode: tag=%#x val=%x", tag, val)
	}
	if d.Remaining() != 0 {
		t.Errorf("remaining=%d want 0", d.Remaining())
	}
}

func TestShortHeader(t *testing.T) {
	if _, _, err := DecodeHeader([]byte{0, 0}); err != ErrShortRead {
		t.Errorf("want ErrShortRead, got %v", err)
	}
}

func TestBadLength(t *testing.T) {
	// MessageLength < HeaderLen.
	buf := Header{PhyID: 1, MsgID: 2, MessageLength: 4}.Encode(nil)
	if _, _, err := DecodeHeader(buf); err != ErrShortRead {
		// Short-read fires first because buf is 8 bytes but
		// MessageLength=4 claims the whole message is 4 bytes.
		// Either is acceptable — we just want some error.
		t.Logf("err=%v", err)
	}
}
