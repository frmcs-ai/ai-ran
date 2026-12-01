// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package effectiveconfig defines the internal read-only contract used by a
// network function to publish the configuration it actually resolved at
// startup. It does not move ownership into the dashboard: the component keeps
// its typed config and the SMO only retains a redacted observation.
package effectiveconfig

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	SchemaVersion  = "mmt.gnb.effective-config/v1"
	SourceResolved = "resolved-process-config"
	RedactedValue  = "<redacted>"
)

// Document is one component-owned effective configuration snapshot.
type Document struct {
	SchemaVersion string         `json:"schema_version"`
	GeneratedAt   time.Time      `json:"generated_at"`
	Instance      string         `json:"instance"`
	Role          string         `json:"role"`
	Source        string         `json:"source"`
	DigestSHA256  string         `json:"digest_sha256"`
	RedactedPaths []string       `json:"redacted_paths"`
	Config        map[string]any `json:"config"`
}

// Build converts a typed, already-resolved component config into a redacted,
// deterministic JSON-compatible tree.
func Build(instance, role string, cfg any) (Document, error) {
	if strings.TrimSpace(instance) == "" || strings.TrimSpace(role) == "" {
		return Document{}, errors.New("effective config: instance and role are required")
	}
	raw, err := yaml.Marshal(cfg)
	if err != nil {
		return Document{}, fmt.Errorf("effective config: marshal: %w", err)
	}
	var tree map[string]any
	if err := yaml.Unmarshal(raw, &tree); err != nil {
		return Document{}, fmt.Errorf("effective config: normalize: %w", err)
	}
	if tree == nil {
		return Document{}, errors.New("effective config: resolved config is empty")
	}
	redacted := make([]string, 0)
	scrubbed := scrubMap(tree, "", &redacted)
	sort.Strings(redacted)
	canonical, err := json.Marshal(scrubbed)
	if err != nil {
		return Document{}, fmt.Errorf("effective config: canonical JSON: %w", err)
	}
	digest := sha256.Sum256(canonical)
	doc := Document{
		SchemaVersion: SchemaVersion,
		GeneratedAt:   time.Now().UTC(),
		Instance:      strings.TrimSpace(instance),
		Role:          strings.TrimSpace(role),
		Source:        SourceResolved,
		DigestSHA256:  hex.EncodeToString(digest[:]),
		RedactedPaths: redacted,
		Config:        scrubbed,
	}
	return doc, doc.Validate()
}

// Validate rejects partial or ambiguous documents.
func (d Document) Validate() error {
	var errs []error
	if d.SchemaVersion != SchemaVersion {
		errs = append(errs, fmt.Errorf("schema_version must be %q", SchemaVersion))
	}
	if d.GeneratedAt.IsZero() {
		errs = append(errs, errors.New("generated_at is required"))
	}
	if strings.TrimSpace(d.Instance) == "" || strings.TrimSpace(d.Role) == "" {
		errs = append(errs, errors.New("instance and role are required"))
	}
	if d.Source != SourceResolved {
		errs = append(errs, fmt.Errorf("source must be %q", SourceResolved))
	}
	if len(d.DigestSHA256) != sha256.Size*2 {
		errs = append(errs, errors.New("digest_sha256 must contain 64 hexadecimal characters"))
	} else if _, err := hex.DecodeString(d.DigestSHA256); err != nil {
		errs = append(errs, errors.New("digest_sha256 is not hexadecimal"))
	}
	if d.Config == nil {
		errs = append(errs, errors.New("config is required"))
	}
	return errors.Join(errs...)
}

// DecodeStrict parses one complete contract document.
func DecodeStrict(raw []byte) (Document, error) {
	var doc Document
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&doc); err != nil {
		return Document{}, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return Document{}, errors.New("effective config document contains trailing data")
	}
	return doc, doc.Validate()
}

// ServeHTTP publishes one read-only effective configuration document.
func ServeHTTP(w http.ResponseWriter, r *http.Request, instance, role string, cfg any) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	doc, err := Build(instance, role, cfg)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(doc)
}

func scrubMap(in map[string]any, prefix string, redacted *[]string) map[string]any {
	out := make(map[string]any, len(in))
	for key, value := range in {
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		if secretKey(key) {
			out[key] = RedactedValue
			*redacted = append(*redacted, path)
			continue
		}
		out[key] = scrubValue(value, path, redacted)
	}
	return out
}

func scrubValue(value any, path string, redacted *[]string) any {
	switch typed := value.(type) {
	case map[string]any:
		return scrubMap(typed, path, redacted)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = scrubValue(item, fmt.Sprintf("%s[%d]", path, i), redacted)
		}
		return out
	default:
		return value
	}
}

func secretKey(key string) bool {
	key = strings.ToLower(strings.ReplaceAll(key, "-", "_"))
	if strings.Contains(key, "password") || strings.Contains(key, "secret") ||
		strings.Contains(key, "credential") {
		return true
	}
	if strings.Contains(key, "token") {
		return !strings.HasSuffix(key, "_file") && !strings.HasSuffix(key, "_path")
	}
	if key == "key" || strings.HasSuffix(key, "_key") {
		return true
	}
	return false
}
