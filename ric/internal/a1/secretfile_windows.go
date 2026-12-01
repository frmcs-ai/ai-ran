// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build windows

package a1

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// validateProtectedFile applies the Windows equivalent of owner-only Unix
// permissions. Read access may be granted only to the file owner, the running
// identity, LocalSystem, or the local Administrators group.
func validateProtectedFile(pathName string, _ os.FileInfo) error {
	sd, err := windows.GetNamedSecurityInfo(
		pathName,
		windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION,
	)
	if err != nil {
		return fmt.Errorf("read security descriptor: %w", err)
	}
	if sd == nil || !sd.IsValid() {
		return errors.New("missing or invalid security descriptor")
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		return errors.New("security descriptor has no owner")
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("read DACL: %w", err)
	}
	if dacl == nil {
		return errors.New("security descriptor has no DACL")
	}
	current, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("read process identity: %w", err)
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return fmt.Errorf("create LocalSystem SID: %w", err)
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return fmt.Errorf("create Administrators SID: %w", err)
	}
	if !owner.Equals(current.User.Sid) && !owner.Equals(system) && !owner.Equals(admins) {
		return fmt.Errorf("file owner %s is not the running identity, LocalSystem, or Administrators", owner.String())
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return fmt.Errorf("read DACL entry %d: %w", i, err)
		}
		if ace == nil || ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return fmt.Errorf("unsupported allow DACL entry type %d", ace.Header.AceType)
		}
		const readMask = windows.GENERIC_ALL | windows.GENERIC_READ | windows.FILE_READ_DATA
		if ace.Mask&readMask == 0 {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if sid.Equals(current.User.Sid) || sid.Equals(system) || sid.Equals(admins) {
			continue
		}
		return fmt.Errorf("DACL grants read access to unrelated principal %s", sid.String())
	}
	return nil
}
