// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package logger

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testFileLog(path string) FileLogConfig {
	return FileLogConfig{Path: path, MaxBytes: 10 * 1024 * 1024, MaxBackups: 2}
}

func TestFileSink_WritesAndAppends(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.log")
	log, sink, err := NewWithFile(Config{
		Service: "smoke",
		Level:   "INFO",
		Format:  "text",
		FileLog: testFileLog(path),
	})
	if err != nil {
		t.Fatal(err)
	}
	if sink == nil {
		t.Fatal("FileSink nil despite Path set")
	}
	defer sink.Close()
	log.Infof("line one")
	log.Warnf("line two")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"line one", "line two"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("file missing %q: %s", want, b)
		}
	}
}

func TestFileSink_Rotation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.log")
	log, sink, err := NewWithFile(Config{
		Service: "rot",
		Level:   "INFO",
		Format:  "text",
		FileLog: FileLogConfig{Path: path, MaxBytes: 200, MaxBackups: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	if sink == nil {
		t.Fatal("FileSink nil")
	}
	defer sink.Close()
	// Each Info line is ~80-100 bytes; 10 lines forces ~3 rotations.
	for i := 0; i < 10; i++ {
		log.Infof("rotation test %d padding-padding-padding", i)
	}
	// Expect: foo.log (current), foo.log.1, foo.log.2 (MaxBackups=2);
	// foo.log.3 should be absent if rotation eviction works.
	for _, suffix := range []string{"", ".1", ".2"} {
		if _, err := os.Stat(path + suffix); err != nil {
			t.Errorf("expected %s to exist: %v", path+suffix, err)
		}
	}
	if _, err := os.Stat(path + ".3"); err == nil {
		t.Errorf("foo.log.3 should have been evicted (MaxBackups=2)")
	}
}

func TestFileSink_Clear(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.log")
	log, sink, err := NewWithFile(Config{Service: "test", Level: "INFO", Format: "text", FileLog: testFileLog(path)})
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()
	log.Infof("before clear")
	if err := sink.Clear(); err != nil {
		t.Fatal(err)
	}
	log.Infof("after clear")
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "before clear") {
		t.Errorf("Clear didn't truncate: %s", b)
	}
	if !strings.Contains(string(b), "after clear") {
		t.Errorf("post-Clear write missing: %s", b)
	}
	if sink.Size() == 0 {
		t.Errorf("Size() returned 0 after a write")
	}
}

func TestFileSink_Path_NilSafe(t *testing.T) {
	var s *FileSink
	if got := s.Path(); got != "" {
		t.Errorf("nil sink Path: %q", got)
	}
	if got := s.Size(); got != 0 {
		t.Errorf("nil sink Size: %d", got)
	}
	if err := s.Close(); err != nil {
		t.Errorf("nil sink Close: %v", err)
	}
	if err := s.Clear(); err == nil {
		t.Errorf("nil sink Clear should error")
	}
}

func TestFileSink_MkdirsParent(t *testing.T) {
	dir := t.TempDir()
	deep := filepath.Join(dir, "a", "b", "c", "test.log")
	_, sink, err := NewWithFile(Config{Service: "test", Level: "INFO", Format: "text", FileLog: testFileLog(deep)})
	if err != nil {
		t.Fatal(err)
	}
	if sink == nil {
		t.Fatal("FileSink nil — mkdir failed")
	}
	defer sink.Close()
	if _, err := os.Stat(deep); err != nil {
		t.Errorf("file not created: %v", err)
	}
}

func TestFileSink_ReadTail(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.log")
	log, sink, err := NewWithFile(Config{Service: "test", Level: "INFO", Format: "text", FileLog: testFileLog(path)})
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()
	for i := 0; i < 50; i++ {
		log.Infof("line-%d", i)
	}
	tail, err := sink.ReadTail(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(tail) != 10 {
		t.Errorf("want 10 tail lines, got %d", len(tail))
	}
	if !strings.Contains(tail[9], "line-49") {
		t.Errorf("last tail entry wrong: %q", tail[9])
	}
}

func TestNewWithFile_NoPath_ReturnsNilSink(t *testing.T) {
	_, sink, err := NewWithFile(Config{Service: "test", Level: "INFO", Format: "text"})
	if err != nil {
		t.Fatal(err)
	}
	if sink != nil {
		t.Errorf("expected nil sink when no path set")
	}
}

func TestNewWithFileRejectsIncompleteRotationPolicy(t *testing.T) {
	if _, _, err := NewWithFile(Config{Service: "test", Level: "INFO", Format: "text", FileLog: FileLogConfig{Path: filepath.Join(t.TempDir(), "test.log")}}); err == nil {
		t.Fatal("expected incomplete file rotation policy to fail")
	}
}

// Silence unused for vet.
var _ = fmt.Sprintf
