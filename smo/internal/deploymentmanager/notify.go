// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// CallbackSender delivers notifications to subscription callbacks and
// tests notification endpoints.
type CallbackSender interface {
	// Send POSTs one JSON notification. Delivery succeeds only on
	// "204 No Content" (ETSI GS NFV-SOL 003 Table 5.4.20.3.1-2; the O2ims
	// notifications follow the same Subscribe/Notify pattern, ETSI GS
	// NFV-SOL 015 clause 5.9).
	Send(ctx context.Context, callback string, body any) error
	// Test GETs the endpoint, which shall answer "204 No Content"
	// (ETSI GS NFV-SOL 003 Table 5.4.20.3.2-2).
	Test(ctx context.Context, callback string) error
}

// parseCallbackURL accepts an absolute http(s) URL without credentials,
// query or fragment; plain HTTP only toward an explicit numeric loopback
// address (same rule as catalog agent URLs).
func parseCallbackURL(value string) (*url.URL, error) {
	parsed, err := url.ParseRequestURI(value)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("must be an absolute HTTP(S) URL without credentials, query, or fragment")
	}
	if parsed.Scheme == "http" {
		host, _, splitErr := net.SplitHostPort(parsed.Host)
		ip := net.ParseIP(host)
		if splitErr != nil || ip == nil || !ip.IsLoopback() {
			return nil, errors.New("plain HTTP callbacks must use an explicit numeric loopback address and port")
		}
	}
	return parsed, nil
}

// HTTPCallbackSender posts notifications as JSON with the deployment
// policy's bearer token.
type HTTPCallbackSender struct {
	HTTP        *http.Client
	BearerToken string
	Log         func(format string, args ...any)
}

func (s HTTPCallbackSender) Send(ctx context.Context, callback string, body any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, callback, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	return s.do(request, callback)
}

func (s HTTPCallbackSender) Test(ctx context.Context, callback string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, callback, nil)
	if err != nil {
		return err
	}
	return s.do(request, callback)
}

func (s HTTPCallbackSender) do(request *http.Request, callback string) error {
	if s.BearerToken != "" {
		request.Header.Set("Authorization", "Bearer "+s.BearerToken)
	}
	response, err := s.HTTP.Do(request)
	if err != nil {
		if s.Log != nil {
			s.Log("callback %s: %v", callback, err)
		}
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		err := fmt.Errorf("callback %s: HTTP %d, expected 204 No Content", callback, response.StatusCode)
		if s.Log != nil {
			s.Log("%v", err)
		}
		return err
	}
	return nil
}

// NewCallbackHTTPClient is the bounded, redirect-free client callbacks use.
func NewCallbackHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("callback redirects are not allowed")
	}}
}
