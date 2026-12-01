// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Durable records live under the state directory, one JSON file per
// resource: <state>/<collection>/<id>.json. Identifiers this O-Cloud
// allocates are 32 lower-case hex characters.
var allocatedIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

func randomID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

type store struct{ root string }

func (s store) dir(collection string) string {
	return filepath.Join(s.root, collection)
}

func (s store) path(collection, id string) string {
	return filepath.Join(s.root, collection, id+".json")
}

func (s store) write(collection, id string, value any) error {
	if !allocatedIDPattern.MatchString(id) && !idPattern.MatchString(id) {
		return fmt.Errorf("%s: %q is not a storable identifier", collection, id)
	}
	if err := ensureStateDirectory(s.root); err != nil {
		return err
	}
	dir := s.dir(collection)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(dir, s.path(collection, id), append(body, '\n'))
}

// read decodes one record; a missing record is os.ErrNotExist.
func (s store) read(collection, id string, out any) error {
	if !allocatedIDPattern.MatchString(id) && !idPattern.MatchString(id) {
		return os.ErrNotExist
	}
	body, err := os.ReadFile(s.path(collection, id))
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return fmt.Errorf("%s %s: %w", collection, id, err)
	}
	if err := requireEOF(decoder); err != nil {
		return fmt.Errorf("%s %s: %w", collection, id, err)
	}
	return nil
}

// ids lists the record identifiers of a collection, sorted.
func (s store) ids(collection string) ([]string, error) {
	entries, err := os.ReadDir(s.dir(collection))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, entry := range entries {
		name := strings.TrimSuffix(entry.Name(), ".json")
		if entry.IsDir() || name == entry.Name() {
			continue
		}
		if !allocatedIDPattern.MatchString(name) && !idPattern.MatchString(name) {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

func (s store) delete(collection, id string) error {
	if !allocatedIDPattern.MatchString(id) && !idPattern.MatchString(id) {
		return os.ErrNotExist
	}
	return os.Remove(s.path(collection, id))
}

func (s store) exists(collection, id string) bool {
	if !allocatedIDPattern.MatchString(id) && !idPattern.MatchString(id) {
		return false
	}
	info, err := os.Lstat(s.path(collection, id))
	return err == nil && info.Mode().IsRegular()
}

func ensureStateDirectory(directory string) error {
	if !filepath.IsAbs(directory) {
		return errors.New("state directory must be absolute")
	}
	info, err := os.Lstat(directory)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return err
		}
		info, err = os.Lstat(directory)
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("state directory must be a non-symbolic-link directory")
	}
	return nil
}

func atomicWriteFile(directory, destination string, body []byte) error {
	temporary, err := os.CreateTemp(directory, ".o2dm-*")
	if err != nil {
		return err
	}
	temporaryName := temporary.Name()
	remove := true
	defer func() {
		if remove {
			_ = os.Remove(temporaryName)
		}
	}()
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(body); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryName, destination); err != nil {
		return err
	}
	remove = false
	return nil
}

func regularFileExists(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0
}
