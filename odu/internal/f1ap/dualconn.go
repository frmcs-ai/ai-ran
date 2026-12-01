// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Ph 66 — E2SM-RC Style-5 (Dual Connectivity) landing surface: the
// RIC's SCG binding is recorded on the UE context so admission,
// dashboards and per-UE KPM see the DC association.
package f1ap

import "fmt"

// BindSecondaryCellGroup records the RIC-commanded SCG binding for a
// UE (E2SM-RC Style-5). scgID 0 clears the binding.
func (m *Manager) BindSecondaryCellGroup(duUEID UEID, scgID uint32) error {
	ctx := m.ues.Get(duUEID)
	if ctx == nil {
		return fmt.Errorf("f1ap: BindSecondaryCellGroup unknown DU UE %d", duUEID)
	}
	ctx.SCGID = scgID
	m.log.Infof("[f1ap] DC binding ue=%d scg=%d", duUEID, scgID)
	return nil
}
