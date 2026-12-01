// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestLoadUsersRequiresExplicitBcryptCredentials(t *testing.T) {
	if _, err := loadUsers(""); err == nil {
		t.Fatal("loadUsers accepted an absent users file")
	}
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain.users")
	if err := os.WriteFile(plain, []byte("admin:admin\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadUsers(plain); err == nil {
		t.Fatal("loadUsers accepted a plaintext credential")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	users := filepath.Join(dir, "bcrypt.users")
	if err := os.WriteFile(users, append([]byte("operator:"), append(hash, '\n')...), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := loadUsers(users)
	if err != nil {
		t.Fatalf("loadUsers: %v", err)
	}
	if !db.Check("operator", "test-password") || db.Check("operator", "wrong") {
		t.Fatal("bcrypt credential verification mismatch")
	}
}

func TestNewServerRejectsMissingRuntimePolicyBeforeFileIO(t *testing.T) {
	tests := []Config{
		{},
		{Enable: true},
		{Enable: true, BindAddr: "127.0.0.1:830"},
		{Enable: true, BindAddr: "127.0.0.1:830", HostKey: "missing-key"},
		{Enable: true, BindAddr: "127.0.0.1:830", HostKey: "missing-key", UsersFile: "missing-users"},
		{Enable: true, BindAddr: "127.0.0.1:830", HostKey: "missing-key", UsersFile: "missing-users", AcceptRetryDelay: time.Second},
	}
	for i, cfg := range tests {
		if _, err := NewServer(cfg, NewDatastore(), nil); err == nil {
			t.Errorf("case %d accepted incomplete NETCONF runtime policy", i)
		}
	}
}
