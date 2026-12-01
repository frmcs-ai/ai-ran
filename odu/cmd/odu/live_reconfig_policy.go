// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import "errors"

const liveSMORadioWriteErrorText = "live SMO cell/MIB/SIB reconfiguration is not atomic; " +
	"restart the O-DU with the updated complete configuration; no state was changed"

// liveSMORadioWriteError is intentionally dependency-free: the runtime policy
// must reject before configuration, C cell, MIB, SIB, scheduler, or P5 state
// can be observed or changed.
func liveSMORadioWriteError() error {
	return errors.New(liveSMORadioWriteErrorText)
}
