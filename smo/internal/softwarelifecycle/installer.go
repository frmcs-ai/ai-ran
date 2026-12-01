// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package softwarelifecycle

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/observability"
)

type ComponentSnapshot struct {
	Role           string            `json:"role"`
	PreviousTarget string            `json:"previousTarget"`
	ConfigDigests  map[string]string `json:"configDigests"`
}

type Installer interface {
	Preflight(context.Context, ReleaseManifest) error
	Snapshot(context.Context, ReleaseManifest) ([]ComponentSnapshot, error)
	Stage(context.Context, ReleaseManifest) error
	Activate(context.Context, ReleaseManifest) ([]InstalledComponent, error)
	Rollback(context.Context, ReleaseManifest, []ComponentSnapshot) error
	Observe(context.Context, GatePolicy) (GateObservation, error)
}

type UnitManager interface {
	Stop(context.Context, string) error
	Start(context.Context, string) error
	Active(context.Context, string) (bool, error)
}

type systemdUnits struct{ path string }

func (s systemdUnits) Stop(ctx context.Context, unit string) error {
	return runFixed(ctx, s.path, "stop", unit)
}
func (s systemdUnits) Start(ctx context.Context, unit string) error {
	return runFixed(ctx, s.path, "start", unit)
}
func (s systemdUnits) Active(ctx context.Context, unit string) (bool, error) {
	command := exec.CommandContext(ctx, s.path, "is-active", "--quiet", unit)
	err := command.Run()
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 3 {
		return false, nil
	}
	return false, err
}

type FilesystemInstaller struct {
	policy        AgentPolicy
	probeInterval time.Duration
	units         UnitManager
	http          *http.Client
}

func NewFilesystemInstaller(loaded LoadedAgentPolicy) (*FilesystemInstaller, error) {
	for name, executable := range map[string]string{"systemctl": loaded.Policy.SystemctlPath, "openssl": loaded.Policy.OpenSSLPath, "cosign": loaded.Policy.CosignPath, "aws": loaded.Policy.AWSCLIPath} {
		info, err := os.Lstat(executable)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o111 == 0 {
			return nil, fmt.Errorf("%s executable must be a regular executable non-symbolic-link file", name)
		}
	}
	for name, trustFile := range map[string]string{"cosign public key": loaded.Policy.CosignPublicKeyFile, "CMS CA": loaded.Policy.CMSCAFile} {
		if _, err := hashRegularFile(trustFile); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	if info, err := os.Lstat(loaded.Policy.SpecificationRoot); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("specificationRoot must be an existing non-symbolic-link directory")
	}
	transport := &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}, DisableCompression: true}
	return &FilesystemInstaller{policy: loaded.Policy, probeInterval: loaded.ProbeInterval, units: systemdUnits{path: loaded.Policy.SystemctlPath}, http: &http.Client{Timeout: loaded.RequestTimeout, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("release downloads and probes do not follow redirects")
	}}}, nil
}

func (i *FilesystemInstaller) Preflight(ctx context.Context, manifest ReleaseManifest) error {
	if err := manifest.Validate(); err != nil {
		return err
	}
	if err := ensureDirectory(i.policy.WorkRoot, 0o700); err != nil {
		return fmt.Errorf("work root: %w", err)
	}
	byRole := i.componentsByRole()
	selected := 0
	for _, artifact := range manifest.Artifacts {
		component, ok := byRole[artifact.Role]
		if !ok {
			return fmt.Errorf("manifest role %s is not assigned to this host; partial compatibility sets are forbidden", artifact.Role)
		}
		selected++
		if artifact.Kind != component.ArtifactKind {
			return fmt.Errorf("role %s requires artifact kind %s", artifact.Role, component.ArtifactKind)
		}
		if !contains(component.AcceptedConfigSchemas, artifact.ConfigSchema) || !contains(component.AcceptedStateSchemas, artifact.StateSchema) {
			return fmt.Errorf("role %s artifact config/state schema is not accepted by local policy", artifact.Role)
		}
		if err := ensureDirectory(component.SlotsRoot, 0o750); err != nil {
			return fmt.Errorf("role %s slots: %w", artifact.Role, err)
		}
		if err := ensureDirectory(filepath.Dir(component.CurrentLink), 0o750); err != nil {
			return fmt.Errorf("role %s current-link parent: %w", artifact.Role, err)
		}
		for _, protected := range append(append([]string{}, component.ConfigPaths...), component.StatePaths...) {
			if pathOverlaps(protected, component.SlotsRoot) {
				return fmt.Errorf("role %s release slots overlap protected path %s", artifact.Role, protected)
			}
		}
	}
	if selected == 0 {
		return errors.New("manifest contains no artifact assigned to this host")
	}
	for _, spec := range manifest.Specs {
		candidate := filepath.Join(i.policy.SpecificationRoot, filepath.FromSlash(spec.RepoPath))
		if !pathOverlaps(i.policy.SpecificationRoot, candidate) {
			return errors.New("specification evidence escapes the configured local root")
		}
		digest, err := hashRegularFile(candidate)
		if err != nil || "sha256:"+digest != spec.SHA256 {
			return fmt.Errorf("local specification evidence %s failed its pinned SHA-256", spec.RepoPath)
		}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		return nil
	}
}

