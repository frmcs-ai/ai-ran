// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"golang.org/x/crypto/bcrypt"
)

// userDB is the explicitly mounted bcrypt credential store.
type userDB struct {
	mu    sync.RWMutex
	creds map[string][]byte
}

func loadUsers(path string) (*userDB, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, errors.New("users_file path is required")
	}
	db := &userDB{creds: map[string][]byte{}}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		i := strings.IndexByte(line, ':')
		if i <= 0 || i == len(line)-1 {
			return nil, fmt.Errorf("line %d must be username:bcrypt-hash", lineNo)
		}
		user := strings.TrimSpace(line[:i])
		encoded := strings.TrimSpace(line[i+1:])
		if user == "" {
			return nil, fmt.Errorf("line %d has an empty username", lineNo)
		}
		if _, exists := db.creds[user]; exists {
			return nil, fmt.Errorf("line %d duplicates user %q", lineNo, user)
		}
		if _, err := bcrypt.Cost([]byte(encoded)); err != nil {
			return nil, fmt.Errorf("line %d user %q must use a bcrypt hash: %w", lineNo, user, err)
		}
		db.creds[user] = []byte(encoded)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(db.creds) == 0 {
		return nil, errors.New("users_file contains no users")
	}
	return db, nil
}

// Check is constant-time on the password compare to avoid leaking
// length / equality info through timing. We don't yet support bcrypt —
// the production deployment is expected to terminate auth at an
// SSH-aware sidecar (sshd ProxyCommand or stunnel) — but keep the
// plain-equality path for dev.
func (u *userDB) Check(user, pw string) bool {
	u.mu.RLock()
	want, ok := u.creds[user]
	u.mu.RUnlock()
	if !ok {
		return false
	}
	return bcrypt.CompareHashAndPassword(want, []byte(pw)) == nil
}

// generateEphemeralKey produces an RSA-2048 host key — used when no
// HostKey path is configured. PEM is logged at startup so operators
// can compare across restarts (fingerprint stability matters).

// ErrAuthFailed is exported so callers can match on it via errors.Is.
var ErrAuthFailed = errors.New("netconf: authentication failed")
