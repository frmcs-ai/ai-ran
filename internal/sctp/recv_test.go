// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sctp

import (
	"errors"
	"strings"
	"testing"

	sctplib "github.com/ishidawataru/sctp"
)

func TestReadMessageUsesEndOfRecordNotFullBufferHeuristic(t *testing.T) {
	fragments := []struct {
		data string
		eor  bool
	}{
		{data: "1234", eor: true},
		{data: "next", eor: true},
	}
	read := func(buf []byte) (int, *sctplib.SndRcvInfo, bool, error) {
		f := fragments[0]
		fragments = fragments[1:]
		return copy(buf, f.data), &sctplib.SndRcvInfo{Stream: 1, PPID: 62}, f.eor, nil
	}
	payload, _, err := readMessage(read, 4, 16)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(payload); got != "1234" {
		t.Fatalf("message=%q, want exact-size first record", got)
	}
	if len(fragments) != 1 {
		t.Fatalf("read consumed %d records, want one", 2-len(fragments))
	}
}

func TestReadMessageReassemblesPartialDelivery(t *testing.T) {
	fragments := []struct {
		data string
		eor  bool
	}{
		{data: "abcd", eor: false},
		{data: "ef", eor: true},
	}
	read := func(buf []byte) (int, *sctplib.SndRcvInfo, bool, error) {
		f := fragments[0]
		fragments = fragments[1:]
		return copy(buf, f.data), &sctplib.SndRcvInfo{Stream: 3, PPID: 62}, f.eor, nil
	}
	payload, info, err := readMessage(read, 4, 16)
	if err != nil {
		t.Fatal(err)
	}
	if string(payload) != "abcdef" || info == nil || info.Stream != 3 || info.PPID != 62 {
		t.Fatalf("payload=%q info=%+v", payload, info)
	}
}

func TestReadMessageFailsClosedAtConfiguredLimit(t *testing.T) {
	read := func(buf []byte) (int, *sctplib.SndRcvInfo, bool, error) {
		return copy(buf, strings.Repeat("x", len(buf))), nil, false, nil
	}
	_, _, err := readMessage(read, 4, 8)
	if !errors.Is(err, errMessageTooLarge) {
		t.Fatalf("error=%v, want %v", err, errMessageTooLarge)
	}
}

func TestReadMessageRejectsMetadataChange(t *testing.T) {
	call := 0
	read := func(buf []byte) (int, *sctplib.SndRcvInfo, bool, error) {
		call++
		return copy(buf, "x"), &sctplib.SndRcvInfo{Stream: uint16(call), PPID: 62}, call == 2, nil
	}
	_, _, err := readMessage(read, 4, 8)
	if err == nil || !strings.Contains(err.Error(), "metadata changed") {
		t.Fatalf("error=%v, want metadata-change rejection", err)
	}
}
