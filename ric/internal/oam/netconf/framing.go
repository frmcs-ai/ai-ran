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

// readFrame reads one NETCONF 1.0 frame from r. Returns the frame
// contents (without the marker) or io.EOF.
func readFrame(r *bufio.Reader) ([]byte, error) {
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
			return out[:len(out)-len(eomMarker)], nil
		}
	}
}

// writeFrame writes one frame + the 1.0 end-of-message marker.
func writeFrame(w io.Writer, payload []byte) error {
	if _, err := w.Write(payload); err != nil {
		return err
	}
	_, err := w.Write([]byte(eomMarker))
	return err
}
