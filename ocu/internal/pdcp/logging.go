// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package pdcp

import (
	"fmt"
	"sync/atomic"

	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

type pdcpLogBinding struct{ logger logpkg.Logger }

var pdcpLoggerValue atomic.Value

func init() { pdcpLoggerValue.Store(pdcpLogBinding{logger: logpkg.Discard()}) }

// SetLogger binds the shared CU-UP sink. Key bytes and packet payloads are
// never accepted by the logging API.
func SetLogger(log logpkg.Logger) {
	if log == nil {
		log = logpkg.Discard()
	}
	pdcpLoggerValue.Store(pdcpLogBinding{logger: logpkg.Module(log, "pdcp")})
}

func entityLogger[T ~uint8](ueID uint32, rbID uint8, rbType T) logpkg.Logger {
	ctx := logpkg.EventContext{UEID: fmt.Sprintf("cuup-%d", ueID)}
	if rbType == 0 {
		ctx.SRBID = &rbID
	} else if rbType == 1 {
		ctx.DRBID = &rbID
	}
	log, err := logpkg.WithContext(pdcpLoggerValue.Load().(pdcpLogBinding).logger, ctx)
	if err != nil {
		return pdcpLoggerValue.Load().(pdcpLogBinding).logger
	}
	return log
}
