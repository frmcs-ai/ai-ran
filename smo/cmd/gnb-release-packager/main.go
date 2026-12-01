// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Command gnb-release-packager creates deterministic role archives, SPDX SBOMs,
// provenance, cosign bundles and a BSS/OSS release manifest. It never builds
// source code itself: CI supplies reviewed per-role payload directories.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mmt/mmt-studio-gnb/smo/internal/softwarelifecycle"
)

const packageInputSchema = "mmt.release-package-input/v1"

type inputArtifact struct {
	Name             string `json:"name"`
	Role             string `json:"role"`
	PayloadDirectory string `json:"payloadDirectory"`
	ConfigSchema     string `json:"configSchema"`
	StateSchema      string `json:"stateSchema"`
	SourceCommit     string `json:"sourceCommit"`
	PatchSetSHA256   string `json:"patchSetSHA256"`
}

type packageInput struct {
	SchemaVersion     string                           `json:"schemaVersion"`
	ReleaseID         string                           `json:"releaseId"`
	Version           string                           `json:"version"`
	Product           string                           `json:"product"`
	CreatedBy         string                           `json:"createdBy"`
	Notes             string                           `json:"notes"`
	OutputDirectory   string                           `json:"outputDirectory"`
	ArtifactBaseURL   string                           `json:"artifactBaseURL"`
	SpecificationRoot string                           `json:"specificationRoot"`
	SyftPath          string                           `json:"syftPath"`
	CosignPath        string                           `json:"cosignPath"`
	CosignKeyFile     string                           `json:"cosignKeyFile"`
	Artifacts         []inputArtifact                  `json:"artifacts"`
	Specs             []softwarelifecycle.SpecEvidence `json:"specs"`
}

type provenance struct {
	SchemaVersion  string `json:"schemaVersion"`
	ArtifactName   string `json:"artifactName"`
	ArtifactDigest string `json:"artifactDigest"`
	SourceCommit   string `json:"sourceCommit"`
	PatchSetSHA256 string `json:"patchSetSHA256"`
	CreatedAt      string `json:"createdAt"`
	CreatedBy      string `json:"createdBy"`
}

func main() {
	configPath := flag.String("config", "", "absolute path to release-package input JSON")
	flag.Parse()
	if *configPath == "" {
		log.Fatal("-config is required")
	}
	input, err := loadInput(*configPath)
	if err != nil {
		log.Fatalf("release package input: %v", err)
	}
	manifest, err := buildRelease(input)
	if err != nil {
		log.Fatalf("build release: %v", err)
	}
	manifestPath := filepath.Join(input.OutputDirectory, "release-manifest.json")
	if err := writeJSONExclusive(manifestPath, manifest, 0o640); err != nil {
		log.Fatalf("write release manifest: %v", err)
	}
	log.Printf("release %s packaged at %s", manifest.ID, manifestPath)
}

