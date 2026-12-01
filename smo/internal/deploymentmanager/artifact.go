// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// ArtifactStore materializes NF deployment package artifacts from the
// artifact repository the configuration names. Each artifact is fetched,
// verified against its digest, and unpacked under
// Directory/<artifactName>/<sha256>/; an already unpacked artifact is
// reused without a fetch.
type ArtifactStore struct {
	Directory string
	HTTP      *http.Client
}

// Materialize returns the directory holding the unpacked artifact.
func (s ArtifactStore) Materialize(ctx context.Context, repositoryURL, artifactName, sha256 string) (string, error) {
	if !filepath.IsAbs(s.Directory) {
		return "", errors.New("artifact store directory must be absolute")
	}
	if artifactName == "" || strings.ContainsAny(artifactName, "/\\") || !shaPattern.MatchString(sha256) {
		return "", errors.New("artifact name must be a single path segment and the digest a lower-case SHA-256")
	}
	target := filepath.Join(s.Directory, artifactName, sha256)
	if _, err := os.Stat(filepath.Join(target, PackageManifestFile)); err == nil {
		return target, nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return "", err
	}
	work, err := os.MkdirTemp(filepath.Dir(target), ".fetch-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	archive := filepath.Join(work, artifactName)
	if err := s.fetch(ctx, repositoryURL, artifactName, archive); err != nil {
		return "", err
	}
	digest, err := FileSHA256(archive)
	if err != nil {
		return "", err
	}
	if digest != sha256 {
		return "", fmt.Errorf("artifact %s digest %s does not match the declared %s", artifactName, digest, sha256)
	}
	unpacked := filepath.Join(work, "unpacked")
	if err := os.Mkdir(unpacked, 0o750); err != nil {
		return "", err
	}
	if err := ExtractTarGzip(archive, unpacked); err != nil {
		return "", fmt.Errorf("artifact %s: %w", artifactName, err)
	}
	if _, err := os.Stat(filepath.Join(unpacked, PackageManifestFile)); err != nil {
		return "", fmt.Errorf("artifact %s carries no %s at its root", artifactName, PackageManifestFile)
	}
	if err := os.Rename(unpacked, target); err != nil {
		return "", err
	}
	return target, nil
}

// fetch copies the artifact from the repository: file:// (a local
// repository directory), https://, or http:// toward an explicit numeric
// loopback address only.
func (s ArtifactStore) fetch(ctx context.Context, repositoryURL, artifactName, destination string) error {
	base, err := url.Parse(repositoryURL)
	if err != nil {
		return fmt.Errorf("artifactRepositoryUrl: %w", err)
	}
	switch base.Scheme {
	case "file":
		if base.Host != "" && base.Host != "localhost" {
			return errors.New("file artifact repositories must be local")
		}
		source := filepath.Join(filepath.FromSlash(base.Path), artifactName)
		in, err := os.Open(source)
		if err != nil {
			return fmt.Errorf("artifact %s: %w", artifactName, err)
		}
		defer in.Close()
		return writeExclusive(destination, in)
	case "https", "http":
		if base.Scheme == "http" {
			ip := net.ParseIP(base.Hostname())
			if ip == nil || !ip.IsLoopback() {
				return errors.New("plaintext artifact repositories must be explicit numeric loopback addresses")
			}
		}
		if s.HTTP == nil {
			return errors.New("artifact store has no HTTP client")
		}
		location := *base
		location.Path = path.Join(location.Path, artifactName)
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, location.String(), nil)
		if err != nil {
			return err
		}
		response, err := s.HTTP.Do(request)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("artifact repository returned HTTP %d for %s", response.StatusCode, artifactName)
		}
		return writeExclusive(destination, response.Body)
	default:
		return fmt.Errorf("artifactRepositoryUrl scheme %q is not supported (file, https, loopback http)", base.Scheme)
	}
}

func writeExclusive(destination string, in io.Reader) error {
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	syncErr := out.Sync()
	closeErr := out.Close()
	return errors.Join(copyErr, syncErr, closeErr)
}
