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

// userDB is a small password store backed by an explicitly supplied
// username:bcrypt-hash file. Requiring a secret file and rejecting
// plaintext credentials is local deployment security policy.
type userDB struct {
	mu    sync.RWMutex
	creds map[string]string // username -> bcrypt hash
}

func loadUsers(path string) (*userDB, error) {
	db := &userDB{creds: map[string]string{}}
	if path == "" {
		return nil, errors.New("users file path is required")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		i := strings.IndexByte(line, ':')
		if i <= 0 || i == len(line)-1 {
			return nil, fmt.Errorf("invalid users file record")
		}
		user, hash := line[:i], line[i+1:]
		if _, err := bcrypt.Cost([]byte(hash)); err != nil {
			return nil, fmt.Errorf("invalid bcrypt hash for user %q: %w", user, err)
		}
		if _, exists := db.creds[user]; exists {
			return nil, fmt.Errorf("duplicate user %q", user)
		}
		db.creds[user] = hash
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(db.creds) == 0 {
		return nil, errors.New("users file contains no credentials")
	}
	return db, nil
}

// Check verifies the supplied password against the configured bcrypt hash.
func (u *userDB) Check(user, pw string) bool {
	u.mu.RLock()
	want, ok := u.creds[user]
	u.mu.RUnlock()
	if !ok {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(want), []byte(pw)) == nil
}

// ErrAuthFailed is exported so callers can match on it via errors.Is.
var ErrAuthFailed = errors.New("netconf: authentication failed")
