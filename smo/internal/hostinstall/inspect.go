// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package hostinstall

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type Item struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Status string `json:"status"` // present, missing, preserved, blocked
	Detail string `json:"detail,omitempty"`
}
type Report struct {
	SchemaVersion  string    `json:"schemaVersion"`
	HostID         string    `json:"hostId"`
	ManifestSHA256 string    `json:"manifestSha256"`
	Operation      string    `json:"operation"`
	StartedAt      time.Time `json:"startedAt"`
	FinishedAt     time.Time `json:"finishedAt"`
	Items          []Item    `json:"items"`
	Result         string    `json:"result"`
	Error          string    `json:"error,omitempty"`
	RebootRequired bool      `json:"rebootRequired"`
}
type Runner interface {
	Run(context.Context, string, []string, time.Duration, int64) (string, error)
}
type Executor struct{}
type boundedOutput struct {
	bytes.Buffer
	limit    int64
	overflow bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	n := len(p)
	room := b.limit - int64(b.Len())
	if room < int64(n) {
		b.overflow = true
		if room < 0 {
			room = 0
		}
		p = p[:room]
	}
	_, _ = b.Buffer.Write(p)
	return n, nil
}
func (Executor) Run(ctx context.Context, path string, args []string, timeout time.Duration, max int64) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := checkRegularPath(path); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm()&0111 == 0 {
		return "", fmt.Errorf("tool is not executable: %s", path)
	}
	if err := trustedAncestors(filepath.Dir(path)); err != nil {
		return "", err
	}
	uid, _, err := fileOwner(info)
	if err != nil || uid != 0 || info.Mode().Perm()&0022 != 0 {
		return "", fmt.Errorf("tool must be root-owned and not group/world writable: %s", path)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	if err := configureProcessGroup(cmd, timeout); err != nil {
		return "", err
	}
	// Tools are absolute paths. Locale makes dpkg/APT output deterministic; no
	// arbitrary environment/command hooks or inherited loader overrides are used.
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive", "APT_LISTCHANGES_FRONTEND=none", "NEEDRESTART_MODE=l"}
	output := &boundedOutput{limit: max}
	cmd.Stdout = output
	cmd.Stderr = output
	err = cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		_ = cmd.Cancel()
	}
	if output.overflow {
		return "", errors.New("command output exceeded configured outputBytes")
	}
	return output.String(), err
}

type Engine struct {
	Config Config
	Digest string
	Runner Runner
}

func (e *Engine) command(ctx context.Context, key string, args ...string) (string, error) {
	timeout, _ := time.ParseDuration(e.Config.Limits.CommandTimeout)
	if key == "apt-get" {
		timeout, _ = time.ParseDuration(e.Config.Limits.PackageTimeout)
	}
	return e.Runner.Run(ctx, e.Config.Tools[key], args, timeout, e.Config.Limits.OutputBytes)
}

func checkRegularPath(path string) error {
	if !absolute(path) {
		return errors.New("file path must be canonical absolute")
	}
	if err := checkParents(path); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("file must be regular and non-symbolic: %s", path)
	}
	return nil
}
func checkParents(path string) error {
	for parent := filepath.Dir(path); parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
		info, err := os.Lstat(parent)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symbolic/non-directory parent forbidden: %s", parent)
		}
	}
	return nil
}
func trustedAncestors(path string) error {
	for current := path; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil {
			uid, _, ownerErr := fileOwner(info)
			if ownerErr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || uid != 0 || info.Mode().Perm()&0022 != 0 {
				return fmt.Errorf("privileged path ancestor must be a root-owned non-writable directory: %s", current)
			}
		}
		if current == filepath.Dir(current) {
			return nil
		}
	}
}
func readRegular(path string, limit int64) ([]byte, error) {
	if err := checkRegularPath(path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("file exceeds read bound or is not regular: %s", path)
	}
	body, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return nil, err
	}
	var extra [1]byte
	n, err := f.Read(extra[:])
	if n != 0 || err != io.EOF {
		return nil, errors.New("file changed or exceeded read bound")
	}
	return body, nil
}
func hashFile(path string, limit int64) (string, error) {
	body, err := readRegular(path, limit)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:]), nil
}

func (e *Engine) inspectPlatform() error {
	if runtime.GOOS != "linux" || runtime.GOARCH != e.Config.Platform.Architecture {
		return errors.New("host OS/architecture differs from manifest")
	}
	// /etc/os-release is commonly a distro-owned symlink; read its fixed OS API
	// path (not an install target) without treating it as an artifact payload.
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, e.Config.Limits.OutputBytes))
	if err != nil {
		return err
	}
	values := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if ok {
			values[key] = strings.Trim(value, "\"'")
		}
	}
	if values["ID"] != e.Config.Platform.ID || values["VERSION_ID"] != e.Config.Platform.VersionID {
		return errors.New("host distribution/version differs from manifest")
	}
	return nil
}

