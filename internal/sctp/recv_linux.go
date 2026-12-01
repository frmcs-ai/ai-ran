// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build linux && !386

package sctp

import (
	"encoding/binary"
	"io"
	"syscall"
	"unsafe"

	sctplib "github.com/ishidawataru/sctp"
)

var errEOF = io.EOF

const sndRcvInfoSize = int(unsafe.Sizeof(sctplib.SndRcvInfo{}))

func parseSndRcvInfo(oob []byte) (*sctplib.SndRcvInfo, error) {
	messages, err := syscall.ParseSocketControlMessage(oob)
	if err != nil {
		return nil, err
	}
	for _, message := range messages {
		if message.Header.Level != syscall.IPPROTO_SCTP || message.Header.Type != sctplib.SCTP_CMSG_SNDRCV {
			continue
		}
		if len(message.Data) < sndRcvInfoSize {
			return nil, syscall.EINVAL
		}
		info := *(*sctplib.SndRcvInfo)(unsafe.Pointer(&message.Data[0]))
		// Linux exposes sinfo_ppid in network byte order.
		info.PPID = binary.BigEndian.Uint32(message.Data[8:12])
		return &info, nil
	}
	return nil, nil
}
