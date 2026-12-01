// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package topology

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var (
	// ErrRevisionConflict identifies a stale optimistic-concurrency token.
	ErrRevisionConflict = errors.New("topology: revision conflict")
	// ErrRevisionExhausted prevents the document revision from wrapping.
	ErrRevisionExhausted = errors.New("topology: revision exhausted")
	// ErrGNBNotFound identifies deletion of a gNB that is not in the document.
	ErrGNBNotFound = errors.New("topology: gNB not found")
)

// RevisionConflictError reports both sides of an optimistic-concurrency
// failure while remaining detectable with errors.Is.
type RevisionConflictError struct {
	Expected uint64
	Actual   uint64
}

func (e *RevisionConflictError) Error() string {
	return fmt.Sprintf("%v: expected %d, actual %d", ErrRevisionConflict, e.Expected, e.Actual)
}

func (e *RevisionConflictError) Unwrap() error { return ErrRevisionConflict }

// Store is the process-local transaction boundary for the complete topology
// document. A successful mutation is validated and durably replaced before it
// becomes visible in memory. Store must have a single writer process; Revision
// protects concurrent callers within that process and stale GUI submissions.
type Store struct {
	mu       sync.RWMutex
	filePath string
	document Document
}

// NewStore creates an empty store. Load hydrates it from disk; a missing file
// is a valid cold start.
func NewStore(filePath string) *Store {
	return &Store{filePath: filePath, document: EmptyDocument()}
}

// FilePath returns the configured persistence location.
func (s *Store) FilePath() string { return s.filePath }

// Load strictly decodes and validates the complete persisted document. It
// rejects unknown fields, duplicate JSON object keys, trailing values, and
// invalid graph references. A failed load does not change the current state.
func (s *Store) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(s.filePath) == "" {
		return errors.New("topology: no file path configured")
	}
	body, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.document = EmptyDocument()
			return nil
		}
		return fmt.Errorf("topology: read %s: %w", s.filePath, err)
	}
	document, err := decodeDocument(body)
	if err != nil {
		return fmt.Errorf("topology: parse %s: %w", s.filePath, err)
	}
	if err := document.Validate(); err != nil {
		return fmt.Errorf("topology: validate %s: %w", s.filePath, err)
	}
	canonicalize(&document)
	s.document = cloneDocument(document)
	return nil
}

// Snapshot returns a deep copy suitable for rendering or preflight work.
func (s *Store) Snapshot() Document {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneDocument(s.document)
}

// ApplyGNB atomically replaces a gNB relationship and upserts every supplied
// managed component in a single document revision. Exclusive CU/DU components
// removed from an existing relationship are removed from inventory in the same
// transaction. RIC components remain managed because another gNB may share or
// later reference them. Complete-document validation prevents role changes or
// references from breaking another association.
func (s *Store) ApplyGNB(expectedRevision uint64, gnb GNB, components []Component) (Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.checkRevision(expectedRevision); err != nil {
		return Document{}, err
	}
	if err := validateComponentBatch(components); err != nil {
		return Document{}, err
	}

	next := cloneDocument(s.document)
	removeReplacedExclusiveComponents(&next, gnb)
	for _, component := range components {
		upsertComponent(&next.Components, component)
	}
	upsertGNB(&next.GNBs, gnb)
	if err := advanceAndValidate(&next); err != nil {
		return Document{}, err
	}
	if err := persistDocument(s.filePath, next); err != nil {
		return Document{}, err
	}
	s.document = next
	return cloneDocument(next), nil
}

func removeReplacedExclusiveComponents(document *Document, replacement GNB) {
	var previous *GNB
	for i := range document.GNBs {
		if document.GNBs[i].ID == replacement.ID {
			previous = &document.GNBs[i]
			break
		}
	}
	if previous == nil {
		return
	}

	oldExclusive := make(map[string]struct{}, 1+len(previous.CUUPComponents)+len(previous.DUComponents))
	if previous.CUCPComponent != "" {
		oldExclusive[previous.CUCPComponent] = struct{}{}
	}
	for _, componentID := range previous.CUUPComponents {
		oldExclusive[componentID] = struct{}{}
	}
	for _, componentID := range previous.DUComponents {
		oldExclusive[componentID] = struct{}{}
	}

	retainedByReplacement := make(map[string]struct{}, 1+len(replacement.CUUPComponents)+len(replacement.DUComponents))
	if replacement.CUCPComponent != "" {
		retainedByReplacement[replacement.CUCPComponent] = struct{}{}
	}
	for _, componentID := range replacement.CUUPComponents {
		retainedByReplacement[componentID] = struct{}{}
	}
	for _, componentID := range replacement.DUComponents {
		retainedByReplacement[componentID] = struct{}{}
	}

	retained := document.Components[:0]
	for _, component := range document.Components {
		_, wasExclusive := oldExclusive[component.ID]
		_, remainsReferenced := retainedByReplacement[component.ID]
		if !wasExclusive || remainsReferenced {
			retained = append(retained, component)
		}
	}
	document.Components = retained
}

