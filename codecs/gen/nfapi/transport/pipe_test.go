// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package transport

import (
	"bytes"
	"context"
	"testing"
	"time"
)

func TestPipeRoundTrip(t *testing.T) {
	a, b := NewPair()
	t.Cleanup(func() { a.Close(); b.Close() })
	want := []byte("hello p5")
	if err := a.Send(want); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := b.Recv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestPipeCloseReturnsErr(t *testing.T) {
	a, _ := NewPair()
	a.Close()
	if err := a.Send([]byte("x")); err == nil {
		t.Error("Send after Close should error")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := a.Recv(ctx); err == nil {
		t.Error("Recv after Close should error")
	}
}
