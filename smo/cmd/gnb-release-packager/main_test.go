// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeterministicTarGzip(t *testing.T) {
	root := t.TempDir()
	payload := filepath.Join(root, "payload")
	if err := os.MkdirAll(filepath.Join(payload, "bin"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(payload, "bin", "odu"), []byte("binary\n"), 0o750); err != nil {
		t.Fatal(err)
	}
	first, second := filepath.Join(root, "first.tar.gz"), filepath.Join(root, "second.tar.gz")
	if err := deterministicTarGzip(payload, first); err != nil {
		t.Fatal(err)
	}
	if err := deterministicTarGzip(payload, second); err != nil {
		t.Fatal(err)
	}
	firstDigest, _ := regularDigest(first)
	secondDigest, _ := regularDigest(second)
	if firstDigest != secondDigest {
		t.Fatalf("deterministic archives differ: %s != %s", firstDigest, secondDigest)
	}
}

func TestDeterministicTarGzipRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	payload := filepath.Join(root, "payload")
	if err := os.Mkdir(payload, 0o750); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "outside")
	if err := os.WriteFile(target, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(payload, "link")); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}
	if err := deterministicTarGzip(payload, filepath.Join(root, "bad.tar.gz")); err == nil {
		t.Fatal("payload symbolic link was accepted")
	}
}