func (i *FilesystemInstaller) Snapshot(_ context.Context, manifest ReleaseManifest) ([]ComponentSnapshot, error) {
	byRole := i.componentsByRole()
	snapshots := []ComponentSnapshot{}
	for _, artifact := range manifest.Artifacts {
		component, ok := byRole[artifact.Role]
		if !ok {
			continue
		}
		previous := ""
		if target, err := os.Readlink(component.CurrentLink); err == nil {
			previous = target
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read current link for %s: %w", artifact.Role, err)
		}
		digests := map[string]string{}
		for _, configPath := range component.ConfigPaths {
			digest, err := hashRegularFile(configPath)
			if err != nil {
				return nil, fmt.Errorf("snapshot protected config %s: %w", configPath, err)
			}
			digests[configPath] = digest
		}
		snapshots = append(snapshots, ComponentSnapshot{Role: artifact.Role, PreviousTarget: previous, ConfigDigests: digests})
	}
	return snapshots, nil
}

func (i *FilesystemInstaller) Stage(ctx context.Context, manifest ReleaseManifest) error {
	byRole := i.componentsByRole()
	for _, artifact := range manifest.Artifacts {
		component, ok := byRole[artifact.Role]
		if !ok {
			continue
		}
		slot := filepath.Join(component.SlotsRoot, manifest.ID)
		if info, err := os.Lstat(slot); err == nil {
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("existing slot for %s is not a regular directory", artifact.Role)
			}
			marker, markerErr := os.ReadFile(filepath.Join(slot, ".mmt-artifact-digest"))
			if markerErr != nil || strings.TrimSpace(string(marker)) != artifact.Digest {
				return fmt.Errorf("existing immutable slot for %s has a different digest", artifact.Role)
			}
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		work, err := os.MkdirTemp(i.policy.WorkRoot, ".release-stage-*")
		if err != nil {
			return err
		}
		func() { defer os.RemoveAll(work); err = i.stageArtifact(ctx, artifact, component, manifest.ID, work) }()
		if err != nil {
			return fmt.Errorf("stage %s: %w", artifact.Role, err)
		}
	}
	return nil
}

func (i *FilesystemInstaller) stageArtifact(ctx context.Context, artifact Artifact, component ComponentPolicy, manifestID, work string) error {
	if artifact.Kind != "archive" || component.ArchiveFormat != "tar-gzip" {
		return errors.New("local agent v1 accepts only explicitly configured tar-gzip archives")
	}
	archivePath := filepath.Join(work, "artifact.tar.gz")
	if err := i.fetch(ctx, artifact.URI, archivePath); err != nil {
		return err
	}
	if digest, err := hashRegularFile(archivePath); err != nil || "sha256:"+digest != artifact.Digest {
		return errors.New("artifact archive failed its pinned SHA-256")
	}
	type evidenceItem struct {
		ref  EvidenceRef
		path string
	}
	evidence := []evidenceItem{{EvidenceRef{URI: artifact.Signature.URI, SHA256: artifact.Signature.SHA256}, filepath.Join(work, "signature")}, {artifact.SBOM, filepath.Join(work, "sbom")}, {artifact.Provenance, filepath.Join(work, "provenance")}}
	for _, item := range evidence {
		if err := i.fetch(ctx, item.ref.URI, item.path); err != nil {
			return err
		}
		digest, err := hashRegularFile(item.path)
		if err != nil || "sha256:"+digest != item.ref.SHA256 {
			return errors.New("release evidence failed its pinned SHA-256")
		}
	}
	switch artifact.Signature.Kind {
	case "cosign-bundle":
		if err := runFixed(ctx, i.policy.CosignPath, "verify-blob", "--key", i.policy.CosignPublicKeyFile, "--bundle", evidence[0].path, archivePath); err != nil {
			return fmt.Errorf("cosign verification: %w", err)
		}
	case "cms-detached":
		if err := runFixed(ctx, i.policy.OpenSSLPath, "cms", "-verify", "-binary", "-inform", "DER", "-in", evidence[0].path, "-content", archivePath, "-CAfile", i.policy.CMSCAFile, "-purpose", "any", "-out", os.DevNull); err != nil {
			return fmt.Errorf("CMS verification: %w", err)
		}
	default:
		return errors.New("unsupported signature kind")
	}
	extracted := filepath.Join(work, "payload")
	if err := os.Mkdir(extracted, 0o750); err != nil {
		return err
	}
	if err := extractTarGzip(archivePath, extracted); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(extracted, ".mmt-artifact-digest"), []byte(artifact.Digest+"\n"), 0o440); err != nil {
		return err
	}
	destination := filepath.Join(component.SlotsRoot, manifestID)
	if err := os.Rename(extracted, destination); err != nil {
		return err
	}
	return syncDirectory(component.SlotsRoot)
}

