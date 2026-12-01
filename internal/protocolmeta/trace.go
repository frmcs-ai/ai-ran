// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package protocolmeta

import (
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"log/slog"
)

// TraceEnabled avoids extra envelope decoding on disabled hot paths. All
// production loggers implement the gate; test loggers may simply record calls.
func TraceEnabled(log logpkg.Logger) bool {
	if gate, ok := log.(interface{ Enabled(slog.Level) bool }); ok {
		return gate.Enabled(slog.LevelDebug)
	}
	return true
}

// Trace records local queue acceptance separately from socket write and peer
// procedure outcome. A failed send is WARN; per-message success detail is DEBUG.
func Trace(log logpkg.Logger, detail logpkg.MessageContext, sendErr error) {
	if err := detail.Validate(); err != nil {
		log.Errorf("protocol log context rejected: %v", err)
		return
	}
	child := log.With(logpkg.AttrMessageContext, detail)
	if sendErr != nil {
		child.Warnf("%s cause=%v impact=message-not-queued", detail, sendErr)
		return
	}
	child.Debugf("%s", detail)
}