func (e *Engine) Plan(ctx context.Context) Report {
	r := Report{SchemaVersion: Schema, HostID: e.Config.HostID, ManifestSHA256: e.Digest, Operation: "plan", StartedAt: time.Now().UTC(), Items: []Item{}}
	add := func(kind, name, status, detail string) { r.Items = append(r.Items, Item{kind, name, status, detail}) }
	if err := e.inspectPlatform(); err != nil {
		add("platform", e.Config.Platform.ID, "blocked", err.Error())
		return finish(r)
	}
	add("platform", e.Config.Platform.ID+"/"+e.Config.Platform.VersionID+"/"+e.Config.Platform.Architecture, "present", "")
	// Read-only audit; a half-configured package database is never repaired as
	// an implicit installation fallback.
	if output, err := e.command(ctx, "dpkg", "--audit"); err != nil || strings.TrimSpace(output) != "" {
		add("packages", "dpkg-audit", "blocked", "package database needs explicit repair")
		return finish(r)
	}
	missing := []Package{}
	for _, pkg := range e.Config.Packages {
		output, err := e.command(ctx, "dpkg-query", "-W", "-f=${db:Status-Abbrev}\t${Version}\t${Architecture}\n", pkg.Name)
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 {
				add("package", pkg.Name, "blocked", "cannot inspect dpkg state")
				continue
			}
			add("package", pkg.Name, "missing", pkg.Version)
			missing = append(missing, pkg)
			continue
		}
		fields := strings.Split(strings.TrimSuffix(output, "\n"), "\t")
		if len(fields) != 3 || fields[0] != "ii " || fields[1] != pkg.Version || fields[2] != pkg.Architecture {
			add("package", pkg.Name, "blocked", "installed status/version/architecture differs; no automatic host-package upgrade/downgrade")
		} else {
			add("package", pkg.Name, "present", pkg.Version)
		}
	}
	if len(missing) > 0 {
		for _, pkg := range missing {
			if err := e.checkPackageArchive(ctx, pkg); err != nil {
				add("package-archive", pkg.Name, "blocked", err.Error())
			}
		}
		output, err := e.command(ctx, "apt-get", aptArguments(missing, true)...)
		if err != nil {
			add("packages", "apt-transaction", "blocked", "APT simulation failed; refresh the signed package index explicitly or correct pins")
		} else if err := validateTransaction(output, missing); err != nil {
			add("packages", "apt-transaction", "blocked", err.Error())
		} else {
			add("packages", "apt-transaction", "present", "all proposed changes match explicit missing-package pins")
		}
		if _, err := os.Lstat("/usr/sbin/policy-rc.d"); !errors.Is(err, os.ErrNotExist) {
			add("packages", "service-start-guard", "blocked", "existing/unreadable policy-rc.d requires explicit review before package installation")
		}
	}
	for _, account := range e.Config.Accounts {
		status, detail := e.accountStatus(ctx, account)
		add("account", account.Name, status, detail)
	}
	for _, dir := range e.Config.Directories {
		status, detail := inspectTarget(dir.Path, dir.Owner, true)
		add("directory", dir.Path, status, detail)
	}
	for _, file := range e.Config.Files {
		status, detail := e.fileStatus(file)
		add("file", file.Destination, status, detail)
	}
	// All absent application parents must be declared before any package write.
	declared := map[string]bool{}
	for _, dir := range e.Config.Directories {
		declared[dir.Path] = true
	}
	paths := []string{}
	for _, dir := range e.Config.Directories {
		paths = append(paths, dir.Path)
	}
	for _, file := range e.Config.Files {
		paths = append(paths, file.Destination)
	}
	for _, path := range paths {
		for parent := filepath.Dir(path); parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
			if _, err := os.Lstat(parent); errors.Is(err, os.ErrNotExist) && !declared[parent] {
				add("directory", parent, "blocked", "missing parent must be declared explicitly")
			}
		}
	}
	if _, err := os.Stat("/var/run/reboot-required"); err == nil {
		r.RebootRequired = true
	}
	return finish(r)
}

func (e *Engine) checkPackageArchive(ctx context.Context, pkg Package) error {
	metadata, err := e.command(ctx, "apt-cache", "show", pkg.Name+"="+pkg.Version)
	if err != nil {
		return fmt.Errorf("cannot inspect pinned archive metadata for %s", pkg.Name)
	}
	digest, err := packageDigest(metadata)
	if err != nil {
		return err
	}
	if digest != pkg.SHA256 {
		return fmt.Errorf("APT archive SHA256 differs from manifest for %s", pkg.Name)
	}
	return nil
}

