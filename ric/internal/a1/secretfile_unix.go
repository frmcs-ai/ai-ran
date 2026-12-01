// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build !windows

package a1

import (
	"fmt"
	"os"
)

func validateProtectedFile(_ string, info os.FileInfo) error {
	permissions := info.Mode().Perm()
	if permissions&0o077 != 0 {
		return fmt.Errorf("permissions %04o expose group or other access; group/other permission bits must be zero", permissions)
	}
	return nil
}
