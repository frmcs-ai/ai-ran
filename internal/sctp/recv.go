// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sctp

import (
	"errors"
	"fmt"

	sctplib "github.com/ishidawataru/sctp"
)

var errMessageTooLarge = errors.New("sctp: inbound message exceeds configured limit")

type fragmentReader func([]byte) (n int, info *sctplib.SndRcvInfo, endOfRecord bool, err error)

// readMessage preserves SCTP's message boundary. A message may arrive through
// partial delivery in more than one recvmsg call; only MSG_EOR completes it.
func readMessage(read fragmentReader, fragmentBytes, maxMessageBytes int) ([]byte, *sctplib.SndRcvInfo, error) {
	if fragmentBytes <= 0 || maxMessageBytes < fragmentBytes {
		return nil, nil, fmt.Errorf("sctp: invalid receive limits fragment=%d max=%d", fragmentBytes, maxMessageBytes)
	}

	payload := make([]byte, 0, fragmentBytes)
	var first *sctplib.SndRcvInfo
	for {
		remaining := maxMessageBytes - len(payload)
		if remaining == 0 {
			return nil, nil, fmt.Errorf("%w: limit=%d", errMessageTooLarge, maxMessageBytes)
		}
		readBytes := fragmentBytes
		if readBytes > remaining {
			readBytes = remaining
		}
		buf := make([]byte, readBytes)
		n, info, end, err := read(buf)
		if err != nil {
			return nil, nil, err
		}
		if n < 0 || n > len(buf) {
			return nil, nil, fmt.Errorf("sctp: recvmsg returned invalid length %d for buffer %d", n, len(buf))
		}
		if first == nil && info != nil {
			copyInfo := *info
			first = &copyInfo
		} else if first != nil && info != nil &&
			(info.Stream != first.Stream || (info.PPID != 0 && first.PPID != 0 && info.PPID != first.PPID)) {
			return nil, nil, fmt.Errorf("sctp: partial-delivery metadata changed stream/PPID before MSG_EOR")
		}
		payload = append(payload, buf[:n]...)
		if end {
			return payload, first, nil
		}
		if n == 0 {
			return nil, nil, errors.New("sctp: zero-length fragment without MSG_EOR")
		}
	}
}