func (i *FilesystemInstaller) Activate(ctx context.Context, manifest ReleaseManifest) ([]InstalledComponent, error) {
	byRole := i.componentsByRole()
	selected := []struct {
		artifact Artifact
		policy   ComponentPolicy
	}{}
	for _, artifact := range manifest.Artifacts {
		if policy, ok := byRole[artifact.Role]; ok {
			selected = append(selected, struct {
				artifact Artifact
				policy   ComponentPolicy
			}{artifact, policy})
		}
	}
	sort.SliceStable(selected, func(a, b int) bool { return selected[a].policy.ActivationOrder < selected[b].policy.ActivationOrder })
	installed := []InstalledComponent{}
	for _, item := range selected {
		if err := i.units.Stop(ctx, item.policy.ServiceUnit); err != nil {
			return installed, fmt.Errorf("stop %s: %w", item.policy.Role, err)
		}
		if err := replaceSymlink(item.policy.CurrentLink, filepath.Join(item.policy.SlotsRoot, manifest.ID)); err != nil {
			return installed, fmt.Errorf("activate %s: %w", item.policy.Role, err)
		}
		if err := i.units.Start(ctx, item.policy.ServiceUnit); err != nil {
			return installed, fmt.Errorf("start %s: %w", item.policy.Role, err)
		}
		healthTimeout, _ := time.ParseDuration(item.policy.HealthTimeout)
		if err := i.waitComponentHealthy(ctx, item.policy, healthTimeout); err != nil {
			return installed, fmt.Errorf("health %s: %w", item.policy.Role, err)
		}
		installed = append(installed, InstalledComponent{Role: item.artifact.Role, Version: manifest.Version, Digest: item.artifact.Digest})
	}
	return installed, nil
}

