// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
// Package hostinstall prepares an explicitly described Linux host. It does not
// build source, select package versions, overwrite local configuration, or
// activate NFs. This is an installation contract, not a radio-spec claim.
package hostinstall

import (
	"bytes"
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
	"time"
)

const Schema = "mmt.gnb.host-install/v1"

var identifier = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
var packageName = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]+$`)
var versionPattern = regexp.MustCompile(`^[0-9][A-Za-z0-9.+:~_-]*$`)
var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var unitPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@-]*\.service$`)

type Platform struct {
	ID           string `json:"id"`
	VersionID    string `json:"versionId"`
	Architecture string `json:"architecture"`
}
type Limits struct {
	CommandTimeout string `json:"commandTimeout"`
	PackageTimeout string `json:"packageTimeout"`
	OutputBytes    int64  `json:"outputBytes"`
	FileBytes      int64  `json:"fileBytes"`
}
type Owner struct {
	UID  *int   `json:"uid"`
	GID  *int   `json:"gid"`
	Mode string `json:"mode"`
}
type Account struct {
	Name  string `json:"name"`
	UID   int    `json:"uid"`
	GID   int    `json:"gid"`
	Home  string `json:"home"`
	Shell string `json:"shell"`
}
type Package struct {
	Role         string `json:"role"`
	Name         string `json:"name"`
	Version      string `json:"version"`
	Architecture string `json:"architecture"`
	SHA256       string `json:"sha256"` // .deb digest from the reviewed APT index
}
type Directory struct {
	Role string `json:"role"`
	Path string `json:"path"`
	Owner
}
type File struct {
	Role        string `json:"role"`
	Kind        string `json:"kind"` // tool, unit, configuration, trust, spec-evidence
	Source      string `json:"source"`
	Destination string `json:"destination"`
	SHA256      string `json:"sha256"`
	Policy      string `json:"policy"` // require-match or initialize-missing
	Owner
}
type Unit struct {
	Role string `json:"role"`
	Name string `json:"name"`
	File string `json:"file"`
}
type Config struct {
	SchemaVersion    string            `json:"schemaVersion"`
	HostID           string            `json:"hostId"`
	Platform         Platform          `json:"platform"`
	Roles            []string          `json:"roles"`
	DependencyRole   string            `json:"dependencyRole"`
	Tools            map[string]string `json:"tools"`
	Limits           Limits            `json:"limits"`
	WorkRoot         string            `json:"workRoot"`
	ReceiptDirectory string            `json:"receiptDirectory"`
	ProtectedPaths   []string          `json:"protectedPaths"`
	Packages         []Package         `json:"packages"`
	Accounts         []Account         `json:"accounts"`
	Directories      []Directory       `json:"directories"`
	Files            []File            `json:"files"`
	Units            []Unit            `json:"units"`
}

func Load(path, expected string) (Config, error) {
	var cfg Config
	// Parser safety ceiling, not an implicit installation/retention policy.
	if err := ReadPinnedJSON(path, expected, 4<<20, &cfg); err != nil {
		return cfg, err
	}
	return cfg, cfg.Validate()
}

func ReadPinnedJSON(path, expected string, limit int64, out any) error {
	if !digestPattern.MatchString(expected) || limit <= 0 {
		return errors.New("an explicit lower-case SHA256 and read bound are required")
	}
	body, err := readRegular(path, limit)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(body)
	if hex.EncodeToString(digest[:]) != expected {
		return fmt.Errorf("pinned file digest mismatch: %s", path)
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("expected exactly one JSON document")
	}
	return nil
}

