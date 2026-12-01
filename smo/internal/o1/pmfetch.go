// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o1

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"

	"golang.org/x/crypto/ssh"
)

// PMFileFetcher is a local prototype that copies component-produced files
// through remote SSH exec commands. It does not implement SFTP or the File
// Data Reporting MnS defined by checked-in TS 28.532 clauses 11.6 and 12.6.
//
// We use the existing SSH channel where possible; for now this opens
// a dedicated SSH client (one connection per fetch) because golang.org/
// x/crypto/ssh doesn't bundle SFTP — the production path adds
// github.com/pkg/sftp; we keep the call sites stable so the upgrade is
// a one-line swap.
type PMFileFetcher struct {
	target Target
	log    Logger
	out    string // local destination directory
}

// NewPMFileFetcher constructs a fetcher bound to a Target.
func NewPMFileFetcher(t Target, outDir string, log Logger) *PMFileFetcher {
	return &PMFileFetcher{target: t, log: log, out: outDir}
}

// Fetch lists `remotePath` on the managed function and downloads
// every file matching `pattern` (URL-encoded glob handled server-side).
// Returns the local paths written.
func (p *PMFileFetcher) Fetch(ctx context.Context, remotePath, pattern string) ([]string, error) {
	if p.out == "" {
		return nil, errors.New("o1/pm: out dir not configured")
	}
	if err := os.MkdirAll(p.out, 0o755); err != nil {
		return nil, err
	}
	// Open a one-shot SSH connection for the file transfer.
	cfg, err := p.sshConfig()
	if err != nil {
		return nil, err
	}
	conn, err := ssh.Dial("tcp", p.target.Addr, cfg)
	if err != nil {
		return nil, fmt.Errorf("o1/pm: dial: %w", err)
	}
	defer conn.Close()
	// Use a remote shell "ls" plus "cat $file" loop. Production deployments
	// must replace this prototype with an actual negotiated transfer client;
	// this path is deliberately not described as SFTP. A future client can use
	// github.com/pkg/sftp once vendored.
	sess, err := conn.NewSession()
	if err != nil {
		return nil, fmt.Errorf("o1/pm: session: %w", err)
	}
	defer sess.Close()
	cmd := fmt.Sprintf("ls -1 %s/%s 2>/dev/null", remotePath, pattern)
	stdout, err := sess.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := sess.Start(cmd); err != nil {
		return nil, err
	}
	var names []string
	buf, _ := io.ReadAll(stdout)
	for _, line := range splitLines(string(buf)) {
		if line == "" {
			continue
		}
		names = append(names, line)
	}
	_ = sess.Wait()

	var written []string
	for _, n := range names {
		// Per file: open a fresh session, cat to local file.
		s, err := conn.NewSession()
		if err != nil {
			p.log.Warnf("[o1/pm] session for %s: %v", n, err)
			continue
		}
		out, err := s.StdoutPipe()
		if err != nil {
			s.Close()
			continue
		}
		if err := s.Start("cat " + n); err != nil {
			s.Close()
			continue
		}
		local := filepath.Join(p.out, url.PathEscape(filepath.Base(n)))
		f, err := os.Create(local)
		if err != nil {
			s.Close()
			continue
		}
		_, _ = io.Copy(f, out)
		_ = f.Close()
		_ = s.Wait()
		s.Close()
		written = append(written, local)
	}
	return written, nil
}

// sshConfig mirrors Client.buildAuth so PM fetches use the same
// credentials as NETCONF.
func (p *PMFileFetcher) sshConfig() (*ssh.ClientConfig, error) {
	settings := &Client{target: p.target, log: p.log}
	auth, err := settings.buildAuth()
	if err != nil {
		return nil, err
	}
	hkcb, err := settings.buildHostKeyCallback()
	if err != nil {
		return nil, err
	}
	return &ssh.ClientConfig{
		User:            p.target.User,
		Auth:            auth,
		HostKeyCallback: hkcb,
	}, nil
}

func splitLines(s string) []string {
	out := []string{}
	cur := ""
	for _, r := range s {
		if r == '\n' || r == '\r' {
			if cur != "" {
				out = append(out, cur)
				cur = ""
			}
		} else {
			cur += string(r)
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}
