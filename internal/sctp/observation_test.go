//go:build linux

// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package sctp

import (
	sctplib "github.com/ishidawataru/sctp"
	"testing"
)

func TestEndpointObservationIsOnlyAnActiveSocketSnapshot(t *testing.T) {
	want := EndpointObservation{Local: "192.0.2.1:1234", Remote: "192.0.2.2:38412"}
	var absent *Client
	if absent.Endpoints() != (EndpointObservation{}) {
		t.Fatal("nil client invented socket")
	}
	c := &Client{endpoints: want, conn: &sctplib.SCTPConn{}}
	if c.Endpoints() != (EndpointObservation{}) {
		t.Fatal("down client leaked previous endpoint")
	}
	c.state.Store(stateUp)
	got := c.Endpoints()
	if got != want {
		t.Fatal(got)
	}
	got.Remote = "changed"
	if c.Endpoints() != want {
		t.Fatal("snapshot mutation changed client")
	}
	s := &Server{assocs: map[AssocID]*serverAssoc{7: {endpoints: want}}}
	if s.Endpoints(7) != want || s.Endpoints(8) != (EndpointObservation{}) {
		t.Fatal("association endpoint mismatch")
	}
	delete(s.assocs, 7)
	if s.Endpoints(7) != (EndpointObservation{}) {
		t.Fatal("dropped association invented endpoint")
	}
}