func finish(r Report) Report {
	r.Result = "ready"
	for _, item := range r.Items {
		if item.Status == "missing" && r.Result == "ready" {
			r.Result = "changes-required"
		}
		if item.Status == "blocked" {
			r.Result = "blocked"
		}
	}
	r.FinishedAt = time.Now().UTC()
	return r
}
func inspectTarget(path string, owner Owner, directory bool) (string, string) {
	if err := checkParents(path); err != nil {
		return "blocked", err.Error()
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "missing", ""
	}
	if err != nil {
		return "blocked", err.Error()
	}
	if info.Mode()&(os.ModeSymlink|os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || info.IsDir() != directory || (!directory && !info.Mode().IsRegular()) {
		return "blocked", "existing path has wrong type, special bits or is symbolic"
	}
	m, _ := mode(owner.Mode)
	if info.Mode().Perm() != m {
		return "blocked", "existing permissions differ; ownership/mode are never silently rewritten"
	}
	uid, gid, err := fileOwner(info)
	if err != nil || uid != *owner.UID || gid != *owner.GID {
		return "blocked", "existing ownership differs; explicit migration required"
	}
	return "present", ""
}
func (e *Engine) fileStatus(file File) (string, string) {
	if file.Kind == "tool" || file.Kind == "unit" {
		if err := trustedAncestors(filepath.Dir(file.Destination)); err != nil {
			return "blocked", err.Error()
		}
	}
	status, detail := inspectTarget(file.Destination, file.Owner, false)
	if status == "blocked" {
		return status, detail
	}
	if status == "present" && file.Policy == "initialize-missing" {
		return "preserved", "existing local configuration retained; not replaced by a template"
	}
	if status == "present" {
		digest, err := hashFile(file.Destination, e.Config.Limits.FileBytes)
		if err != nil || digest != file.SHA256 {
			return "blocked", "installed immutable file differs from declared SHA256"
		}
		return "present", digest
	}
	digest, err := hashFile(file.Source, e.Config.Limits.FileBytes)
	if err != nil {
		return "blocked", err.Error()
	}
	if digest != file.SHA256 {
		return "blocked", "source artifact SHA256 differs"
	}
	return "missing", file.SHA256
}
func (e *Engine) accountStatus(ctx context.Context, a Account) (string, string) {
	group, gerr := e.command(ctx, "getent", "group", a.Name)
	if gerr == nil {
		fields := strings.Split(strings.TrimSpace(group), ":")
		if len(fields) < 3 || fields[2] != strconv.Itoa(a.GID) {
			return "blocked", "group GID differs"
		}
	}
	user, uerr := e.command(ctx, "getent", "passwd", a.Name)
	if uerr == nil {
		fields := strings.Split(strings.TrimSpace(user), ":")
		if len(fields) != 7 || fields[2] != strconv.Itoa(a.UID) || fields[3] != strconv.Itoa(a.GID) || fields[5] != a.Home || fields[6] != a.Shell || gerr != nil {
			return "blocked", "existing account differs from declared UID/GID/home/shell"
		}
		return "present", ""
	}
	for _, err := range []error{gerr, uerr} {
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 2 {
				return "blocked", "cannot inspect account database"
			}
		}
	}
	value, err := e.command(ctx, "getent", "passwd", strconv.Itoa(a.UID))
	if err == nil {
		return "blocked", "UID already belongs to another account"
	}
	if !missingAccount(err) {
		return "blocked", "cannot inspect numeric UID"
	}
	value, err = e.command(ctx, "getent", "group", strconv.Itoa(a.GID))
	if err == nil && !strings.HasPrefix(value, a.Name+":") {
		return "blocked", "GID already belongs to another group"
	}
	if err != nil && !missingAccount(err) {
		return "blocked", "cannot inspect numeric GID"
	}
	return "missing", ""
}

func missingAccount(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 2
}

func aptArguments(packages []Package, simulate bool) []string {
	args := []string{"--no-install-recommends", "--no-remove", "--no-upgrade", "-o", "APT::Get::AllowUnauthenticated=false", "-o", "Acquire::AllowInsecureRepositories=false", "-o", "Acquire::AllowDowngradeToInsecureRepositories=false", "-o", "Dpkg::Options::=--force-confold"}
	if simulate {
		args = append(args, "--simulate")
	} else {
		args = append(args, "--assume-yes")
	}
	args = append(args, "install")
	for _, pkg := range packages {
		args = append(args, pkg.Name+"="+pkg.Version)
	}
	return args
}

var aptInstall = regexp.MustCompile(`^Inst ([a-z0-9][a-z0-9+.-]*)(?::[a-z0-9]+)?(?: \[[^\]]+\])? \(([^ ]+)`)

func validateTransaction(output string, pins []Package) error {
	allowed := map[string]string{}
	for _, pkg := range pins {
		allowed[pkg.Name] = pkg.Version
	}
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "Remv ") {
			return errors.New("APT proposes a removal; transaction refused")
		}
		if !strings.HasPrefix(line, "Inst ") {
			continue
		}
		match := aptInstall.FindStringSubmatch(line)
		if len(match) != 3 || allowed[match[1]] != match[2] {
			return fmt.Errorf("APT proposes an unpinned dependency/version: %s; add the reviewed full dependency closure to the manifest", line)
		}
		if strings.Contains(strings.SplitN(line, "(", 2)[0], "[") {
			return errors.New("APT proposes replacing an installed package; explicit OS maintenance required")
		}
	}
	return nil
}
