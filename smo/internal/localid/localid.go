// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package localid validates identifiers that become local filesystem path
// elements. The contract intentionally matches topology component IDs while
// rejecting the two special directory entries. Invalid values are rejected;
// they are never cleaned, rewritten, or replaced with fallback names.
package localid

import (
	"errors"
	"fmt"
	"regexp"
)

var pattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Validate requires one canonical local identifier. A valid identifier is a
// non-empty sequence of ASCII letters, digits, dots, underscores, or hyphens,
// except for the special directory names "." and "..".
func Validate(value string) error {
	if value == "" {
		return errors.New("local identifier must be non-empty")
	}
	if value == "." || value == ".." {
		return fmt.Errorf("local identifier %q is a reserved directory name", value)
	}
	if !pattern.MatchString(value) {
		return errors.New("local identifier must contain only letters, digits, dot, underscore, or hyphen")
	}
	return nil
}

// Valid reports whether value satisfies Validate.
func Valid(value string) bool {
	return Validate(value) == nil
}
