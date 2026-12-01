// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package softwarelifecycle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"time"
)

const stateSchema = "mmt.software-release-state/v1"

type persistedExecution struct {
	Request          DispatchRequest      `json:"request"`
	Status           ExecutorStatus       `json:"status"`
	TargetRefs       map[string]string    `json:"targetRefs"`
	CompletedTargets []string             `json:"completedTargets"`
	Snapshots        []ComponentSnapshot  `json:"snapshots"`
	Installed        []InstalledComponent `json:"installed"`
	Control          string               `json:"control,omitempty"`
	PausedState      string               `json:"pausedState,omitempty"`
}

type stateDocument struct {
	SchemaVersion string                           `json:"schemaVersion"`
	Executions    map[string]persistedExecution    `json:"executions"`
	Inventory     map[string]SoftwareInventoryItem `json:"inventory"`
}

type Store struct {
	mu       sync.Mutex
	filePath string
	state    stateDocument
}

func OpenStore(filePath string) (*Store, error) {
	if !filepath.IsAbs(filePath) {
		return nil, errors.New("release state file must be absolute")
	}
	directory := filepath.Dir(filePath)
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("release state parent must be an existing non-symbolic-link directory")
	}
	store := &Store{filePath: filepath.Clean(filePath), state: stateDocument{SchemaVersion: stateSchema, Executions: map[string]persistedExecution{}, Inventory: map[string]SoftwareInventoryItem{}}}
	fileInfo, statErr := os.Lstat(store.filePath)
	if statErr == nil && (!fileInfo.Mode().IsRegular() || fileInfo.Mode()&os.ModeSymlink != 0 || fileInfo.Mode().Perm()&0o077 != 0) {
		return nil, errors.New("release state must be a regular non-symbolic-link file")
	}
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return nil, statErr
	}
	body, err := os.ReadFile(store.filePath)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&store.state); err != nil {
		return nil, err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("release state contains trailing JSON")
	}
	if store.state.SchemaVersion != stateSchema || store.state.Executions == nil || store.state.Inventory == nil {
		return nil, errors.New("release state schema is incomplete or unsupported")
	}
	return store, nil
}

func (s *Store) Create(request DispatchRequest) (persistedExecution, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.state.Executions[request.ExecutionID]; ok {
		if !requestsEqual(existing.Request, request) {
			return persistedExecution{}, true, errors.New("idempotency key is already bound to another request")
		}
		return cloneExecution(existing), true, nil
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	record := persistedExecution{Request: request, Status: ExecutorStatus{SchemaVersion: ExecutionSchema, ExternalRef: request.ExecutionID, State: "VALIDATING", Events: []ExecutionEvent{{At: now, State: "VALIDATING", Message: "accepted immutable release request"}}}, TargetRefs: map[string]string{}, CompletedTargets: []string{}, Snapshots: []ComponentSnapshot{}, Installed: []InstalledComponent{}}
	s.state.Executions[request.ExecutionID] = record
	if err := s.persistLocked(); err != nil {
		delete(s.state.Executions, request.ExecutionID)
		return persistedExecution{}, false, err
	}
	return cloneExecution(record), false, nil
}

func (s *Store) Execution(id string) (persistedExecution, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.state.Executions[id]
	return cloneExecution(value), ok
}

func (s *Store) Update(id string, mutate func(*persistedExecution) error) (persistedExecution, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.state.Executions[id]
	if !ok {
		return persistedExecution{}, os.ErrNotExist
	}
	previous := cloneExecution(value)
	if err := mutate(&value); err != nil {
		return persistedExecution{}, err
	}
	s.state.Executions[id] = value
	if err := s.persistLocked(); err != nil {
		s.state.Executions[id] = previous
		return persistedExecution{}, err
	}
	return cloneExecution(value), nil
}

func (s *Store) Executions() []persistedExecution {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]persistedExecution, 0, len(s.state.Executions))
	for _, item := range s.state.Executions {
		out = append(out, cloneExecution(item))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Status.Events[0].At < out[j].Status.Events[0].At })
	return out
}

func (s *Store) PutInventory(item SoftwareInventoryItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous, existed := s.state.Inventory[item.ID]
	s.state.Inventory[item.ID] = item
	if err := s.persistLocked(); err != nil {
		if existed {
			s.state.Inventory[item.ID] = previous
		} else {
			delete(s.state.Inventory, item.ID)
		}
		return err
	}
	return nil
}

func (s *Store) Inventory() []SoftwareInventoryItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SoftwareInventoryItem, 0, len(s.state.Inventory))
	for _, item := range s.state.Inventory {
		copy := item
		copy.Components = append([]InstalledComponent(nil), item.Components...)
		out = append(out, copy)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Store) persistLocked() error {
	body, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	directory := filepath.Dir(s.filePath)
	temporary, err := os.CreateTemp(directory, ".software-release-state-*")
	if err != nil {
		return err
	}
	name := temporary.Name()
	defer os.Remove(name)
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
	if err := os.Rename(name, s.filePath); err != nil {
		return err
	}
	dir, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil && !(runtime.GOOS == "windows" && errors.Is(err, os.ErrPermission)) {
		return fmt.Errorf("sync release state directory: %w", err)
	}
	return nil
}

func requestsEqual(left, right DispatchRequest) bool {
	a, _ := json.Marshal(left)
	b, _ := json.Marshal(right)
	return bytes.Equal(a, b)
}

func cloneExecution(value persistedExecution) persistedExecution {
	raw, _ := json.Marshal(value)
	var out persistedExecution
	_ = json.Unmarshal(raw, &out)
	return out
}

func appendEvent(record *persistedExecution, state, target, message string) {
	record.Status.State = state
	record.Status.Events = append(record.Status.Events, ExecutionEvent{At: time.Now().UTC().Format(time.RFC3339Nano), State: state, Target: target, Message: message})
}
