// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package hostinstall

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path string, body []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, body, mode); err != nil {
		t.Fatal(err)
	}
}

func TestExistingLocalConfigurationIsPreserved(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux file ownership")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "startup.yaml")
	writeTestFile(t, path, []byte("operator configuration\n"), 0600)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	uid, gid, err := fileOwner(info)
	if err != nil {
		t.Fatal(err)
	}
	f := File{Kind: "configuration", Source: filepath.Join(dir, "missing-template"), Destination: path, SHA256: strings.Repeat("a", 64), Policy: "initialize-missing", Owner: Owner{UID: &uid, GID: &gid, Mode: "0600"}}
	e := Engine{Config: Config{Limits: Limits{FileBytes: 4096}}}
	if status, detail := e.fileStatus(f); status != "preserved" {
		t.Fatalf("status=%s detail=%s", status, detail)
	}
	f.Policy = "require-match"
	if status, _ := e.fileStatus(f); status != "blocked" {
		t.Fatal("mismatched immutable file accepted")
	}
	if body, _ := os.ReadFile(path); string(body) != "operator configuration\n" {
		t.Fatal("operator data changed")
	}
}

func TestPublishNeverOverwritesAndRejectsSymlinkParent(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux openat/linkat")
	}
	dir := t.TempDir()
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	uid, gid, err := fileOwner(info)
	if err != nil {
		t.Fatal(err)
	}
	owner := Owner{UID: &uid, GID: &gid, Mode: "0600"}
	path := filepath.Join(dir, "target")
	if err := publishExclusive(path, []byte("first"), owner); err != nil {
		t.Fatal(err)
	}
	if err := publishExclusive(path, []byte("second"), owner); err == nil {
		t.Fatal("overwrite accepted")
	}
	if body, _ := os.ReadFile(path); string(body) != "first" {
		t.Fatal("existing file changed")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if err := publishExclusive(filepath.Join(link, "escaped"), []byte("no"), owner); err == nil {
		t.Fatal("symlink parent accepted")
	}
}

func TestAPTGuardHashesActualArchives(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "package.deb")
	writeTestFile(t, path, []byte("opaque archive bytes"), 0600)
	digest, err := hashFile(path, 4096)
	if err != nil {
		t.Fatal(err)
	}
	transaction := APTTransaction{SchemaVersion: "mmt.gnb.apt-transaction/v1", Packages: []Package{{SHA256: digest}}, FileBytes: 4096, InputBytes: 4096}
	if err := VerifyAPTArchives(transaction, strings.NewReader(path+"\n")); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, []byte("replacement bytes"), 0600)
	if err := VerifyAPTArchives(transaction, strings.NewReader(path+"\n")); err == nil {
		t.Fatal("changed .deb accepted")
	}
	for _, input := range []string{"", "VERSION 2\n", "../escape.deb\n"} {
		if err := VerifyAPTArchives(transaction, strings.NewReader(input)); err == nil {
			t.Fatal("malformed hook input accepted")
		}
	}
}
