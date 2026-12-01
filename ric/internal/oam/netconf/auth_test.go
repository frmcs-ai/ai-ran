// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func writeUsersFixture(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "users")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadUsersRejectsPlaintext(t *testing.T) {
	_, err := loadUsers(writeUsersFixture(t, "operator:password\n"))
	if err == nil || !strings.Contains(err.Error(), "bcrypt") {
		t.Fatalf("expected plaintext rejection, got %v", err)
	}
}

func TestLoadUsersAcceptsBcrypt(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	db, err := loadUsers(writeUsersFixture(t, "operator:"+string(hash)+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !db.Check("operator", "fixture-password") {
		t.Fatal("valid bcrypt credential rejected")
	}
	if db.Check("operator", "wrong") {
		t.Fatal("invalid password accepted")
	}
}

func TestNETCONFConfigRequiresPersistentSecurityMaterial(t *testing.T) {
	err := (Config{Enable: true, BindAddr: "127.0.0.1:830"}).Validate()
	if err == nil || !strings.Contains(err.Error(), "host_key_path") {
		t.Fatalf("expected missing host-key error, got %v", err)
	}
	if _, err := loadHostKey(""); err == nil {
		t.Fatal("empty host-key path must not generate an ephemeral key")
	}
}
