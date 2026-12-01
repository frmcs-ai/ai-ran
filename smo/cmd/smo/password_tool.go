// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/mmt/mmt-studio-gnb/smo/internal/auth"
)

const maxPasswordBytes = 4096

// runPasswordTool implements the non-networked credential provisioning mode
// used by deployment launchers. The plaintext is read only from stdin so it is
// never exposed through the process argument list.
func runPasswordTool(args []string, stdin io.Reader, stdout io.Writer) (bool, error) {
	if len(args) == 0 || args[0] != "hash-password" {
		return false, nil
	}
	if len(args) != 1 {
		return true, errors.New("usage: smo hash-password < password-file")
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, maxPasswordBytes+1))
	if err != nil {
		return true, fmt.Errorf("read stdin: %w", err)
	}
	if len(raw) > maxPasswordBytes {
		return true, fmt.Errorf("password exceeds %d bytes", maxPasswordBytes)
	}
	raw = bytes.TrimSuffix(raw, []byte("\n"))
	raw = bytes.TrimSuffix(raw, []byte("\r"))
	if len(raw) == 0 {
		return true, errors.New("password is empty")
	}
	if bytes.ContainsAny(raw, "\r\n") {
		return true, errors.New("password must be a single line")
	}
	hash, err := auth.HashPassword(string(raw))
	if err != nil {
		return true, err
	}
	_, err = fmt.Fprintln(stdout, hash)
	return true, err
}
