// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o2

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrNotFound is returned for a 404 on an individual resource.
var ErrNotFound = errors.New("o2: not found")

// The API names, major versions and versions the O-Cloud produces (O2ims
// Table 3.1.1-1; the NFV profile's Table 5.1.1-1 and clause 5.1a).
const (
	InventoryAPIName     = "O2ims_infrastructureInventory"
	InventoryAPIVersion  = "2.0.0"
	MonitoringAPIName    = "O2ims_infrastructureMonitoring"
	MonitoringAPIVersion = "2.1.0"
	VnflcmAPIName        = "vnflcm"
	VnflcmAPIVersion     = "2.14.0"
	apiMajorVersion      = "v2"
	versionHeader        = "Version"
)

// ProblemError is a ProblemDetails (ETSI GS NFV-SOL 013 Table 6.3-1) the
// producer answered with.
type ProblemError struct {
	Method string
	Path   string
	Status int
	Title  string
	Detail string
}

func (e *ProblemError) Error() string {
	return fmt.Sprintf("o2: %s %s: HTTP %d: %s", e.Method, e.Path, e.Status, e.Detail)
}

// StatusError reports a response code the document does not list for the
// operation. The body is kept (bounded) for diagnostics.
type StatusError struct {
	Method string
	Path   string
	Code   int
	Body   string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("o2: %s %s: unexpected HTTP %d: %s", e.Method, e.Path, e.Code, strings.TrimSpace(e.Body))
}

// Transport is the one HTTP primitive every client uses: BaseURL is
// {apiRoot}/{apiName}/{apiMajorVersion} and Version the API version sent
// in the Version header (ETSI GS NFV-SOL 013 clause 9.4).
type Transport struct {
	BaseURL          string
	Version          string
	HTTP             *http.Client
	BearerToken      string
	ResponseMaxBytes int64
}

// NewTransport composes the base URL of one API at an apiRoot.
func NewTransport(apiRoot, apiName, version string, httpClient *http.Client, bearerToken string, responseMaxBytes int64) Transport {
	return Transport{BaseURL: strings.TrimRight(apiRoot, "/") + "/" + apiName + "/" + apiMajorVersion, Version: version,
		HTTP: httpClient, BearerToken: bearerToken, ResponseMaxBytes: responseMaxBytes}
}

// NewHTTPClient builds the client every surface shares: bounded timeout,
// no redirects (a redirect would silently move the request to a host the
// inventory never named).
func NewHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("o2: redirects are not allowed")
	}}
}

// LoadBearerToken reads a file-backed bearer credential: a regular,
// non-symbolic-link file holding at least 32 non-whitespace characters.
func LoadBearerToken(filePath string) (string, error) {
	if !filepath.IsAbs(filePath) {
		return "", errors.New("o2: bearer token file must be an absolute path")
	}
	info, err := os.Lstat(filePath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("o2: bearer token must be a regular non-symbolic-link file")
	}
	body, err := os.ReadFile(filePath)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(body))
	if len(token) < 32 || strings.ContainsAny(token, " \t\r\n") {
		return "", errors.New("o2: bearer token must contain at least 32 non-whitespace characters")
	}
	return token, nil
}

func (t Transport) validate() error {
	if strings.TrimSpace(t.BaseURL) == "" || t.Version == "" {
		return errors.New("o2: no base URL or API version configured")
	}
	if t.HTTP == nil {
		return errors.New("o2: no HTTP client configured")
	}
	if t.ResponseMaxBytes <= 0 {
		return errors.New("o2: response bound must be positive")
	}
	return nil
}

// result is what a request yields besides its body.
type result struct {
	Status   int
	Location string
}

// do sends one request and enforces the response contract: the status
// code must be one of accept, a 404 is ErrNotFound, a problem+json body
// is a ProblemError, the body is bounded, and when out is given the body
// must be exactly one JSON document.
func (t Transport) do(ctx context.Context, method, path string, query url.Values, body any, contentType string, out any, accept ...int) (result, error) {
	if err := t.validate(); err != nil {
		return result{}, err
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return result{}, fmt.Errorf("o2: encode %s %s: %w", method, path, err)
		}
		reader = bytes.NewReader(encoded)
	}
	target := strings.TrimRight(t.BaseURL, "/") + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return result{}, err
	}
	if body != nil {
		request.Header.Set("Content-Type", contentType)
	}
	request.Header.Set("Accept", "application/json, application/problem+json")
	request.Header.Set(versionHeader, t.Version)
	if t.BearerToken != "" {
		request.Header.Set("Authorization", "Bearer "+t.BearerToken)
	}
	response, err := t.HTTP.Do(request)
	if err != nil {
		return result{}, fmt.Errorf("o2: %s %s: %w", method, path, err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, t.ResponseMaxBytes+1))
	if err != nil {
		return result{}, fmt.Errorf("o2: %s %s: read: %w", method, path, err)
	}
	if int64(len(raw)) > t.ResponseMaxBytes {
		return result{}, fmt.Errorf("o2: %s %s: response exceeds the configured bound", method, path)
	}
	res := result{Status: response.StatusCode, Location: response.Header.Get("Location")}
	accepted := false
	for _, code := range accept {
		if response.StatusCode == code {
			accepted = true
			break
		}
	}
	if !accepted {
		if mediaType, _, _ := strings.Cut(response.Header.Get("Content-Type"), ";"); strings.TrimSpace(mediaType) == "application/problem+json" {
			var details struct {
				Title  string `json:"title"`
				Status int    `json:"status"`
				Detail string `json:"detail"`
			}
			if json.Unmarshal(raw, &details) == nil && details.Detail != "" {
				if response.StatusCode == http.StatusNotFound {
					return res, fmt.Errorf("%w: %s %s: %s", ErrNotFound, method, path, details.Detail)
				}
				return res, &ProblemError{Method: method, Path: path, Status: response.StatusCode, Title: details.Title, Detail: details.Detail}
			}
		}
		if response.StatusCode == http.StatusNotFound {
			return res, fmt.Errorf("%w: %s %s", ErrNotFound, method, path)
		}
		return res, &StatusError{Method: method, Path: path, Code: response.StatusCode, Body: string(raw)}
	}
	if out == nil {
		return res, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(out); err != nil {
		return res, fmt.Errorf("o2: %s %s: decode: %w", method, path, err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return res, fmt.Errorf("o2: %s %s: trailing data after the JSON document", method, path)
	}
	return res, nil
}

// pathSegment keeps ids inside a single path segment.
func pathSegment(id string) (string, error) {
	if id == "" || strings.ContainsAny(id, "/?#") {
		return "", fmt.Errorf("o2: identifier %q is not a single path segment", id)
	}
	return url.PathEscape(id), nil
}

// FilterEq builds one ETSI GS NFV-SOL 013 clause 5.2 equality expression
// on a String attribute, quoting the value as the clause requires.
func FilterEq(attribute, value string) string {
	return "(eq," + attribute + ",'" + strings.ReplaceAll(value, "'", "''") + "')"
}

func requireString(field, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", field)
	}
	return nil
}

func requireURI(field, value string) error {
	if err := requireString(field, value); err != nil {
		return err
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return fmt.Errorf("%s must be an absolute URI", field)
	}
	return nil
}
