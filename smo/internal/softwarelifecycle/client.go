// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package softwarelifecycle

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

type TargetExecutor interface {
	Dispatch(context.Context, DispatchRequest) (ExecutorStatus, error)
	Status(context.Context, string) (ExecutorStatus, error)
	Control(context.Context, string, string) (ExecutorStatus, error)
	Inventory(context.Context) ([]SoftwareInventoryItem, error)
}

type AgentClient struct {
	id               string
	base             *url.URL
	token            string
	responseMaxBytes int64
	http             *http.Client
}

func NewAgentClient(config CoordinatorAgent, limits ParsedLimits) (*AgentClient, error) {
	if err := validateRemoteURL(config.BaseURL, config.AllowLoopbackHTTP); err != nil {
		return nil, err
	}
	parsed, _ := url.Parse(config.BaseURL)
	token, err := loadToken(config.BearerTokenFile)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{Proxy: nil, DisableCompression: true, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}}
	return &AgentClient{id: config.ID, base: parsed, token: token, responseMaxBytes: limits.ResponseMaxBytes, http: &http.Client{Timeout: limits.Request, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("local release agent redirects are not allowed")
	}}}, nil
}

func (c *AgentClient) Dispatch(ctx context.Context, request DispatchRequest) (ExecutorStatus, error) {
	return c.call(ctx, http.MethodPost, "executions", request, request.ExecutionID)
}
func (c *AgentClient) Status(ctx context.Context, reference string) (ExecutorStatus, error) {
	return c.call(ctx, http.MethodGet, path.Join("executions", reference), nil, "")
}
func (c *AgentClient) Control(ctx context.Context, reference, action string) (ExecutorStatus, error) {
	return c.call(ctx, http.MethodPost, path.Join("executions", reference, action), struct{}{}, "")
}

func (c *AgentClient) Inventory(ctx context.Context) ([]SoftwareInventoryItem, error) {
	endpoint := *c.base
	endpoint.Path = path.Join(endpoint.Path, "/api/v1/software-releases/inventory")
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+c.token)
	raw, code, err := c.do(request)
	if err != nil {
		return nil, err
	}
	if code < 200 || code > 299 {
		return nil, fmt.Errorf("agent %s inventory returned HTTP %d: %s", c.id, code, strings.TrimSpace(string(raw)))
	}
	var document InventoryDocument
	if err := strictDecode(raw, &document); err != nil {
		return nil, err
	}
	if document.SchemaVersion != InventorySchema || document.Items == nil {
		return nil, errors.New("agent inventory schema is incomplete")
	}
	return document.Items, nil
}

func (c *AgentClient) call(ctx context.Context, method, suffix string, payload any, idempotencyKey string) (ExecutorStatus, error) {
	endpoint := *c.base
	endpoint.Path = path.Join(endpoint.Path, "/api/v1/software-releases", suffix)
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return ExecutorStatus{}, err
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint.String(), body)
	if err != nil {
		return ExecutorStatus{}, err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+c.token)
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	raw, code, err := c.do(request)
	if err != nil {
		return ExecutorStatus{}, err
	}
	if code < 200 || code > 299 {
		return ExecutorStatus{}, fmt.Errorf("agent %s returned HTTP %d: %s", c.id, code, strings.TrimSpace(string(raw)))
	}
	var status ExecutorStatus
	if err := strictDecode(raw, &status); err != nil {
		return status, err
	}
	if status.SchemaVersion != ExecutionSchema || !idPattern.MatchString(status.ExternalRef) || !validateState(status.State) || status.Events == nil {
		return status, errors.New("agent returned an incomplete execution status")
	}
	return status, nil
}

func (c *AgentClient) do(request *http.Request) ([]byte, int, error) {
	response, err := c.http.Do(request)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, c.responseMaxBytes+1))
	if err != nil {
		return nil, response.StatusCode, err
	}
	if int64(len(raw)) > c.responseMaxBytes {
		return nil, response.StatusCode, errors.New("agent response exceeded configured bound")
	}
	return raw, response.StatusCode, nil
}

func waitForTerminal(ctx context.Context, executor TargetExecutor, reference string, poll time.Duration) (ExecutorStatus, error) {
	for {
		status, err := executor.Status(ctx, reference)
		if err != nil {
			return status, err
		}
		if terminalState(status.State) {
			return status, nil
		}
		select {
		case <-ctx.Done():
			return status, ctx.Err()
		case <-time.After(poll):
		}
	}
}