// DeleteGNB atomically removes one logical relationship and its exclusive
// CU-CP/CU-UP/DU components. RIC components remain in managed inventory because
// their relationships may be shared by other gNBs.
func (s *Store) DeleteGNB(expectedRevision uint64, id string) (Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.checkRevision(expectedRevision); err != nil {
		return Document{}, err
	}
	next := cloneDocument(s.document)
	index := -1
	for i := range next.GNBs {
		if next.GNBs[i].ID == id {
			index = i
			break
		}
	}
	if index < 0 {
		return Document{}, fmt.Errorf("%w: %q", ErrGNBNotFound, id)
	}
	removed := next.GNBs[index]
	next.GNBs = append(next.GNBs[:index], next.GNBs[index+1:]...)
	exclusive := make(map[string]struct{}, 1+len(removed.CUUPComponents)+len(removed.DUComponents))
	if removed.CUCPComponent != "" {
		exclusive[removed.CUCPComponent] = struct{}{}
	}
	for _, componentID := range removed.CUUPComponents {
		exclusive[componentID] = struct{}{}
	}
	for _, componentID := range removed.DUComponents {
		exclusive[componentID] = struct{}{}
	}
	retained := next.Components[:0]
	for _, component := range next.Components {
		if _, remove := exclusive[component.ID]; !remove {
			retained = append(retained, component)
		}
	}
	next.Components = retained
	if err := advanceAndValidate(&next); err != nil {
		return Document{}, err
	}
	if err := persistDocument(s.filePath, next); err != nil {
		return Document{}, err
	}
	s.document = next
	return cloneDocument(next), nil
}

func (s *Store) checkRevision(expected uint64) error {
	if expected != s.document.Revision {
		return &RevisionConflictError{Expected: expected, Actual: s.document.Revision}
	}
	if s.document.Revision == math.MaxUint64 {
		return ErrRevisionExhausted
	}
	return nil
}

func validateComponentBatch(components []Component) error {
	seen := make(map[string]struct{}, len(components))
	for i, component := range components {
		if _, exists := seen[component.ID]; exists {
			return fmt.Errorf("topology: components[%d].id %q is duplicated in mutation", i, component.ID)
		}
		seen[component.ID] = struct{}{}
	}
	return nil
}

func upsertComponent(components *[]Component, component Component) {
	for i := range *components {
		if (*components)[i].ID == component.ID {
			(*components)[i] = component
			return
		}
	}
	*components = append(*components, component)
}

func upsertGNB(gnbs *[]GNB, gnb GNB) {
	for i := range *gnbs {
		if (*gnbs)[i].ID == gnb.ID {
			(*gnbs)[i] = gnb
			return
		}
	}
	*gnbs = append(*gnbs, gnb)
}

func advanceAndValidate(document *Document) error {
	document.SchemaVersion = CurrentSchemaVersion
	document.Revision++
	canonicalize(document)
	if err := document.Validate(); err != nil {
		return fmt.Errorf("topology: mutation rejected: %w", err)
	}
	return nil
}

func persistDocument(filePath string, document Document) error {
	if strings.TrimSpace(filePath) == "" {
		return errors.New("topology: no file path configured")
	}
	body, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return fmt.Errorf("topology: encode: %w", err)
	}
	body = append(body, '\n')

	directory := filepath.Dir(filePath)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("topology: create directory %s: %w", directory, err)
	}
	temporary, err := os.CreateTemp(directory, "."+filepath.Base(filePath)+".tmp-*")
	if err != nil {
		return fmt.Errorf("topology: create temporary file: %w", err)
	}
	temporaryName := temporary.Name()
	removeTemporary := true
	defer func() {
		if removeTemporary {
			_ = os.Remove(temporaryName)
		}
	}()

	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("topology: protect temporary file: %w", err)
	}
	if _, err := temporary.Write(body); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("topology: write temporary file: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("topology: sync temporary file: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("topology: close temporary file: %w", err)
	}
	if err := os.Rename(temporaryName, filePath); err != nil {
		return fmt.Errorf("topology: replace %s: %w", filePath, err)
	}
	removeTemporary = false
	return nil
}

func decodeDocument(body []byte) (Document, error) {
	if err := rejectDuplicateJSONKeys(body); err != nil {
		return Document{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var document Document
	if err := decoder.Decode(&document); err != nil {
		return Document{}, err
	}
	if err := requireJSONEOF(decoder); err != nil {
		return Document{}, err
	}
	return document, nil
}

func rejectDuplicateJSONKeys(body []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := inspectJSONValue(decoder, "$"); err != nil {
		return err
	}
	return requireJSONEOF(decoder)
}

func inspectJSONValue(decoder *json.Decoder, location string) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		seen := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return fmt.Errorf("%s: object key is not a string", location)
			}
			if _, exists := seen[key]; exists {
				return fmt.Errorf("%s: duplicate JSON key %q", location, key)
			}
			seen[key] = struct{}{}
			if err := inspectJSONValue(decoder, location+"."+key); err != nil {
				return err
			}
		}
		end, err := decoder.Token()
		if err != nil {
			return err
		}
		if end != json.Delim('}') {
			return fmt.Errorf("%s: object is not terminated", location)
		}
	case '[':
		for index := 0; decoder.More(); index++ {
			if err := inspectJSONValue(decoder, fmt.Sprintf("%s[%d]", location, index)); err != nil {
				return err
			}
		}
		end, err := decoder.Token()
		if err != nil {
			return err
		}
		if end != json.Delim(']') {
			return fmt.Errorf("%s: array is not terminated", location)
		}
	default:
		return fmt.Errorf("%s: unexpected JSON delimiter %q", location, delimiter)
	}
	return nil
}

func requireJSONEOF(decoder *json.Decoder) error {
	var trailing any
	err := decoder.Decode(&trailing)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errors.New("multiple JSON values are not allowed")
	}
	return err
}
