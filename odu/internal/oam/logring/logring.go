// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package logring

import logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"

type Ring = logpkg.Ring

func New(capacity int) (*Ring, error) { return logpkg.NewRing(capacity) }
