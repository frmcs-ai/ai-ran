// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Command smoctl is the SMO admin CLI.
//
// Subcommands:
//
//	smoctl backup   <config> <dir> — tar every configured persistent SMO file
//	                                under <dir>/smo-backup-<ts>.tar
//	smoctl restore  <archive> <root> — extract the archive under root
//	smoctl verify-audit <path> <initial-bytes> <max-bytes>
//	                              — re-derive the audit hash chain
//	                                and report any tamper
//	smoctl hash-password         — read a password from stdin and
//	                                print a bcrypt hash for users_file
//
// The CLI intentionally has minimal external dependencies — the
// archive format is plain tar so any operator can inspect /
// roll-forward without smoctl.
package main

import (
	"archive/tar"
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mmt/mmt-studio-gnb/smo/internal/audit"
	"github.com/mmt/mmt-studio-gnb/smo/internal/auth"
	"github.com/mmt/mmt-studio-gnb/smo/internal/config"
)

func usage() {
	fmt.Fprint(os.Stderr, `smoctl — SMO admin CLI

usage:
  smoctl backup        <config.yaml> <output-dir> [extra-paths…]
  smoctl restore       <archive> <extract-root>
  smoctl verify-audit  <path> <scanner-initial-bytes> <scanner-max-bytes>
  smoctl hash-password
`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "backup":
		mustOK(doBackup(os.Args[2:]))
	case "restore":
		mustOK(doRestore(os.Args[2:]))
	case "verify-audit":
		mustOK(doVerifyAudit(os.Args[2:]))
	case "hash-password":
		mustOK(doHashPassword())
	default:
		usage()
		os.Exit(2)
	}
}

func mustOK(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "smoctl: ", err)
		os.Exit(1)
	}
}

// doBackup tars every configured persistent path plus explicit extras.
func doBackup(args []string) error {
	if len(args) < 2 {
		return errors.New("backup: <config.yaml> <output-dir> required")
	}
	cfg, err := config.LoadFile(args[0])
	if err != nil {
		return err
	}
	outDir := args[1]
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	ts := time.Now().UTC().Format("20060102T150405Z")
	out := filepath.Join(outDir, "smo-backup-"+ts+".tar")
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	tw := tar.NewWriter(f)
	defer tw.Close()

	paths := configuredPersistentPaths(cfg)
	paths = append(paths, args[2:]...)
	added := 0
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		if info.IsDir() {
			if err := addDir(tw, p); err != nil {
				return err
			}
			continue
		}
		if err := addFile(tw, p); err != nil {
			return err
		}
		added++
	}
	fmt.Printf("smoctl: archived %d file(s) → %s\n", added, out)
	return nil
}

func configuredPersistentPaths(cfg config.Config) []string {
	paths := []string{
		cfg.LogFile,
		cfg.NonRTRIC.StateFile,
		cfg.RApp.StateFile,
		cfg.Dashboard.TopologyFile,
		cfg.Dashboard.CMStoreDir,
		cfg.Dashboard.IntentDir,
		cfg.Dashboard.AuditFile,
	}
	out := paths[:0]
	for _, path := range paths {
		if strings.TrimSpace(path) != "" {
			out = append(out, path)
		}
	}
	return out
}

func addFile(tw *tar.Writer, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	hdr := &tar.Header{
		Name:    strings.TrimPrefix(path, "/"),
		Mode:    int64(info.Mode().Perm()),
		Size:    info.Size(),
		ModTime: info.ModTime(),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()
	_, err = io.Copy(tw, src)
	return err
}

func addDir(tw *tar.Writer, root string) error {
	return filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		return addFile(tw, p)
	})
}

// doRestore extracts an archive into the filesystem.
func doRestore(args []string) error {
	if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
		return errors.New("restore: <archive> <extract-root> required")
	}
	root := args[1]
	f, err := os.Open(args[0])
	if err != nil {
		return err
	}
	defer f.Close()
	tr := tar.NewReader(f)
	restored := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		dst := filepath.Join(root, hdr.Name)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		w, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode))
		if err != nil {
			return err
		}
		if _, err := io.Copy(w, tr); err != nil {
			w.Close()
			return err
		}
		w.Close()
		restored++
	}
	fmt.Printf("smoctl: restored %d file(s) under %s\n", restored, root)
	return nil
}

// doVerifyAudit confirms the audit JSONL file's hash chain is intact.
func doVerifyAudit(args []string) error {
	if len(args) != 3 {
		return errors.New("verify-audit: <path> <scanner-initial-bytes> <scanner-max-bytes> required")
	}
	initialBytes, err := strconv.Atoi(args[1])
	if err != nil || initialBytes <= 0 {
		return errors.New("verify-audit: scanner-initial-bytes must be a positive integer")
	}
	maxBytes, err := strconv.Atoi(args[2])
	if err != nil || maxBytes < initialBytes {
		return errors.New("verify-audit: scanner-max-bytes must be an integer at least scanner-initial-bytes")
	}
	if err := audit.VerifyFile(args[0], initialBytes, maxBytes); err != nil {
		return err
	}
	fmt.Println("smoctl: audit chain OK")
	return nil
}

// doHashPassword prints a bcrypt hash from stdin — for tooling the
// users_file by hand.
func doHashPassword() error {
	r := bufio.NewReader(os.Stdin)
	fmt.Fprint(os.Stderr, "password: ")
	line, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return errors.New("empty password")
	}
	h, err := auth.HashPassword(line)
	if err != nil {
		return err
	}
	fmt.Println(h)
	return nil
}
