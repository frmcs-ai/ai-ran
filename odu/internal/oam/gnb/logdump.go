// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package gnb

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	pathpkg "path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// LogDumpPaths configures CreateLogDump's archive content.
type LogDumpPaths struct {
	// Folders archived. Every requested path must exist.
	Folders []string
	// ArchiveDir is where the .tar.gz is written before streaming.
	// The file is unlinked after the stream completes.
	ArchiveDir string
}

// CreateLogDump builds a gzipped tar of the configured folders,
// streams it to `out`, then removes the
// on-disk archive. Returns the byte count written and any I/O error.
//
// The function is purpose-built for the HTTP handler at
// POST /create-log-dump: it sets Content-Disposition headers via the
// caller, then we stream straight from the gzip writer back to the
// browser without buffering the whole archive in memory.
func CreateLogDump(out io.Writer, paths LogDumpPaths) (int64, error) {
	if len(paths.Folders) == 0 || paths.ArchiveDir == "" {
		return 0, fmt.Errorf("log dump folders and archive directory are required")
	}
	if err := os.MkdirAll(paths.ArchiveDir, 0o755); err != nil {
		return 0, fmt.Errorf("mkdir archive dir: %w", err)
	}
	archivePath := filepath.Join(paths.ArchiveDir, "logdump.tar.gz")
	defer os.Remove(archivePath)

	if err := writeArchive(archivePath, paths.Folders); err != nil {
		return 0, err
	}
	f, err := os.Open(archivePath)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return io.Copy(out, f)
}

// writeArchive creates archivePath as a gzipped tar containing the
// given folders.
func writeArchive(archivePath string, folders []string) error {
	f, err := os.Create(archivePath)
	if err != nil {
		return fmt.Errorf("create archive: %w", err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()

	for _, folder := range folders {
		if _, err := os.Stat(folder); err != nil {
			return fmt.Errorf("stat archive input %s: %w", folder, err)
		}
		base := filepath.Base(folder)
		if err := addDir(tw, folder, base); err != nil {
			return fmt.Errorf("archive %s: %w", folder, err)
		}
	}
	return nil
}

func addDir(tw *tar.Writer, root, arcRoot string) error {
	return filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return nil // skip unreadable entries
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		arcName := arcRoot
		if rel != "." {
			arcName = pathpkg.Join(arcRoot, filepath.ToSlash(rel))
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return nil
		}
		hdr.Name = arcName
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
}

// TCPDumpConfig configures live pcap streaming over /api/tcpdump-logs.
type TCPDumpConfig struct {
	// Interface — "any" matches Flask. Override for production.
	Interface string
	// Ports filtered by tcpdump's BPF expression (e.g. NGAP=38412,
	// F1AP=38472).
	Ports []int
	// MaxSeconds caps the capture so an idle browser tab can't
	// indefinitely hold a tcpdump child alive.
	MaxSeconds int
	// SnapLen — bytes captured per packet. 262144 = ~256 KiB,
	// matches Flask.
	SnapLen int
	// Sudo: prepend "sudo" to the command (the gNB host typically
	// requires it to bind raw sockets). Set false in tests.
	Sudo bool
}

// TCPDumpStream launches tcpdump and copies stdout to `out` until
// either tcpdump exits (timer hits MaxSeconds) or the request
// context is cancelled (browser disconnect). Returns bytes written
// + any non-EOF error.
//
// The handler should pass rq.Context() so cancellation actually
// terminates the child — http.Flusher + ctx.Done is what stops a
// runaway pcap stream in production.
func TCPDumpStream(ctx context.Context, out io.Writer, cfg TCPDumpConfig) (int64, error) {
	if cfg.MaxSeconds <= 0 || cfg.SnapLen <= 0 || strings.TrimSpace(cfg.Interface) == "" {
		return 0, fmt.Errorf("tcpdump interface, positive max seconds, and positive snap length are required")
	}
	for _, port := range cfg.Ports {
		if port < 1 || port > 65535 {
			return 0, fmt.Errorf("tcpdump port %d outside [1,65535]", port)
		}
	}

	cmdline := []string{}
	if cfg.Sudo {
		cmdline = append(cmdline, "sudo")
	}
	cmdline = append(cmdline,
		"tcpdump", "-i", cfg.Interface,
		"-s", strconv.Itoa(cfg.SnapLen),
		"-w", "-", "-U",
		"-G", strconv.Itoa(cfg.MaxSeconds),
		"-W", "1",
	)
	if len(cfg.Ports) > 0 {
		exprs := make([]string, len(cfg.Ports))
		for i, p := range cfg.Ports {
			exprs[i] = "port " + strconv.Itoa(p)
		}
		// tcpdump expects each token as a separate argv element when
		// invoked without -e. Emit "port 38412 or port 38472" split.
		filter := strings.Join(exprs, " or ")
		cmdline = append(cmdline, strings.Fields(filter)...)
	}

	// Wrap our parent ctx with a hard MaxSeconds timer so the child
	// always dies bounded even if the client never disconnects.
	cctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.MaxSeconds+5)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, cmdline[0], cmdline[1:]...)
	cmd.Stderr = io.Discard
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	defer func() { _ = cmd.Wait() }()
	return io.Copy(out, pipe)
}
