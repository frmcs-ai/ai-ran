// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package a1

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// readProtectedTokenFile reads a deployment-owned bearer credential without
// accepting symlinks, non-regular files, replacement races, weak platform
// permissions, or an empty value.
func readProtectedTokenFile(pathName, field string) (string, error) {
	pathInfo, err := os.Lstat(pathName)
	if err != nil {
		return "", fmt.Errorf("read %s %s: %w", field, pathName, err)
	}
	if !pathInfo.Mode().IsRegular() {
		return "", fmt.Errorf("%s %s must be a regular file", field, pathName)
	}
	file, err := os.Open(pathName)
	if err != nil {
		return "", fmt.Errorf("read %s %s: %w", field, pathName, err)
	}
	defer file.Close()
	openInfo, err := file.Stat()
	if err != nil {
		return "", fmt.Errorf("read %s %s: %w", field, pathName, err)
	}
	if !openInfo.Mode().IsRegular() || !os.SameFile(pathInfo, openInfo) {
		return "", fmt.Errorf("%s %s changed while it was being opened", field, pathName)
	}
	if err := validateProtectedFile(pathName, openInfo); err != nil {
		return "", fmt.Errorf("%s %s: %w", field, pathName, err)
	}
	raw, err := io.ReadAll(file)
	if err != nil {
		return "", fmt.Errorf("read %s %s: %w", field, pathName, err)
	}
	value := strings.TrimSpace(string(raw))
	if value == "" {
		return "", fmt.Errorf("%s %s is empty", field, pathName)
	}
	return value, nil
}
