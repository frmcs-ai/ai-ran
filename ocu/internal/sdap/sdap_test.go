// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sdap

import (
	"testing"
)

func TestInitRefusesMissingCUUPCapacityOwner(t *testing.T) {
	Shutdown()
	if err := Init(0, 0); err == nil {
		t.Fatal("SDAP initialized without the CU-UP owning and sizing the UE table")
	}
}
