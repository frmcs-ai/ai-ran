// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build !aerial

package accel

import "fmt"

// newAerial on a non-aerial build: the cuPHY Data Lake consumer is
// compiled out; select the "cpu" provider or rebuild with -tags aerial
// on a GPU host.
func newAerial(Config) (Provider, error) {
	return nil, fmt.Errorf("accel: aerial provider requires build tag \"aerial\" (cuPHY host)")
}
