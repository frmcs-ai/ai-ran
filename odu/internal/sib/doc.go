// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package sib builds the cell's system information from configuration
// using the generated RRC codec (TS 38.331): SIB1 and the other-SI
// messages it schedules. The captured reference SIB1 serves as the
// codec's byte-exactness oracle (oracle_test.go).
package sib
