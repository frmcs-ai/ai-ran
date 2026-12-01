// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package hostinstall

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Lock resolves an explicitly requested builder seed against the builder's
// configured APT repositories. Only this build-time operation accepts "resolve".
// The installer never chooses a candidate version or reads an unpinned seed.
// Run on a disposable builder with the SAME Ubuntu release/architecture and
// reviewed repository snapshot as the target baseline, not on the target NF host.
func (e *Engine) Lock(ctx context.Context) (Config, error) {
	c := e.Config
	if e.Runner == nil {
		e.Runner = Executor{}
	}
	if err := e.inspectPlatform(); err != nil {
		return c, err
	}
	// Validate the complete shape before executing tools, using syntactically
	// valid stand-ins only for explicitly resolvable version/digest seed fields.
	shape := c
	shape.Packages = append([]Package{}, c.Packages...)
	shape.Files = append([]File{}, c.Files...)
	for i := range shape.Packages {
		if shape.Packages[i].Version == "resolve" {
			shape.Packages[i].Version = "0"
		}
		if shape.Packages[i].SHA256 == "resolve" {
			shape.Packages[i].SHA256 = strings.Repeat("0", 64)
		}
	}
	for i := range shape.Files {
		if shape.Files[i].SHA256 == "resolve" {
			shape.Files[i].SHA256 = strings.Repeat("0", 64)
		}
	}
	if err := shape.Validate(); err != nil {
		return c, err
	}
	c.Packages = append([]Package{}, c.Packages...)
	c.Files = append([]File{}, c.Files...)
	for i, pkg := range c.Packages {
		if pkg.Version == "resolve" {
			output, err := e.command(ctx, "apt-cache", "policy", pkg.Name)
			if err != nil {
				return c, fmt.Errorf("inspect candidate %s: %w", pkg.Name, err)
			}
			candidate := ""
			for _, line := range strings.Split(output, "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "Candidate:") {
					candidate = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "Candidate:"))
				}
			}
			if !versionPattern.MatchString(candidate) {
				return c, fmt.Errorf("no candidate for package %s in reviewed repository metadata", pkg.Name)
			}
			c.Packages[i].Version = candidate
		}
	}
	// Empty installed-status input makes dependencies explicit even when the
	// builder already has them. No installation or repository update occurs.
	args := append([]string{"-o", "Dir::State::status=/dev/null"}, aptArguments(c.Packages, true)...)
	output, err := e.command(ctx, "apt-get", args...)
	if err != nil {
		return c, errors.New("cannot resolve complete dependency closure from selected repository metadata")
	}
	byName := map[string]Package{}
	seen := map[string]bool{}
	for _, pkg := range c.Packages {
		byName[pkg.Name] = pkg
	}
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "Remv ") {
			return c, errors.New("unexpected removal in dependency closure")
		}
		if !strings.HasPrefix(line, "Inst ") {
			continue
		}
		match := aptInstall.FindStringSubmatch(line)
		if len(match) != 3 || !versionPattern.MatchString(match[2]) {
			return c, errors.New("unrecognized dependency transaction; refusing a partial lock")
		}
		pkg, exists := byName[match[1]]
		if exists && pkg.Version != match[2] {
			return c, fmt.Errorf("dependency solver changed explicit package pin %s", pkg.Name)
		}
		if !exists {
			pkg = Package{Role: c.DependencyRole, Name: match[1], Version: match[2], Architecture: c.Platform.Architecture, SHA256: "resolve"}
		}
		metadata, err := e.command(ctx, "apt-cache", "show", pkg.Name+"="+pkg.Version)
		if err != nil {
			return c, err
		}
		architectures := map[string]bool{}
		for _, field := range strings.Split(metadata, "\n") {
			if strings.HasPrefix(field, "Architecture:") {
				architectures[strings.TrimSpace(strings.TrimPrefix(field, "Architecture:"))] = true
			}
		}
		if len(architectures) != 1 {
			return c, fmt.Errorf("ambiguous package architecture: %s", pkg.Name)
		}
		for arch := range architectures {
			pkg.Architecture = arch
		}
		digest, err := packageDigest(metadata)
		if err != nil {
			return c, fmt.Errorf("package %s: %w", pkg.Name, err)
		}
		if pkg.SHA256 != "resolve" && pkg.SHA256 != digest {
			return c, fmt.Errorf("package archive digest changed: %s", pkg.Name)
		}
		pkg.SHA256 = digest
		byName[pkg.Name] = pkg
		seen[pkg.Name] = true
	}
	for _, pkg := range c.Packages {
		if !seen[pkg.Name] {
			return c, fmt.Errorf("dependency solver omitted root package %s; refusing a partial lock", pkg.Name)
		}
	}
	c.Packages = []Package{}
	for _, pkg := range byName {
		c.Packages = append(c.Packages, pkg)
	}
	sort.Slice(c.Packages, func(i, j int) bool { return c.Packages[i].Name < c.Packages[j].Name })
	for i, file := range c.Files {
		actual, err := hashFile(file.Source, c.Limits.FileBytes)
		if err != nil {
			return c, err
		}
		if file.SHA256 != "resolve" && file.SHA256 != actual {
			return c, fmt.Errorf("builder payload does not match pin: %s", file.Source)
		}
		c.Files[i].SHA256 = actual
	}
	return c, c.Validate()
}

func packageDigest(metadata string) (string, error) {
	digests := map[string]bool{}
	for _, line := range strings.Split(metadata, "\n") {
		if strings.HasPrefix(line, "SHA256:") {
			digests[strings.TrimSpace(strings.TrimPrefix(line, "SHA256:"))] = true
		}
	}
	if len(digests) != 1 {
		return "", errors.New("package metadata must contain exactly one unique SHA256; ambiguous/missing archives rejected")
	}
	for digest := range digests {
		if digestPattern.MatchString(digest) {
			return digest, nil
		}
	}
	return "", errors.New("invalid archive SHA256 in package metadata")
}
