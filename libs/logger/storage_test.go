package logger

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func storageSink(t *testing.T) *FileSink {
	t.Helper()
	sink, err := openFileSink(FileLogConfig{Path: filepath.Join(t.TempDir(), "source.log"), MaxBytes: 1048576, MaxBackups: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sink.Close() })
	return sink
}
func filePage(t *testing.T, s *FileSink) LogFilePage {
	t.Helper()
	page, err := s.LogFiles("", 200)
	if err != nil {
		t.Fatal(err)
	}
	return page
}
func TestArchiveAndDeletePreserveEvidenceAndWriter(t *testing.T) {
	s := storageSink(t)
	s.Write([]byte("old evidence\n"))
	before := filePage(t, s)
	archive, err := s.ArchiveCurrent(before.Active.Version)
	if err != nil {
		t.Fatal(err)
	}
	s.Write([]byte("new evidence\n"))
	active, _ := os.ReadFile(s.Path())
	if string(active) != "new evidence\n" {
		t.Fatal(string(active))
	}
	page := filePage(t, s)
	var closed StoredLog
	for _, f := range page.Files {
		if f.Name == archive {
			closed = f
		}
	}
	if closed.Bytes != 13 {
		t.Fatal(closed)
	}
	receipt, err := s.DeleteLog(closed.Name, closed.Version)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(receipt, "content.log"))
	if err != nil || string(data) != "old evidence\n" {
		t.Fatal(string(data), err)
	}
	if _, err = os.Stat(filepath.Join(receipt, "receipt.json")); err != nil {
		t.Fatal(err)
	}
	// The archive name is gone; the file is listed once more as its recovery
	// receipt, the only form a purge accepts.
	var recovered bool
	for _, f := range filePage(t, s).Files {
		if f.Name == closed.Name {
			t.Fatal("deleted file still listed under its archive name")
		}
		if f.Name == "deleted/"+filepath.Base(receipt) && f.Kind == KindRecovery && f.Bytes == 13 {
			recovered = true
		}
	}
	if !recovered {
		t.Fatal("recovery receipt not listed")
	}
	if _, err = s.DeleteLog(closed.Name, closed.Version); err == nil {
		t.Fatal("replayed deletion accepted")
	}
	s.Write([]byte("still writing\n"))
	data, _ = os.ReadFile(s.Path())
	if !strings.Contains(string(data), "still writing") {
		t.Fatal("writer stopped")
	}
}
func TestStorageRejectsWrongOrStaleFiles(t *testing.T) {
	s := storageSink(t)
	s.Write([]byte("one\n"))
	p := filePage(t, s)
	for _, name := range []string{p.Active.Name, "../other.log", "/tmp/other.log", "archive/../source.log", "source.log.0"} {
		if _, err := s.DeleteLog(name, p.Active.Version); err == nil {
			t.Fatalf("accepted %q", name)
		}
	}
	if _, err := s.ArchiveCurrent("wrong"); err == nil {
		t.Fatal("stale archive accepted")
	}
	archive, err := s.ArchiveCurrent(p.Active.Version)
	if err != nil {
		t.Fatal(err)
	}
	p = filePage(t, s)
	var saved StoredLog
	for _, f := range p.Files {
		if f.Name == archive {
			saved = f
		}
	}
	path := filepath.Join(s.Path()+".storage", strings.TrimPrefix(archive, "archive/"))
	if err := os.WriteFile(path, []byte("externally changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteLog(saved.Name, saved.Version); err == nil {
		t.Fatal("stale version accepted")
	}
	// The sink rejects a non-positive page; the page ceiling is the console's
	// configured file_page_max_entries (docs/log-storage.md).
	if _, err := s.LogFiles("", 0); err == nil {
		t.Fatal("zero page accepted")
	}
}
func TestStorageSerializesRotationAndConcurrentWrites(t *testing.T) {
	s := storageSink(t)
	p := filePage(t, s)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			if _, err := s.Write([]byte(fmt.Sprintf("line-%d\n", i))); err != nil {
				t.Error(err)
			}
		}
	}()
	archive, err := s.ArchiveCurrent(p.Active.Version)
	if err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	old, _ := os.ReadFile(filepath.Join(s.Path()+".storage", strings.TrimPrefix(archive, "archive/")))
	current, _ := os.ReadFile(s.Path())
	all := string(old) + string(current)
	if len(strings.Split(strings.TrimSpace(all), "\n")) != 100 {
		t.Fatal("lost records")
	}
	for i := 0; i < 100; i++ {
		if strings.Count("\n"+all, "\n"+fmt.Sprintf("line-%d\n", i)) != 1 {
			t.Fatalf("record %d missing or duplicated", i)
		}
	}
	s.cfg.MaxBytes = 1
	s.Write([]byte("rotated\n"))
	if _, err = s.ArchiveCurrent(filePageVersion(p)); err == nil {
		t.Fatal("old active generation accepted")
	}
}
func filePageVersion(p LogFilePage) string { return p.Active.Version }
func TestStorageRejectsSymlinksAndOtherOwners(t *testing.T) {
	s := storageSink(t)
	other := filepath.Join(filepath.Dir(s.Path()), "other.log")
	os.WriteFile(other, []byte("not ours"), 0o600)
	if err := os.Symlink(other, s.Path()+".1"); err != nil {
		t.Skip("symlink unavailable", err)
	}
	if _, err := s.LogFiles("", 100); err == nil {
		t.Fatal("symlink listed")
	}
	if _, err := s.DeleteLog("source.log.1", "anything"); err == nil {
		t.Fatal("symlink deletion accepted")
	}
	b, _ := os.ReadFile(other)
	if string(b) != "not ours" {
		t.Fatal("other log touched")
	}
}
func TestClearThroughPreservesNewerEntriesAndMonotonicSequence(t *testing.T) {
	ring, _ := NewRing(2)
	ring.append(Entry{Message: "one"})
	ring.append(Entry{Message: "two"})
	mark := ring.Watermark()
	ring.append(Entry{Message: "three"})
	if n := ring.ClearThrough(mark); n != 1 {
		t.Fatal(n)
	}
	entries := ring.Tail(10, time.Time{})
	if len(entries) != 1 || entries[0].Message != "three" || ring.Stats().Overwrites != 1 {
		t.Fatal(entries, ring.Stats())
	}
	ring.append(Entry{Message: "four"})
	if ring.Tail(1, time.Time{})[0].Sequence != 4 {
		t.Fatal("sequence reset")
	}
}
