// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package configconsole

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoragePurgeIsAuditedAndPermanent(t *testing.T) {
	m, grant, l, _, _ := storageManager(t)
	l.Infof("evidence")
	if _, err := m.ApplyLogStorage(grant.Token, grant.CSRF, storageRequest(t, m, "archive-current")); err != nil {
		t.Fatal(err)
	}
	s, _ := m.LogStorageSnapshot("", 100)
	var archive string
	req := storageRequest(t, m, "delete-file")
	for _, f := range s.Files.Files {
		if f.Kind == "archive" {
			archive, req.File, req.Version = f.Name, f.Name, f.Version
		}
	}
	if archive == "" {
		t.Fatal("no archive listed")
	}
	result, err := m.ApplyLogStorage(grant.Token, grant.CSRF, req)
	if err != nil {
		t.Fatal(err)
	}
	receipt := result["receipt"].(string)

	// The recovery entry is listed and purgeable; the purge is audited with
	// the description as its receipt and the files are gone.
	s, _ = m.LogStorageSnapshot("", 100)
	req = storageRequest(t, m, "purge-file")
	for _, f := range s.Files.Files {
		if f.Kind == "recovery" {
			req.File, req.Version = f.Name, f.Version
		}
	}
	if req.File == "" {
		t.Fatal("recovery entry not listed after delete")
	}
	result, err = m.ApplyLogStorage(grant.Token, grant.CSRF, req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(result["receipt"].(string), "purged "+req.File) {
		t.Fatalf("purge receipt = %v", result["receipt"])
	}
	if _, err = os.Stat(filepath.Join(receipt, "content.log")); !os.IsNotExist(err) {
		t.Fatalf("content survives purge: %v", err)
	}
	logs, err := m.LogSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	var audited bool
	for _, a := range logs.Audit {
		if a.Mode == "storage-purge-file" && a.Status == "completed" && a.File == req.File {
			audited = true
		}
	}
	if !audited {
		t.Fatalf("purge not audited: %+v", logs.Audit)
	}

	// Replaying the same request is refused: the revision moved and the entry is gone.
	if _, err = m.ApplyLogStorage(grant.Token, grant.CSRF, req); err == nil {
		t.Fatal("replayed purge accepted")
	}
}