func loadInput(filePath string) (packageInput, error) {
	var input packageInput
	if !filepath.IsAbs(filePath) {
		return input, errors.New("config path must be absolute")
	}
	if info, err := os.Lstat(filePath); err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return input, errors.New("config must be a regular non-symbolic-link file")
	}
	body, err := os.ReadFile(filePath)
	if err != nil {
		return input, err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return input, err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return input, errors.New("input must contain exactly one JSON document")
	}
	if input.SchemaVersion != packageInputSchema || input.ReleaseID == "" || input.Version == "" || input.Product == "" || strings.TrimSpace(input.CreatedBy) == "" || len(input.Artifacts) == 0 || len(input.Specs) == 0 {
		return input, errors.New("release identity, creator, artifacts and specs are required")
	}
	for name, value := range map[string]string{"outputDirectory": input.OutputDirectory, "specificationRoot": input.SpecificationRoot, "syftPath": input.SyftPath, "cosignPath": input.CosignPath, "cosignKeyFile": input.CosignKeyFile} {
		if !filepath.IsAbs(value) {
			return input, fmt.Errorf("%s must be absolute", name)
		}
	}
	parsed, err := url.Parse(input.ArtifactBaseURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return input, errors.New("artifactBaseURL must be an absolute HTTPS URL without credentials, query or fragment")
	}
	if err := ensureExecutable(input.SyftPath); err != nil {
		return input, fmt.Errorf("syftPath: %w", err)
	}
	if err := ensureExecutable(input.CosignPath); err != nil {
		return input, fmt.Errorf("cosignPath: %w", err)
	}
	if _, err := regularDigest(input.CosignKeyFile); err != nil {
		return input, fmt.Errorf("cosignKeyFile: %w", err)
	}
	if info, err := os.Lstat(input.OutputDirectory); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return input, errors.New("outputDirectory must be an existing non-symbolic-link directory")
	}
	if entries, err := os.ReadDir(input.OutputDirectory); err != nil || len(entries) != 0 {
		return input, errors.New("outputDirectory must be empty")
	}
	seen := map[string]bool{}
	for index, artifact := range input.Artifacts {
		if artifact.Name == "" || artifact.Role == "" || seen[artifact.Name] || !filepath.IsAbs(artifact.PayloadDirectory) || artifact.ConfigSchema == "" || artifact.StateSchema == "" || artifact.SourceCommit == "" || !validSHA256(artifact.PatchSetSHA256) {
			return input, fmt.Errorf("artifacts[%d] is incomplete, duplicated or not pinned", index)
		}
		seen[artifact.Name] = true
		if info, err := os.Lstat(artifact.PayloadDirectory); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return input, fmt.Errorf("artifacts[%d].payloadDirectory must be a regular directory", index)
		}
	}
	return input, nil
}

func buildRelease(input packageInput) (softwarelifecycle.ReleaseManifest, error) {
	created := time.Now().UTC().Format(time.RFC3339)
	manifest := softwarelifecycle.ReleaseManifest{SchemaVersion: softwarelifecycle.ReleaseManifestSchema, ID: input.ReleaseID, Version: input.Version, Product: input.Product, CreatedAt: created, CreatedBy: input.CreatedBy, Notes: input.Notes, Artifacts: []softwarelifecycle.Artifact{}, Specs: append([]softwarelifecycle.SpecEvidence(nil), input.Specs...)}
	for _, spec := range manifest.Specs {
		candidate := filepath.Join(input.SpecificationRoot, filepath.FromSlash(spec.RepoPath))
		digest, err := regularDigest(candidate)
		if err != nil || "sha256:"+digest != spec.SHA256 {
			return manifest, fmt.Errorf("local specification %s does not match its pin", spec.RepoPath)
		}
	}
	for _, item := range input.Artifacts {
		archiveName := item.Name + "-" + input.Version + ".tar.gz"
		archivePath := filepath.Join(input.OutputDirectory, archiveName)
		if err := deterministicTarGzip(item.PayloadDirectory, archivePath); err != nil {
			return manifest, fmt.Errorf("archive %s: %w", item.Name, err)
		}
		digest, _ := regularDigest(archivePath)
		pinnedDigest := "sha256:" + digest
		sbomName := archiveName + ".spdx.json"
		sbomPath := filepath.Join(input.OutputDirectory, sbomName)
		if err := run(input.SyftPath, "scan", "dir:"+item.PayloadDirectory, "-o", "spdx-json="+sbomPath); err != nil {
			return manifest, fmt.Errorf("SBOM %s: %w", item.Name, err)
		}
		sbomDigest, err := regularDigest(sbomPath)
		if err != nil {
			return manifest, err
		}
		if err := os.Chmod(sbomPath, 0o640); err != nil {
			return manifest, err
		}
		provenanceName := archiveName + ".provenance.json"
		provenancePath := filepath.Join(input.OutputDirectory, provenanceName)
		if err := writeJSONExclusive(provenancePath, provenance{SchemaVersion: "mmt.release-provenance/v1", ArtifactName: item.Name, ArtifactDigest: pinnedDigest, SourceCommit: item.SourceCommit, PatchSetSHA256: item.PatchSetSHA256, CreatedAt: created, CreatedBy: input.CreatedBy}, 0o640); err != nil {
			return manifest, err
		}
		provenanceDigest, _ := regularDigest(provenancePath)
		bundleName := archiveName + ".cosign.bundle"
		bundlePath := filepath.Join(input.OutputDirectory, bundleName)
		if err := run(input.CosignPath, "sign-blob", "--yes", "--key", input.CosignKeyFile, "--bundle", bundlePath, archivePath); err != nil {
			return manifest, fmt.Errorf("sign %s: %w", item.Name, err)
		}
		bundleDigest, err := regularDigest(bundlePath)
		if err != nil {
			return manifest, err
		}
		if err := os.Chmod(bundlePath, 0o640); err != nil {
			return manifest, err
		}
		manifest.Artifacts = append(manifest.Artifacts, softwarelifecycle.Artifact{Name: item.Name, Role: item.Role, Kind: "archive", URI: joinURL(input.ArtifactBaseURL, archiveName), Digest: pinnedDigest, Signature: softwarelifecycle.SignatureRef{Kind: "cosign-bundle", URI: joinURL(input.ArtifactBaseURL, bundleName), SHA256: "sha256:" + bundleDigest}, SBOM: softwarelifecycle.EvidenceRef{URI: joinURL(input.ArtifactBaseURL, sbomName), SHA256: "sha256:" + sbomDigest}, Provenance: softwarelifecycle.EvidenceRef{URI: joinURL(input.ArtifactBaseURL, provenanceName), SHA256: "sha256:" + provenanceDigest}, ConfigSchema: item.ConfigSchema, StateSchema: item.StateSchema, SourceCommit: item.SourceCommit, PatchSetSHA256: item.PatchSetSHA256})
	}
	if err := manifest.Validate(); err != nil {
		return manifest, err
	}
	return manifest, nil
}

