// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package gnb

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestCreateLogDump_StreamsGzipTarOfRequestedFolders(t *testing.T) {
	root := t.TempDir()
	folderA := filepath.Join(root, "logdump")
	folderB := filepath.Join(root, "coredump")
	if err := os.MkdirAll(folderA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(folderB, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folderA, "boot.log"), []byte("boot ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folderB, "core.0001"), []byte("\x7fELF…"), 0o644); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	paths := LogDumpPaths{
		Folders: []string{
			folderA,
			folderB,
		},
		ArchiveDir: filepath.Join(root, "out"),
	}
	if _, err := CreateLogDump(&buf, paths); err != nil {
		t.Fatalf("CreateLogDump: %v", err)
	}

	gz, err := gzip.NewReader(&buf)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	got := []string{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar reader: %v", err)
		}
		got = append(got, hdr.Name)
	}
	sort.Strings(got)
	want := []string{
		"coredump", "coredump/core.0001",
		"logdump", "logdump/boot.log",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries (%v), want %d (%v)", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry[%d] = %q, want %q", i, got[i], want[i])
		}
	}

	// Archive directory should be cleaned up — the .tar.gz was
	// removed by CreateLogDump's defer.
	entries, _ := os.ReadDir(paths.ArchiveDir)
	if len(entries) != 0 {
		t.Errorf("archive dir not cleaned: %d entries left", len(entries))
	}
}

func TestCreateLogDumpRejectsMissingConfiguredFolder(t *testing.T) {
	root := t.TempDir()
	var buf bytes.Buffer
	_, err := CreateLogDump(&buf, LogDumpPaths{
		Folders:    []string{filepath.Join(root, "missing")},
		ArchiveDir: filepath.Join(root, "out"),
	})
	if err == nil {
		t.Fatal("missing configured log folder was ignored")
	}
}
