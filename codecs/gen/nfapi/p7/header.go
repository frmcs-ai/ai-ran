// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package p7

import (
	"github.com/makemytechnology/nfapigen/pkg/runtime"
)

// wrapHeader prepends the 8-byte common header to a body and fills
// MessageLength = len(header) + len(body).
func wrapHeader(phyID, msgID uint16, body []byte) []byte {
	total := uint32(runtime.HeaderLen + len(body))
	h := runtime.Header{PhyID: phyID, MsgID: msgID, MessageLength: total}
	out := make([]byte, 0, int(total))
	out = h.Encode(out)
	out = append(out, body...)
	return out
}

// Split takes a raw P7 message (header + body) and returns the header
// plus the body slice (aliasing src).
func Split(src []byte) (runtime.Header, []byte, error) {
	return runtime.DecodeHeader(src)
}
