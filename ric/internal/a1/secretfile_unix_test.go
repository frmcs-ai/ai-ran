// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build !windows

package a1

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadProtectedTokenFileRejectsExposedPermissionsAndSymlink(t *testing.T) {
	dir := t.TempDir()
	exposed := filepath.Join(dir, "exposed")
	if err := os.WriteFile(exposed, []byte(testCallbackToken), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readProtectedTokenFile(exposed, "callback_bearer_token_file"); err == nil || !strings.Contains(err.Error(), "permissions") {
		t.Fatalf("expected exposed-permission error, got %v", err)
	}

	protected := filepath.Join(dir, "protected")
	if err := os.WriteFile(protected, []byte(testCallbackToken), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(protected, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readProtectedTokenFile(link, "callback_bearer_token_file"); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("expected symlink error, got %v", err)
	}
}

func TestStartRejectsUnprotectedCallbackBearerToken(t *testing.T) {
	cfg := testServerConfig(t, "127.0.0.1:0")
	if err := os.Chmod(cfg.CallbackBearerTokenFile, 0o644); err != nil {
		t.Fatal(err)
	}
	err := NewServer(cfg, nopLog{}).Start(t.Context())
	if err == nil || !strings.Contains(err.Error(), "permissions") {
		t.Fatalf("expected unprotected callback credential error, got %v", err)
	}
}
