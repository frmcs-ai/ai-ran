// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package up

import (
	"sync/atomic"

	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/pdcp"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/sdap"
)

type logBinding struct{ logger logpkg.Logger }

var cRuntimeLog atomic.Value

func init() { cRuntimeLog.Store(logBinding{logger: logpkg.Discard()}) }

// SetLogger binds the shared CU-UP logger used by the Go/C runtime bridge.
// Call it before Init. Passing nil explicitly disables bridge records. The C
// datapath never supplies subscriber identities or payload bytes to this sink.
func SetLogger(log logpkg.Logger) {
	if log == nil {
		log = logpkg.Discard()
	}
	cRuntimeLog.Store(logBinding{logger: logpkg.Module(log, "cuup.runtime")})
	pdcp.SetLogger(log)
	sdap.SetLogger(log)
}

func runtimeLogger() logpkg.Logger {
	return cRuntimeLog.Load().(logBinding).logger
}
