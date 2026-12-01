// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// F1AP operational procedures (P1), per 3GPP TS 38.473 v19.3.0
// (specs/3gpp/ran/ts_138473v190300p__F1AP.pdf).
// CU-side handlers for Class-2 notifications the DU emits:
//
//   - §8.3.6  UE Inactivity Notification
//   - §8.3.7  Notify
//   - §8.4.4  RRC Delivery Report          (under §8.4 RRC Message Transfer)
//   - §8.2.7  gNB-DU Status Indication     (under §8.2 Interface Management)
package f1ap

import (
	"fmt"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

// HandleUEInactivityNotification per TS 38.473 §8.3.6. DU
// reports a UE's activity transition (active → inactive). CU
// uses this to drive RRC Inactive transitions.
func (m *Manager) HandleUEInactivityNotification(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.UEInactivityNotification{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode UEInactivityNotification: %w", err)
	}
	m.log.Infof("[f1ap] UEInactivityNotification assoc=%d stream=%d ie_count=%d",
		assoc, streamID, len(pdu.ProtocolIEs))
	return nil
}

// HandleNotify per TS 38.473 §8.3.7. Generic UE-associated
// notification (e.g. PDU session activity change).
func (m *Manager) HandleNotify(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.Notify{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode Notify: %w", err)
	}
	m.log.Infof("[f1ap] Notify assoc=%d stream=%d ie_count=%d",
		assoc, streamID, len(pdu.ProtocolIEs))
	return nil
}

// HandleRRCDeliveryReport per TS 38.473 §8.4.4. DU confirms a
// DL RRC message was delivered to the UE (or reports failure).
// CU uses this to gate state transitions.
func (m *Manager) HandleRRCDeliveryReport(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.RRCDeliveryReport{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode RRCDeliveryReport: %w", err)
	}
	m.log.Infof("[f1ap] RRCDeliveryReport assoc=%d stream=%d ie_count=%d",
		assoc, streamID, len(pdu.ProtocolIEs))
	return nil
}

// HandleGNBDUStatusIndication per TS 38.473 §8.2.7. DU declares
// "overload" or "out of service" without going through a full
// configuration update. CU mirrors into FM / VES.
func (m *Manager) HandleGNBDUStatusIndication(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.GNBDUStatusIndication{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode GNBDUStatusIndication: %w", err)
	}
	m.log.Warnf("[f1ap] GNBDUStatusIndication assoc=%d stream=%d ie_count=%d",
		assoc, streamID, len(pdu.ProtocolIEs))
	return nil
}
