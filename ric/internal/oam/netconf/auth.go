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

// userDB is loaded only from the configured users_file. Every credential must
// be a bcrypt hash; there is no built-in user, plaintext path, or dev fallback.
// These requirements are local security policy, not an O-RAN O1 compliance claim.
type userDB struct {
	mu    sync.RWMutex
	creds map[string]string // username -> bcrypt hash
}

func loadUsers(path string) (*userDB, error) {
	db := &userDB{creds: map[string]string{}}
	if path == "" {
		return nil, errors.New("netconf: users_file is required")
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
			return nil, errors.New("netconf: malformed users_file entry")
		}
		user, hash := strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:])
		if _, err := bcrypt.Cost([]byte(hash)); err != nil {
			return nil, fmt.Errorf("netconf: user %q does not have a bcrypt hash: %w", user, err)
		}
		db.creds[user] = hash
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(db.creds) == 0 {
		return nil, errors.New("netconf: users_file contains no users")
	}
	return db, nil
}

// Check delegates password verification to bcrypt and never accepts plaintext
// credentials.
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
