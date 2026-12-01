// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sdap

import (
	"fmt"
	"sync/atomic"

	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

type sdapLogBinding struct{ logger logpkg.Logger }

var sdapLoggerValue atomic.Value

func init() { sdapLoggerValue.Store(sdapLogBinding{logger: logpkg.Discard()}) }

// SetLogger binds the shared CU-UP sink. SDAP payload bytes are never passed
// through this API.
func SetLogger(log logpkg.Logger) {
	if log == nil {
		log = logpkg.Discard()
	}
	sdapLoggerValue.Store(sdapLogBinding{logger: logpkg.Module(log, "sdap")})
}

func sessionLogger(ueID, pduSessionID uint32, drbID uint8) logpkg.Logger {
	ctx := logpkg.EventContext{UEID: fmt.Sprintf("cuup-%d", ueID)}
	if pduSessionID <= 255 {
		session := uint8(pduSessionID)
		ctx.PDUSessionID = &session
	}
	if drbID != 0 {
		ctx.DRBID = &drbID
	}
	base := sdapLoggerValue.Load().(sdapLogBinding).logger
	log, err := logpkg.WithContext(base, ctx)
	if err != nil {
		return base
	}
	return log
}
