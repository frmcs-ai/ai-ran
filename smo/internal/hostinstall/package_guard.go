// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package hostinstall

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// APTTransaction is a private, hash-pinned snapshot of ONLY missing packages.
// This is not a second user-facing install profile or a command hook API.
type APTTransaction struct {
	SchemaVersion string    `json:"schemaVersion"`
	Packages      []Package `json:"packages"`
	FileBytes     int64     `json:"fileBytes"`
	InputBytes    int64     `json:"inputBytes"`
}

// VerifyAPTArchives implements the APT Pre-Install-Pkgs version-1 input contract.
// APT aborts on nonzero hook status before dpkg installs the archives. Hashing
// the actual .deb files closes the simulation/download gap: neither a new
// dependency nor changed bytes at the same version can pass.
// Contract: https://manpages.debian.org/trixie/apt/apt.conf.5.en.html
// section "HOW APT CALLS DPKG(1)"; this is OS integration, not a radio-spec claim.
func VerifyAPTArchives(t APTTransaction, input io.Reader) error {
	if t.SchemaVersion != "mmt.gnb.apt-transaction/v1" || len(t.Packages) == 0 || t.FileBytes <= 0 || t.InputBytes <= 0 {
		return errors.New("invalid pinned APT transaction")
	}
	allowed := map[string]bool{}
	for _, p := range t.Packages {
		if !digestPattern.MatchString(p.SHA256) {
			return errors.New("unpinned APT archive")
		}
		allowed[p.SHA256] = true
	}
	limited := &io.LimitedReader{R: input, N: t.InputBytes + 1}
	scanner := bufio.NewScanner(limited)
	count := 0
	for scanner.Scan() {
		path := scanner.Text()
		if !absolute(path) || !strings.HasSuffix(path, ".deb") {
			return errors.New("unexpected APT hook input; only version-1 absolute .deb paths accepted")
		}
		digest, err := hashFile(path, t.FileBytes)
		if err != nil {
			return err
		}
		if !allowed[digest] {
			return fmt.Errorf("APT archive is not in the pinned missing-package transaction: %s", filepath.Base(path))
		}
		count++
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if limited.N <= 0 {
		return errors.New("APT hook input exceeds configured bound")
	}
	if count == 0 {
		return errors.New("APT supplied no archive evidence")
	}
	return nil
}

func (e *Engine) aptGuardArguments(packages []Package) ([]string, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// APT uses the executable name as a configuration key; this private hook
	// path must not need shell quoting or APT key escaping.
	if !regexp.MustCompile(`^/[A-Za-z0-9_./-]+$`).MatchString(executable) {
		return nil, errors.New("installer executable needs a simple absolute POSIX path for APT guard")
	}
	if err := checkRegularPath(executable); err != nil {
		return nil, err
	}
	if err := trustedAncestors(filepath.Dir(executable)); err != nil {
		return nil, err
	}
	info, err := os.Stat(executable)
	if err != nil {
		return nil, err
	}
	uid, _, err := fileOwner(info)
	if err != nil || uid != 0 || info.Mode().Perm()&0022 != 0 {
		return nil, errors.New("APT guard executable must be root-owned and not group/world writable")
	}
	transaction := APTTransaction{SchemaVersion: "mmt.gnb.apt-transaction/v1", Packages: packages, FileBytes: e.Config.Limits.FileBytes, InputBytes: e.Config.Limits.OutputBytes}
	body, err := json.Marshal(transaction)
	if err != nil {
		return nil, err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	path := filepath.Join(e.Config.WorkRoot, "apt-transaction-"+hex.EncodeToString(nonce[:])+".json")
	owner := rootOwner()
	owner.Mode = "0600"
	if err := publishExclusive(path, body, owner); err != nil {
		return nil, err
	}
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
	digest := sha256.Sum256(body)
	command := executable + " -apt-transaction " + quote(path) + " -apt-transaction-sha256 " + hex.EncodeToString(digest[:])
	return []string{"-o", "DPkg::Pre-Install-Pkgs::=" + command, "-o", "DPkg::Tools::Options::" + executable + "::Version=1", "-o", "DPkg::Tools::Options::" + executable + "::InfoFD=0"}, nil
}
