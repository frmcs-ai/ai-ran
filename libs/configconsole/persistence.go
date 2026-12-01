// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package configconsole

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func (m *Manager) loadHistory() error {
	entries, err := os.ReadDir(m.policy.HistoryDir)
	if err != nil {
		return fmt.Errorf("local config console: read history: %w", err)
	}
	names := make([]string, 0)
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		path := filepath.Join(m.policy.HistoryDir, name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
			return fmt.Errorf("local config console: history %s must be an owner-only regular non-symlink file", name)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("local config console: read history %s: %w", name, err)
		}
		var record HistoryRecord
		if err := json.Unmarshal(raw, &record); err != nil {
			return fmt.Errorf("local config console: parse history %s: %w", name, err)
		}
		if record.Revision == 0 || record.DesiredDigest == "" || record.ConfigVersion == "" {
			return fmt.Errorf("local config console: history %s is incomplete", name)
		}
		if record.Status == "staged" {
			if digestMap(m.desired) == record.DesiredDigest {
				record.Status = "committed"
				record.Error = ""
			} else {
				record.Status = "failed"
				record.Error = "recovered incomplete transaction: active desired config does not match staged digest"
			}
			if err := writeJSONAtomic(path, record, privateStateFileMode); err != nil {
				return fmt.Errorf("local config console: reconcile history %s: %w", name, err)
			}
		}
		if record.Revision > m.revision {
			m.revision = record.Revision
		}
		m.history = append(m.history, record)
	}
	return nil
}

func (m *Manager) persistCommit(record *HistoryRecord, configYAML []byte) error {
	base := fmt.Sprintf("%020d", record.Revision)
	versionName := base + ".yaml"
	versionPath := filepath.Join(m.policy.HistoryDir, versionName)
	recordPath := filepath.Join(m.policy.HistoryDir, base+".json")
	record.ConfigVersion = versionName

	if err := writeAtomic(versionPath, configYAML, privateStateFileMode); err != nil {
		return fmt.Errorf("write versioned desired config: %w", err)
	}
	if err := writeJSONAtomic(recordPath, *record, privateStateFileMode); err != nil {
		return fmt.Errorf("write staged transaction journal: %w", err)
	}
	info, err := os.Stat(m.configPath)
	if err != nil {
		record.Status = "failed"
		record.Error = err.Error()
		_ = writeJSONAtomic(recordPath, *record, privateStateFileMode)
		return fmt.Errorf("stat desired config: %w", err)
	}
	if err := writeAtomic(m.configPath, configYAML, info.Mode().Perm()); err != nil {
		record.Status = "failed"
		record.Error = err.Error()
		_ = writeJSONAtomic(recordPath, *record, privateStateFileMode)
		return fmt.Errorf("activate desired config: %w", err)
	}
	record.Status = "committed"
	record.Error = ""
	if err := writeJSONAtomic(recordPath, *record, privateStateFileMode); err != nil {
		return fmt.Errorf("finalize transaction journal: %w", err)
	}
	return nil
}

func writeJSONAtomic(path string, value any, mode os.FileMode) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeAtomic(path, raw, mode)
}

func writeAtomic(path string, raw []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".mmt-config-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	ok := false
	defer func() {
		_ = tmp.Close()
		if !ok {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	ok = true
	return nil
}