func deterministicTarGzip(source, destination string) error {
	entries := []string{}
	err := filepath.WalkDir(source, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == source {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) {
			return fmt.Errorf("payload contains forbidden entry %s", path)
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		entries = append(entries, relative)
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(entries)
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	zipped := gzip.NewWriter(output)
	zipped.Header.ModTime = time.Unix(0, 0)
	zipped.Header.OS = 255
	writer := tar.NewWriter(zipped)
	complete := false
	defer func() {
		if !complete {
			_ = writer.Close()
			_ = zipped.Close()
			_ = output.Close()
			_ = os.Remove(destination)
		}
	}()
	for _, relative := range entries {
		full := filepath.Join(source, relative)
		info, err := os.Lstat(full)
		if err != nil {
			return err
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(relative)
		header.ModTime, header.AccessTime, header.ChangeTime = time.Unix(0, 0), time.Time{}, time.Time{}
		header.Uid, header.Gid, header.Uname, header.Gname = 0, 0, "", ""
		if err := writer.WriteHeader(header); err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			file, err := os.Open(full)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(writer, file)
			closeErr := file.Close()
			if err := errors.Join(copyErr, closeErr); err != nil {
				return err
			}
		}
	}
	err = errors.Join(writer.Close(), zipped.Close(), output.Sync(), output.Close())
	complete = err == nil
	return err
}

func writeJSONExclusive(path string, value any, mode os.FileMode) error {
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(body)
	syncErr := file.Sync()
	closeErr := file.Close()
	return errors.Join(writeErr, syncErr, closeErr)
}
func regularDigest(path string) (string, error) {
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
func ensureExecutable(path string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o111 == 0 {
		return errors.New("path must be an executable regular non-symbolic-link file")
	}
	return nil
}
func run(path string, arguments ...string) error {
	output, err := exec.Command(path, arguments...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}
func joinURL(base, name string) string {
	return strings.TrimRight(base, "/") + "/" + url.PathEscape(name)
}

func validSHA256(value string) bool {
	if !strings.HasPrefix(value, "sha256:") || len(value) != 71 {
		return false
	}
	_, err := hex.DecodeString(strings.TrimPrefix(value, "sha256:"))
	return err == nil && strings.ToLower(value) == value
}