func (i *FilesystemInstaller) Rollback(ctx context.Context, manifest ReleaseManifest, snapshots []ComponentSnapshot) error {
	byRole := i.componentsByRole()
	snapshotsByRole := map[string]ComponentSnapshot{}
	for _, snapshot := range snapshots {
		snapshotsByRole[snapshot.Role] = snapshot
	}
	roles := make([]ComponentPolicy, 0, len(snapshots))
	for role := range snapshotsByRole {
		roles = append(roles, byRole[role])
	}
	sort.SliceStable(roles, func(a, b int) bool { return roles[a].ActivationOrder > roles[b].ActivationOrder })
	var failures []error
	for _, component := range roles {
		snapshot := snapshotsByRole[component.Role]
		for configPath, expected := range snapshot.ConfigDigests {
			observed, err := hashRegularFile(configPath)
			if err != nil || observed != expected {
				failures = append(failures, fmt.Errorf("protected configuration %s changed during release", configPath))
			}
		}
		if err := i.units.Stop(ctx, component.ServiceUnit); err != nil {
			failures = append(failures, err)
			continue
		}
		if snapshot.PreviousTarget == "" {
			if err := os.Remove(component.CurrentLink); err != nil && !errors.Is(err, os.ErrNotExist) {
				failures = append(failures, err)
			}
		} else if err := replaceSymlink(component.CurrentLink, snapshot.PreviousTarget); err != nil {
			failures = append(failures, err)
			continue
		}
		if snapshot.PreviousTarget != "" {
			if err := i.units.Start(ctx, component.ServiceUnit); err != nil {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}

func (i *FilesystemInstaller) Observe(ctx context.Context, gates GatePolicy) (GateObservation, error) {
	worst := GateObservation{SchemaVersion: GateObservationSchema, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Healthy: true}
	probes := map[string]GateProbePolicy{}
	for _, probe := range i.policy.GateProbes {
		probes[probe.Interface] = probe
	}
	for _, required := range gates.Interfaces {
		policy, ok := probes[required]
		if !ok {
			return worst, fmt.Errorf("required interface gate %q is not configured", required)
		}
		observation, err := i.probe(ctx, policy)
		if err != nil {
			return worst, err
		}
		if observation.Interface != required || !observation.Healthy {
			return observation, fmt.Errorf("interface gate %s is unhealthy", required)
		}
		if observation.ErrorRate > worst.ErrorRate {
			worst.ErrorRate = observation.ErrorRate
		}
		if observation.ActiveFaults > worst.ActiveFaults {
			worst.ActiveFaults = observation.ActiveFaults
		}
	}
	if gates.RequireOneUE {
		observation, err := i.probe(ctx, i.policy.OneUEProbe)
		if err != nil {
			return worst, err
		}
		if !observation.Healthy || observation.ActiveUEs < 1 {
			return observation, errors.New("one-UE gate is not satisfied")
		}
		worst.ActiveUEs = observation.ActiveUEs
		if observation.ErrorRate > worst.ErrorRate {
			worst.ErrorRate = observation.ErrorRate
		}
		if observation.ActiveFaults > worst.ActiveFaults {
			worst.ActiveFaults = observation.ActiveFaults
		}
	}
	if worst.ErrorRate > gates.MaxErrorRate || worst.ActiveFaults > gates.MaxActiveFaults {
		worst.Healthy = false
		return worst, errors.New("error-rate or active-fault gate exceeded")
	}
	return worst, nil
}

func (i *FilesystemInstaller) componentsByRole() map[string]ComponentPolicy {
	out := map[string]ComponentPolicy{}
	for _, component := range i.policy.Components {
		out[component.Role] = component
	}
	return out
}

func (i *FilesystemInstaller) fetch(ctx context.Context, rawURI, destination string) error {
	parsed, err := url.Parse(rawURI)
	if err != nil {
		return err
	}
	switch parsed.Scheme {
	case "https", "http":
		if parsed.Scheme == "http" {
			ip := net.ParseIP(parsed.Hostname())
			if !i.policy.AllowLoopbackHTTP || ip == nil || !ip.IsLoopback() {
				return errors.New("plaintext artifact fetch is restricted to explicit numeric loopback")
			}
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURI, nil)
		if err != nil {
			return err
		}
		response, err := i.http.Do(request)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("artifact source returned HTTP %d", response.StatusCode)
		}
		file, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(file, response.Body)
		syncErr := file.Sync()
		closeErr := file.Close()
		return errors.Join(copyErr, syncErr, closeErr)
	case "s3":
		return runFixed(ctx, i.policy.AWSCLIPath, "s3", "cp", "--only-show-errors", rawURI, destination)
	default:
		return fmt.Errorf("local release agent does not fetch %s evidence", parsed.Scheme)
	}
}

func (i *FilesystemInstaller) probe(ctx context.Context, policy GateProbePolicy) (GateObservation, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, policy.URL, nil)
	if err != nil {
		return GateObservation{}, err
	}
	request.Header.Set("Accept", "application/json")
	if policy.BearerTokenFile != "" {
		token, err := loadToken(policy.BearerTokenFile)
		if err != nil {
			return GateObservation{}, err
		}
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := i.http.Do(request)
	if err != nil {
		return GateObservation{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return GateObservation{}, fmt.Errorf("gate probe returned HTTP %d", response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, i.policy.ProbeMaxBytes+1))
	if err != nil {
		return GateObservation{}, err
	}
	if int64(len(raw)) > i.policy.ProbeMaxBytes {
		return GateObservation{}, errors.New("gate response exceeds configured bound")
	}
	var observation GateObservation
	if err := strictDecode(raw, &observation); err == nil && observation.SchemaVersion == GateObservationSchema {
		if observation.ObservedAt == "" || observation.ErrorRate < 0 || observation.ErrorRate > 1 || observation.ActiveFaults < 0 || observation.ActiveUEs < 0 {
			return observation, errors.New("gate observation is incomplete or invalid")
		}
		if observation.Interface == "" {
			observation.Interface = policy.Interface
		}
		return observation, nil
	}
	var document observability.Document
	if err := strictDecode(raw, &document); err != nil {
		return observation, err
	}
	if err := document.Validate(); err != nil {
		return observation, err
	}
	observation = GateObservation{SchemaVersion: GateObservationSchema, ObservedAt: document.GeneratedAt.UTC().Format(time.RFC3339Nano), Healthy: document.Health.Healthy, Interface: policy.Interface, ActiveFaults: len(document.Faults)}
	metrics := map[string]float64{}
	for _, metric := range document.KPIs {
		metrics[metric.Name] = metric.Value
	}
	if policy.ActiveUEKPI != "" {
		observation.ActiveUEs = int(metrics[policy.ActiveUEKPI])
	}
	var errorsTotal, trafficTotal float64
	for _, name := range policy.ErrorCounterKPIs {
		value, ok := metrics[name]
		if !ok {
			return observation, fmt.Errorf("configured error counter KPI %q is absent", name)
		}
		errorsTotal += value
	}
	for _, name := range policy.TrafficCounterKPIs {
		value, ok := metrics[name]
		if !ok {
			return observation, fmt.Errorf("configured traffic counter KPI %q is absent", name)
		}
		trafficTotal += value
	}
	if trafficTotal < 1 {
		trafficTotal = 1
	}
	observation.ErrorRate = errorsTotal / trafficTotal
	for name, minimum := range policy.RequiredMinimumKPIs {
		value, ok := metrics[name]
		if !ok || value < minimum {
			observation.Healthy = false
			return observation, fmt.Errorf("required KPI %s=%v is below configured minimum %v", name, value, minimum)
		}
	}
	return observation, nil
}

func (i *FilesystemInstaller) waitHealthy(ctx context.Context, policy GateProbePolicy, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		observation, err := i.probe(ctx, policy)
		if err == nil && observation.Healthy {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return err
			}
			return errors.New("component health deadline exceeded")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(i.probeInterval):
		}
	}
}
func (i *FilesystemInstaller) waitComponentHealthy(ctx context.Context, component ComponentPolicy, timeout time.Duration) error {
	if component.HealthMode == "http" {
		return i.waitHealthy(ctx, GateProbePolicy{URL: component.HealthURL, BearerTokenFile: component.HealthBearerTokenFile}, timeout)
	}
	deadline := time.Now().Add(timeout)
	for {
		active, err := i.units.Active(ctx, component.ServiceUnit)
		if err == nil && active {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return err
			}
			return errors.New("systemd unit did not become active")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(i.probeInterval):
		}
	}
}