func absolute(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && path != string(filepath.Separator) && !strings.ContainsAny(path, "\x00\r\n")
}
func containsPath(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
func mode(text string) (os.FileMode, error) {
	if !regexp.MustCompile(`^0[0-7]{3}$`).MatchString(text) {
		return 0, errors.New("mode must be explicit four-digit octal without special bits")
	}
	var value uint32
	_, err := fmt.Sscanf(text, "%o", &value)
	if err != nil || value == 0 || value&0002 != 0 {
		return 0, errors.New("zero/world-writable mode forbidden")
	}
	return os.FileMode(value), nil
}
func (o Owner) validate() error {
	if o.UID == nil || o.GID == nil || *o.UID < 0 || *o.GID < 0 {
		return errors.New("uid and gid must be explicit nonnegative IDs")
	}
	_, err := mode(o.Mode)
	return err
}

func (c Config) Validate() error {
	if c.SchemaVersion != Schema || !identifier.MatchString(c.HostID) {
		return errors.New("invalid host-install schema or hostId")
	}
	if c.Platform.ID != "ubuntu" || c.Platform.VersionID == "" || (c.Platform.Architecture != "amd64" && c.Platform.Architecture != "arm64") {
		return errors.New("v1 requires an explicit Ubuntu version and amd64/arm64 architecture; other OS backends are not inferred")
	}
	for _, duration := range []string{c.Limits.CommandTimeout, c.Limits.PackageTimeout} {
		if d, err := time.ParseDuration(duration); err != nil || d <= 0 {
			return errors.New("all operation timeouts must be explicit positive durations")
		}
	}
	if c.Limits.OutputBytes <= 0 || c.Limits.FileBytes <= 0 {
		return errors.New("positive outputBytes and fileBytes required")
	}
	requiredTools := []string{"apt-get", "apt-cache", "dpkg", "dpkg-query", "getent", "groupadd", "useradd", "systemctl", "systemd-analyze"}
	if len(c.Tools) != len(requiredTools) {
		return errors.New("tools must contain exactly the documented executable keys; arbitrary command hooks are forbidden")
	}
	for _, tool := range requiredTools {
		if !absolute(c.Tools[tool]) {
			return fmt.Errorf("explicit absolute executable path required: %s", tool)
		}
	}
	roles := map[string]bool{}
	for _, role := range c.Roles {
		if !identifier.MatchString(role) || roles[role] {
			return errors.New("roles must be unique explicit identifiers")
		}
		roles[role] = true
	}
	if len(roles) == 0 || len(c.ProtectedPaths) == 0 {
		return errors.New("roles and protectedPaths must be declared")
	}
	if !roles[c.DependencyRole] {
		return errors.New("dependencyRole must be an explicitly selected host role")
	}
	for _, path := range append(append([]string{}, c.ProtectedPaths...), c.WorkRoot, c.ReceiptDirectory) {
		if !dedicated(path) {
			return fmt.Errorf("path must name a dedicated absolute location: %s", path)
		}
	}
	if containsPath(c.WorkRoot, c.ReceiptDirectory) || containsPath(c.ReceiptDirectory, c.WorkRoot) {
		return errors.New("work and receipt directories must be separate")
	}
	for _, path := range c.ProtectedPaths {
		if containsPath(c.WorkRoot, path) || containsPath(path, c.WorkRoot) || containsPath(c.ReceiptDirectory, path) || containsPath(path, c.ReceiptDirectory) {
			return errors.New("installer work/receipts overlap protected paths")
		}
	}
	names := map[string]bool{}
	for _, pkg := range c.Packages {
		if !roles[pkg.Role] || !packageName.MatchString(pkg.Name) || !versionPattern.MatchString(pkg.Version) || !digestPattern.MatchString(pkg.SHA256) || names[pkg.Name] || (pkg.Architecture != c.Platform.Architecture && pkg.Architecture != "all") {
			return fmt.Errorf("invalid/duplicate package pin or role: %s", pkg.Name)
		}
		names[pkg.Name] = true
	}
	names = map[string]bool{}
	ids := map[int]bool{}
	gids := map[int]bool{}
	for _, account := range c.Accounts {
		if !identifier.MatchString(account.Name) || account.UID <= 0 || account.GID <= 0 || names[account.Name] || ids[account.UID] || gids[account.GID] || !absolute(account.Home) || !absolute(account.Shell) {
			return errors.New("accounts require unique explicit names, UID/GID, home and shell")
		}
		names[account.Name] = true
		ids[account.UID] = true
		gids[account.GID] = true
	}
	destinations := map[string]bool{}
	for _, dir := range c.Directories {
		if !roles[dir.Role] || !dedicated(dir.Path) || destinations[dir.Path] {
			return fmt.Errorf("invalid/duplicate directory: %s", dir.Path)
		}
		if err := dir.Owner.validate(); err != nil {
			return err
		}
		destinations[dir.Path] = true
		if containsPath(dir.Path, c.WorkRoot) || containsPath(c.WorkRoot, dir.Path) || containsPath(dir.Path, c.ReceiptDirectory) || containsPath(c.ReceiptDirectory, dir.Path) {
			return errors.New("managed directory overlaps installer-owned state")
		}
	}
	files := map[string]File{}
	for _, file := range c.Files {
		if !roles[file.Role] || !absolute(file.Source) || !absolute(file.Destination) || destinations[file.Destination] || !digestPattern.MatchString(file.SHA256) {
			return fmt.Errorf("invalid/duplicate file or unpinned source: %s", file.Destination)
		}
		if err := file.Owner.validate(); err != nil {
			return err
		}
		if (file.Kind == "tool" || file.Kind == "unit") && (*file.UID != 0 || *file.GID != 0) {
			return errors.New("tools and unit files must be root-owned")
		}
		if file.Kind == "tool" || file.Kind == "unit" {
			m, _ := mode(file.Mode)
			if m&0022 != 0 {
				return errors.New("tools and unit files cannot be group/world writable")
			}
		}
		if file.Kind == "tool" || file.Kind == "unit" {
			for _, dir := range c.Directories {
				if containsPath(dir.Path, file.Destination) {
					m, _ := mode(dir.Mode)
					if *dir.UID != 0 || m&0022 != 0 {
						return errors.New("tools/units cannot have component-owned or writable parent directories")
					}
				}
			}
		}
		if file.Policy != "require-match" && file.Policy != "initialize-missing" {
			return errors.New("file policy must be require-match or initialize-missing; no overwrite mode exists")
		}
		switch file.Kind {
		case "configuration", "trust":
			if file.Policy != "initialize-missing" && file.Policy != "require-match" {
				return errors.New("invalid configuration policy")
			}
		case "tool", "unit", "spec-evidence":
			if file.Policy != "require-match" {
				return errors.New("executable/unit/evidence files require immutable matching bytes")
			}
		default:
			return errors.New("unknown managed file kind")
		}
		for _, path := range c.ProtectedPaths {
			if containsPath(path, file.Destination) && file.Kind != "configuration" && file.Kind != "trust" {
				return fmt.Errorf("non-configuration file overlaps protected data: %s", file.Destination)
			}
		}
		if containsPath(c.WorkRoot, file.Destination) || containsPath(c.ReceiptDirectory, file.Destination) {
			return errors.New("managed file overlaps installer state")
		}
		destinations[file.Destination] = true
		files[file.Destination] = file
	}
	names = map[string]bool{}
	for _, unit := range c.Units {
		file, ok := files[unit.File]
		if !roles[unit.Role] || !unitPattern.MatchString(unit.Name) || names[unit.Name] || !ok || file.Kind != "unit" || file.Role != unit.Role || unit.File != "/etc/systemd/system/"+unit.Name {
			return fmt.Errorf("unit must reference its pinned installed unit file: %s", unit.Name)
		}
		names[unit.Name] = true
	}
	return nil
}

func rootOwner() Owner { zero := 0; return Owner{UID: &zero, GID: &zero, Mode: "0700"} }

func dedicated(path string) bool {
	if !absolute(path) {
		return false
	}
	switch path {
	case "/etc", "/usr", "/usr/local", "/usr/bin", "/usr/sbin", "/opt", "/var", "/var/lib", "/var/log", "/home", "/tmp", "/run":
		return false
	}
	return true
}
