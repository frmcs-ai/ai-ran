// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import "github.com/mmt/mmt-studio-gnb/internal/sctp"

// sendTo wraps m.srv.SendTo with a nil-guard so unit tests can
// exercise Class-1 auto-Ack handlers without constructing a real
// sctp.Server. Production calls go through unchanged.
func (m *Manager) sendTo(assoc sctp.AssocID, streamID uint16, payload []byte) error {
	if m.srv == nil {
		return nil
	}
	return m.sendLogged(assoc, streamID, payload)
}