func extractTarGzip(archivePath, destination string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer compressed.Close()
	reader := tar.NewReader(compressed)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		clean := filepath.Clean(filepath.FromSlash(header.Name))
		if clean == "." || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return errors.New("archive contains an unsafe path")
		}
		target := filepath.Join(destination, clean)
		if !pathOverlaps(destination, target) {
			return errors.New("archive entry escapes destination")
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o750); err != nil {
				return err
			}
		case tar.TypeReg:
			if header.Size < 0 {
				return errors.New("archive contains invalid file size")
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, os.FileMode(header.Mode)&0o750)
			if err != nil {
				return err
			}
			_, copyErr := io.CopyN(out, reader, header.Size)
			syncErr := out.Sync()
			closeErr := out.Close()
			if err := errors.Join(copyErr, syncErr, closeErr); err != nil {
				return err
			}
		default:
			return fmt.Errorf("archive entry %q uses forbidden type %d", header.Name, header.Typeflag)
		}
	}
	return nil
}

func replaceSymlink(link, target string) error {
	info, err := os.Lstat(target)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("release target must be a regular directory")
	}
	parent := filepath.Dir(link)
	temporary := filepath.Join(parent, ".current-"+fmt.Sprint(time.Now().UnixNano()))
	if err := os.Symlink(target, temporary); err != nil {
		return err
	}
	defer os.Remove(temporary)
	if err := os.Rename(temporary, link); err == nil {
		return syncDirectory(parent)
	}
	if err := os.Remove(link); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(temporary, link); err != nil {
		return err
	}
	return syncDirectory(parent)
}

func ensureDirectory(directory string, mode os.FileMode) error {
	info, err := os.Lstat(directory)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(directory, mode); err != nil {
			return err
		}
		info, err = os.Lstat(directory)
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("path must be a non-symbolic-link directory")
	}
	return nil
}
func hashRegularFile(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("path must be a regular non-symbolic-link file")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	err = directory.Sync()
	if runtime.GOOS == "windows" && errors.Is(err, os.ErrPermission) {
		return nil
	}
	return err
}
func runFixed(ctx context.Context, executable string, arguments ...string) error {
	output, err := exec.CommandContext(ctx, executable, arguments...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", filepath.Base(executable), err, strings.TrimSpace(string(output)))
	}
	return nil
}
