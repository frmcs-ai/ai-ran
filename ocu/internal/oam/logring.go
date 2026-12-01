// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"

type LogEntry = logpkg.Entry
type LogRing = logpkg.Ring

func NewLogRing(capacity int) (*LogRing, error) { return logpkg.NewRing(capacity) }
