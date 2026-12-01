// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"bufio"
	"errors"
	"strings"
	"testing"
)

func TestReadFrameHonorsConfiguredMaximum(t *testing.T) {
	t.Run("payload_at_limit", func(t *testing.T) {
		got, err := readFrame(bufio.NewReader(strings.NewReader("1234"+eomMarker)), 4)
		if err != nil {
			t.Fatalf("readFrame: %v", err)
		}
		if string(got) != "1234" {
			t.Fatalf("payload = %q, want 1234", got)
		}
	})

	t.Run("payload_over_limit", func(t *testing.T) {
		_, err := readFrame(bufio.NewReader(strings.NewReader("12345"+eomMarker)), 4)
		if !errors.Is(err, ErrFrameTooLarge) {
			t.Fatalf("error = %v, want ErrFrameTooLarge", err)
		}
	})

	t.Run("unterminated_input_is_bounded", func(t *testing.T) {
		_, err := readFrame(bufio.NewReader(strings.NewReader("12345678901")), 4)
		if !errors.Is(err, ErrFrameTooLarge) {
			t.Fatalf("error = %v, want ErrFrameTooLarge", err)
		}
	})

	t.Run("zero_limit_is_rejected", func(t *testing.T) {
		_, err := readFrame(bufio.NewReader(strings.NewReader(eomMarker)), 0)
		if !errors.Is(err, errInvalidFrameMax) {
			t.Fatalf("error = %v, want errInvalidFrameMax", err)
		}
	})
}
