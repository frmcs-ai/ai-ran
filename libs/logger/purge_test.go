// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package logger

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func findFile(t *testing.T, s *FileSink, name string) StoredLog {
	t.Helper()
	for _, f := range filePage(t, s).Files {
		if f.Name == name {
			return f
		}
	}
	t.Fatalf("%s not listed", name)
	return StoredLog{}
}

func TestPurgeRemovesClosedFilesAndRecoveryReceipts(t *testing.T) {
	s := storageSink(t)
	s.Write([]byte("first evidence\n"))
	archive, err := s.ArchiveCurrent(filePage(t, s).Active.Version)
	if err != nil {
		t.Fatal(err)
	}
	archived := findFile(t, s, archive)
	if archived.Kind != KindArchive || filePage(t, s).Active.Kind != KindActive {
		t.Fatalf("kinds: %+v / %+v", archived, filePage(t, s).Active)
	}

	// Delete keeps the file, listed as recoverable; purge of the receipt
	// removes content, receipt record and directory.
	receipt, err := s.DeleteLog(archived.Name, archived.Version)
	if err != nil {
		t.Fatal(err)
	}
	recovery := findFile(t, s, "deleted/"+filepath.Base(receipt))
	if recovery.Kind != KindRecovery || recovery.Bytes != 15 {
		t.Fatalf("recovery entry = %+v", recovery)
	}
	if _, err = s.DeleteLog(recovery.Name, recovery.Version); err == nil {
		t.Fatal("recovery entry accepted for a second delete")
	}
	if _, err = s.PurgeLog(recovery.Name, "stale"); err == nil {
		t.Fatal("stale version accepted for purge")
	}
	result, err := s.PurgeLog(recovery.Name, recovery.Version)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result, "purged "+recovery.Name+" (15 bytes, recovery)") {
		t.Fatalf("purge result = %q", result)
	}
	if _, err = os.Stat(receipt); !os.IsNotExist(err) {
		t.Fatalf("receipt directory survives purge: %v", err)
	}
	for _, f := range filePage(t, s).Files {
		if f.Name == recovery.Name {
			t.Fatal("purged receipt still listed")
		}
	}
	if _, err = s.PurgeLog(recovery.Name, recovery.Version); err == nil {
		t.Fatal("replayed purge accepted")
	}

	// A closed archive purges directly.
	s.Write([]byte("second\n"))
	archive, err = s.ArchiveCurrent(filePage(t, s).Active.Version)
	if err != nil {
		t.Fatal(err)
	}
	closed := findFile(t, s, archive)
	if _, err = s.PurgeLog(closed.Name, closed.Version); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(s.Path()+".storage", filepath.Base(archive))); !os.IsNotExist(err) {
		t.Fatalf("archive survives purge: %v", err)
	}

	// The active file is never a candidate, by either name form.
	active := filePage(t, s).Active
	if _, err = s.PurgeLog(active.Name, active.Version); err == nil {
		t.Fatal("active file accepted for purge")
	}
	if _, err = s.PurgeLog("../"+active.Name, active.Version); err == nil {
		t.Fatal("traversal accepted for purge")
	}
	s.Write([]byte("still writing\n"))
	data, _ := os.ReadFile(s.Path())
	if !strings.Contains(string(data), "still writing") {
		t.Fatal("writer stopped")
	}
}
