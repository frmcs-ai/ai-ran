// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sctp

import "fmt"

// EndpointObservation is a snapshot of an established socket, not a configured
// candidate address. Empty endpoints mean no live socket was observed. Protocol
// logs must never identify every configured alternate as the active recipient.
type EndpointObservation struct {
	Local  string
	Remote string
}

func (o EndpointObservation) String() string {
	if o.Local == "" && o.Remote == "" {
		return "socket=unavailable"
	}
	return fmt.Sprintf("local=%q remote=%q", o.Local, o.Remote)
}

func (c *Client) Endpoints() EndpointObservation {
	if c == nil {
		return EndpointObservation{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil || !c.IsUp() {
		return EndpointObservation{}
	}
	return c.endpoints
}

func (s *Server) Endpoints(id AssocID) EndpointObservation {
	if s == nil {
		return EndpointObservation{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if a := s.assocs[id]; a != nil {
		return a.endpoints
	}
	return EndpointObservation{}
}
