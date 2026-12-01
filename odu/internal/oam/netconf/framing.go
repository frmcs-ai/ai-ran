// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

// RFC 6242 §4.1 end-of-message framing (NETCONF 1.0). A frame is
// whatever XML precedes the marker "]]>]]>" on its own position.
// We read until the marker is seen, then strip it.
const eomMarker = "]]>]]>"

var (
	ErrFrameTooLarge   = errors.New("netconf: frame exceeds configured maximum")
	errInvalidFrameMax = errors.New("netconf: maximum frame size must be greater than zero")
)

// readFrame reads one NETCONF 1.0 frame from r, preserving the wire framing
// while applying a configured local denial-of-service bound to its XML payload.
func readFrame(r *bufio.Reader, maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, errInvalidFrameMax
	}
	var buf bytes.Buffer
	for {
		b, err := r.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) && buf.Len() == 0 {
				return nil, io.EOF
			}
			return nil, err
		}
		buf.WriteByte(b)
		if bytes.HasSuffix(buf.Bytes(), []byte(eomMarker)) {
			out := buf.Bytes()
			payload := out[:len(out)-len(eomMarker)]
			if len(payload) > maxBytes {
				return nil, ErrFrameTooLarge
			}
			return payload, nil
		}
		if buf.Len() > maxBytes+len(eomMarker) {
			return nil, ErrFrameTooLarge
		}
	}
}

// writeFrame writes one frame + the 1.0 end-of-message marker.
// Payload + EOM are concatenated into a single buffer and written
// with retry-on-short-write semantics — the underlying SSH channel
// has been observed to return a partial count with a nil error on
// larger replies (~10 KB), and the standard io.Writer contract
// says we must keep writing until all bytes are accepted.
func writeFrame(w io.Writer, payload []byte) error {
	out := make([]byte, 0, len(payload)+len(eomMarker))
	out = append(out, payload...)
	out = append(out, eomMarker...)
	for len(out) > 0 {
		n, err := w.Write(out)
		if err != nil {
			return err
		}
		if n == 0 {
			return errors.New("netconf: writeFrame: zero-byte write with no error")
		}
		out = out[n:]
	}
	return nil
}
