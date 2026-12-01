package configconsole

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoggingPersistenceFailureKeepsPreviousPolicy(t *testing.T) {
	m, g, r := newLoggingManager(t)
	before, _ := os.ReadFile(m.configPath)
	// A journal cannot be atomically replaced by a file when this path is a directory.
	if err := os.Mkdir(filepath.Join(m.policy.HistoryDir, "00000000000000000001.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	req := loggingRequest(t, m, "persist")
	req.Engines["go"].Modules["rrc"] = "DEBUG"
	if err := m.ApplyLogging(g.Token, g.CSRF, req); err == nil {
		t.Fatal("failed persistence acknowledged")
	}
	if r.Policy().Modules["rrc"] != "INFO" {
		t.Fatal("runtime rollback failed")
	}
	after, _ := os.ReadFile(m.configPath)
	if !bytes.Equal(before, after) {
		t.Fatal("failed persist changed config")
	}
}

func TestLoggingExpiryRestoresEvenWithAuditStorageUnavailable(t *testing.T) {
	m, g, r := newLoggingManager(t)
	req := loggingRequest(t, m, "temporary")
	req.Duration = "1s"
	req.Engines["go"].Modules["rrc"] = "DEBUG"
	if err := m.ApplyLogging(g.Token, g.CSRF, req); err != nil {
		t.Fatal(err)
	}
	// Preserve the audit in a sibling directory while making its old path non-directory.
	if err := os.Rename(m.logging.auditDir, m.logging.auditDir+"-retained"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.logging.auditDir, []byte("unavailable"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.expireLogging(1)
	s, err := m.LogSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if r.Policy().Modules["rrc"] != "INFO" || s.LastError == "" || !s.ExpiresAt.IsZero() {
		t.Fatalf("expiry did not restore/report failure: %+v", s)
	}
}

func TestLoggingAuditRetentionAndOldTimerIsolation(t *testing.T) {
	m, g, _ := newLoggingManager(t)
	m.policy.LogControl.AuditRecords = 2
	for i := 0; i < 4; i++ {
		req := loggingRequest(t, m, "temporary")
		if err := m.ApplyLogging(g.Token, g.CSRF, req); err != nil {
			t.Fatal(err)
		}
	}
	m.expireLogging(1)
	s, err := m.LogSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if s.Revision != 4 || len(s.Audit) != 2 || s.ExpiresAt.Before(time.Now()) {
		t.Fatalf("stale timer or retention failure: %+v", s)
	}
}
