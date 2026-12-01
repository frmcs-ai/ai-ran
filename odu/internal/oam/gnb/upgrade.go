// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package gnb

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// UpgradePaths configures where uploaded archives land + are
// extracted. Mirrors ems-gnb defaults.
type UpgradePaths struct {
	UpgradeDir string // "/tmp/ems-upgrade"
}

// DefaultUpgradePaths returns the ems-gnb defaults.
func DefaultUpgradePaths() UpgradePaths {
	return UpgradePaths{UpgradeDir: "/tmp/ems-upgrade"}
}

// PrepareUpgrade ingests an uploaded .tar.gz: validates it for path
// traversal, extracts under UpgradeDir, returns the extracted base
// directory. The caller is expected to invoke RunUpgrade(baseDir) on
// success.
//
// Path-traversal check matches the Flask reference: any member with
// an absolute path or ".." is rejected. The intermediate file is
// removed after successful extraction so the upgrade dir only holds
// extracted content.
func PrepareUpgrade(filename string, body io.Reader, paths UpgradePaths) (string, error) {
	if !strings.HasSuffix(filename, ".tar.gz") {
		return "", errors.New("invalid file format. Please upload a .tar.gz file")
	}
	if paths.UpgradeDir == "" {
		paths.UpgradeDir = "/tmp/ems-upgrade"
	}
	if err := os.RemoveAll(paths.UpgradeDir); err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("clean upgrade dir: %w", err)
	}
	if err := os.MkdirAll(paths.UpgradeDir, 0o755); err != nil {
		return "", fmt.Errorf("mkdir upgrade dir: %w", err)
	}

	archive := filepath.Join(paths.UpgradeDir, filename)
	dst, err := os.Create(archive)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(dst, body); err != nil {
		_ = dst.Close()
		_ = os.Remove(archive)
		return "", err
	}
	_ = dst.Close()

	if err := validateTar(archive); err != nil {
		_ = os.Remove(archive)
		return "", err
	}
	if err := extractTar(archive, paths.UpgradeDir); err != nil {
		_ = os.Remove(archive)
		return "", err
	}
	_ = os.Remove(archive)

	base := strings.TrimSuffix(filename, ".tar.gz")
	return base, nil
}

func validateTar(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("invalid tar file: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("invalid tar file: %w", err)
		}
		if filepath.IsAbs(hdr.Name) || strings.Contains(hdr.Name, "..") {
			return fmt.Errorf("tar contains unsafe path: %s", hdr.Name)
		}
	}
}

func extractTar(path, dst string) error {
	cmd := exec.Command("tar", "-xzf", path, "-C", dst)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("tar extract: %w: %s", err, string(out))
	}
	return nil
}

// RunUpgrade streams the upgrade script's stdout/stderr line-by-line
// into `out`. Each line is prefixed "data: " and suffixed "\n\n" to
// match the Flask SSE wire format so the existing JS consumer works
// unchanged.
//
// Path: <UpgradeDir>/<base>/UPGRADE_FILES/upgrade_script
func RunUpgrade(ctx context.Context, base string, paths UpgradePaths, out io.Writer) error {
	if paths.UpgradeDir == "" {
		paths.UpgradeDir = "/tmp/ems-upgrade"
	}
	scriptPath := filepath.Join(paths.UpgradeDir, base, "UPGRADE_FILES", "upgrade_script")
	real, err := filepath.EvalSymlinks(scriptPath)
	if err != nil {
		fmt.Fprintf(out, "data: ERROR: Upgrade script not found!\n\n")
		return err
	}
	realDir, _ := filepath.EvalSymlinks(paths.UpgradeDir)
	if !strings.HasPrefix(real, realDir) {
		fmt.Fprintf(out, "data: ERROR: Upgrade script path is outside upgrade directory!\n\n")
		return errors.New("path traversal in upgrade script")
	}
	fmt.Fprintf(out, "data: Upgrade script: %s\n\n", scriptPath)

	cmdCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, "bash", scriptPath)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	scanner := bufio.NewScanner(pipe)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		fmt.Fprintf(out, "data: %s\n\n", scanner.Text())
		if f, ok := out.(interface{ Flush() }); ok {
			f.Flush()
		}
	}
	_ = cmd.Wait()
	fmt.Fprintf(out, "data: Upgrade Completed Successfully!\n\n")
	return nil
}
