// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/effectiveconfig"
	observabilitycontract "github.com/mmt/mmt-studio-gnb/libs/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/o1"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

// TopologyPreflightConfig is deployment policy for activation checks. Every
// limit is explicit; the validator does not synthesize operational defaults.
type TopologyPreflightConfig struct {
	Enabled          bool          `yaml:"enabled"`
	DialTimeout      time.Duration `yaml:"dial_timeout"`
	ReadBufferBytes  int           `yaml:"read_buffer_bytes"`
	HTTPTimeout      time.Duration `yaml:"http_timeout"`
	ResponseMaxBytes int64         `yaml:"response_max_bytes"`
	Workers          int           `yaml:"workers"`
	MaxRedirects     int           `yaml:"max_redirects"`
}

type topologyO1Session interface {
	Dial(context.Context) error
	GetConfig(context.Context, string, string) ([]byte, error)
	Close()
}

type topologyO1Factory func(topology.Component) (topologyO1Session, error)
type topologySecretReader func(string, string) (string, error)

type topologyPreflight struct {
	cfg        TopologyPreflightConfig
	log        Logger
	httpClient *http.Client
	openO1     topologyO1Factory
	readSecret topologySecretReader
}

// NewTopologyPreflight constructs the production validator. Disabled or
// incomplete policy is rejected so activation cannot degrade into a no-op.
func NewTopologyPreflight(cfg TopologyPreflightConfig, log Logger) (TopologyPreflightDep, error) {
	if !cfg.Enabled {
		return nil, errors.New("topology preflight: enabled must be true")
	}
	if cfg.DialTimeout <= 0 {
		return nil, errors.New("topology preflight: dial_timeout must be positive")
	}
	if cfg.ReadBufferBytes <= 0 {
		return nil, errors.New("topology preflight: read_buffer_bytes must be positive")
	}
	if cfg.HTTPTimeout <= 0 {
		return nil, errors.New("topology preflight: http_timeout must be positive")
	}
	if cfg.ResponseMaxBytes <= 0 {
		return nil, errors.New("topology preflight: response_max_bytes must be positive")
	}
	if cfg.Workers <= 0 {
		return nil, errors.New("topology preflight: workers must be positive")
	}
	if cfg.MaxRedirects <= 0 {
		return nil, errors.New("topology preflight: max_redirects must be positive")
	}
	if log == nil {
		return nil, errors.New("topology preflight: logger is required")
	}

	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: cfg.HTTPTimeout}).DialContext,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   cfg.HTTPTimeout,
		ResponseHeaderTimeout: cfg.HTTPTimeout,
		IdleConnTimeout:       cfg.HTTPTimeout,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
	}
	p := &topologyPreflight{
		cfg:        cfg,
		log:        log,
		readSecret: readProtectedTopologySecret,
	}
	p.httpClient = &http.Client{
		Transport:     transport,
		Timeout:       cfg.HTTPTimeout,
		CheckRedirect: p.checkRedirect,
	}
	p.openO1 = p.newO1Session
	return p, nil
}

func (p *topologyPreflight) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 {
		return nil
	}
	if len(via) >= p.cfg.MaxRedirects {
		return fmt.Errorf("topology preflight: stopped after %d redirects", p.cfg.MaxRedirects)
	}
	origin := via[0].URL
	if !strings.EqualFold(req.URL.Host, origin.Host) {
		return fmt.Errorf("topology preflight: redirect changes host from %q to %q", origin.Host, req.URL.Host)
	}
	if origin.Scheme == "https" && req.URL.Scheme != "https" {
		return errors.New("topology preflight: redirect would downgrade HTTPS")
	}
	return nil
}

func (p *topologyPreflight) newO1Session(component topology.Component) (topologyO1Session, error) {
	credentialRef, err := topologyO1CredentialPath(component.O1)
	if err != nil {
		return nil, err
	}
	return o1.NewClient(o1.Target{
		Name:          component.ID,
		Addr:          component.O1.Address,
		User:          component.O1.Username,
		AuthMode:      string(component.O1.AuthMode),
		CredentialRef: credentialRef,
		HostKey:       component.O1.HostKey,
	}, p.cfg.DialTimeout, p.cfg.ReadBufferBytes, p.log), nil
}

// Validate checks a complete active candidate without mutating persistent or
// runtime topology. Components are processed in a fixed-size worker pool and
// errors are reported in component-ID order.
func (p *topologyPreflight) Validate(ctx context.Context, gnb topology.GNB, components []topology.Component) error {
	if p == nil || !p.cfg.Enabled {
		return errors.New("topology preflight is unavailable")
	}
	if ctx == nil {
		return errors.New("topology preflight: context is required")
	}
	if err := validatePreflightCandidate(gnb, components); err != nil {
		return fmt.Errorf("topology preflight candidate: %w", err)
	}

	ordered := append([]topology.Component(nil), components...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
	type result struct {
		id    string
		plmns map[string]topology.PLMN
		err   error
	}
	jobs := make(chan topology.Component, len(ordered))
	results := make(chan result, len(ordered))
	for _, component := range ordered {
		jobs <- component
	}
	close(jobs)

	workers := p.cfg.Workers
	if len(ordered) < workers {
		workers = len(ordered)
	}
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for component := range jobs {
				plmns, err := p.validateComponent(ctx, gnb, component)
				results <- result{id: component.ID, plmns: plmns, err: err}
			}
		}()
	}
	wg.Wait()
	close(results)

	byID := make(map[string]result, len(ordered))
	for item := range results {
		byID[item.id] = item
	}
	var errs []error
	observed := make(map[string]topology.PLMN)
	for _, component := range ordered {
		item := byID[component.ID]
		if item.err != nil {
			errs = append(errs, fmt.Errorf("component %s: %w", component.ID, item.err))
		}
		for key, plmn := range item.plmns {
			observed[key] = plmn
		}
	}
	if err := comparePreflightPLMNs(gnb.PLMNs, observed); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func validatePreflightCandidate(gnb topology.GNB, components []topology.Component) error {
	if gnb.Lifecycle != topology.LifecycleActive {
		return errors.New("gNB lifecycle must be active")
	}
	document := topology.Document{
		SchemaVersion: topology.CurrentSchemaVersion,
		Components:    append([]topology.Component(nil), components...),
		GNBs:          []topology.GNB{gnb},
	}
	if err := document.Validate(); err != nil {
		return err
	}
	referenced := make(map[string]struct{}, len(components))
	referenced[gnb.CUCPComponent] = struct{}{}
	for _, ids := range [][]string{gnb.CUUPComponents, gnb.DUComponents, gnb.RICComponents} {
		for _, id := range ids {
			referenced[id] = struct{}{}
		}
	}
	var extras []string
	for _, component := range components {
		if _, ok := referenced[component.ID]; !ok {
			extras = append(extras, component.ID)
		}
	}
	if len(extras) > 0 {
		sort.Strings(extras)
		return fmt.Errorf("unreferenced components are not allowed: %s", strings.Join(extras, ", "))
	}
	return nil
}

func (p *topologyPreflight) validateComponent(ctx context.Context, gnb topology.GNB, component topology.Component) (map[string]topology.PLMN, error) {
	var errs []error

	o1Credential, credentialErr := topologyO1CredentialPath(component.O1)
	if credentialErr == nil {
		_, credentialErr = p.readSecret(o1Credential, "O1 credential")
	}
	if credentialErr != nil {
		errs = append(errs, credentialErr)
	}

	if component.LocalOperator.URL != "" {
		if _, err := p.readSecret(component.LocalOperator.MaintenanceCredentialFile, "maintenance credential"); err != nil {
			errs = append(errs, err)
		}
	}

	bearerToken := ""
	bearerReady := true
	switch component.Observability.AuthMode {
	case topology.ObservabilityAuthNone:
		if component.Observability.BearerTokenFile != "" {
			bearerReady = false
			errs = append(errs, errors.New("bearer token file must be empty for explicit auth mode none"))
		}
	case topology.ObservabilityAuthBearerFile:
		var err error
		bearerToken, err = p.readSecret(component.Observability.BearerTokenFile, "observability bearer token")
		if err != nil {
			bearerReady = false
			errs = append(errs, err)
		}
	default:
		bearerReady = false
		errs = append(errs, fmt.Errorf("unsupported observability auth mode %q", component.Observability.AuthMode))
	}

	observedPLMNs := make(map[string]topology.PLMN)
	if credentialErr == nil {
		plmns, err := p.validateO1(ctx, gnb, component)
		if err != nil {
			errs = append(errs, fmt.Errorf("O1: %w", err))
		} else {
			observedPLMNs = plmns
		}
	}
	if bearerReady {
		if err := p.validateSnapshot(ctx, component, bearerToken); err != nil {
			errs = append(errs, fmt.Errorf("observability snapshot: %w", err))
		}
		if component.Observability.EffectiveConfigURL != "" {
			if err := p.validateEffectiveConfig(ctx, component, bearerToken); err != nil {
				errs = append(errs, fmt.Errorf("effective config: %w", err))
			}
		}
	}
	return observedPLMNs, errors.Join(errs...)
}

func topologyO1CredentialPath(endpoint topology.O1Endpoint) (string, error) {
	switch endpoint.AuthMode {
	case topology.AuthPasswordFile:
		if endpoint.PasswordFile == "" || endpoint.PrivateKeyFile != "" {
			return "", errors.New("O1 password-file mode requires only password_file")
		}
		return endpoint.PasswordFile, nil
	case topology.AuthPrivateKeyFile:
		if endpoint.PrivateKeyFile == "" || endpoint.PasswordFile != "" {
			return "", errors.New("O1 private-key-file mode requires only private_key_file")
		}
		return endpoint.PrivateKeyFile, nil
	default:
		return "", fmt.Errorf("unsupported O1 auth mode %q", endpoint.AuthMode)
	}
}

func readProtectedTopologySecret(pathName, label string) (string, error) {
	pathInfo, err := os.Lstat(pathName)
	if err != nil {
		return "", fmt.Errorf("%s file %s: %w", label, pathName, err)
	}
	if !pathInfo.Mode().IsRegular() {
		return "", fmt.Errorf("%s file %s must be a regular file", label, pathName)
	}
	file, err := os.Open(pathName)
	if err != nil {
		return "", fmt.Errorf("%s file %s: %w", label, pathName, err)
	}
	defer file.Close()
	openInfo, err := file.Stat()
	if err != nil {
		return "", fmt.Errorf("%s file %s: %w", label, pathName, err)
	}
	if !openInfo.Mode().IsRegular() || !os.SameFile(pathInfo, openInfo) {
		return "", fmt.Errorf("%s file %s changed while it was being opened", label, pathName)
	}
	if permissions := openInfo.Mode().Perm(); permissions&0o077 != 0 {
		return "", fmt.Errorf("%s file %s permissions %04o expose group or other access; group/other permission bits must be zero", label, pathName, permissions)
	}
	raw, err := io.ReadAll(file)
	if err != nil {
		return "", fmt.Errorf("%s file %s: %w", label, pathName, err)
	}
	value := strings.TrimSpace(string(raw))
	if value == "" {
		return "", fmt.Errorf("%s file %s is empty", label, pathName)
	}
	return value, nil
}

func (p *topologyPreflight) validateO1(ctx context.Context, gnb topology.GNB, component topology.Component) (map[string]topology.PLMN, error) {
	client, err := p.openO1(component)
	if err != nil {
		return nil, err
	}
	if client == nil {
		return nil, errors.New("O1 factory returned a nil session")
	}
	defer client.Close()

	dialCtx, cancelDial := context.WithTimeout(ctx, p.cfg.DialTimeout)
	err = topologyCallErr(dialCtx, client.Close, client.Dial)
	cancelDial()
	if err != nil {
		return nil, fmt.Errorf("dial: %w", err)
	}

	readCtx, cancelRead := context.WithTimeout(ctx, p.cfg.DialTimeout)
	reply, err := topologyCallBytes(readCtx, client.Close, func(callCtx context.Context) ([]byte, error) {
		return client.GetConfig(callCtx, "running", "")
	})
	cancelRead()
	if err != nil {
		return nil, fmt.Errorf("get-config running: %w", err)
	}
	if int64(len(reply)) > p.cfg.ResponseMaxBytes {
		return nil, fmt.Errorf("get-config response exceeds %d bytes", p.cfg.ResponseMaxBytes)
	}
	root, err := parseStrictPreflightCM(reply)
	if err != nil {
		return nil, err
	}
	function, err := exactPreflightFunction(root, component)
	if err != nil {
		return nil, err
	}
	if component.Role != topology.RoleRIC {
		gotID := findAttrText(function, "gNBId")
		gotLength := findAttrText(function, "gNBIdLength")
		wantLength := strconv.FormatInt(int64(gnb.IDLength), 10)
		if gotID != gnb.ID || gotLength != wantLength {
			return nil, fmt.Errorf("observed gNB identity id=%q length=%q; want id=%q length=%q", gotID, gotLength, gnb.ID, wantLength)
		}
		return collectPreflightPLMNs(function)
	}
	return map[string]topology.PLMN{}, nil
}

func topologyCallErr(ctx context.Context, closeFn func(), call func(context.Context) error) error {
	done := make(chan error, 1)
	go func() { done <- call(ctx) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		closeFn()
		return ctx.Err()
	}
}

func topologyCallBytes(ctx context.Context, closeFn func(), call func(context.Context) ([]byte, error)) ([]byte, error) {
	type outcome struct {
		body []byte
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		body, err := call(ctx)
		done <- outcome{body: body, err: err}
	}()
	select {
	case result := <-done:
		return result.body, result.err
	case <-ctx.Done():
		closeFn()
		return nil, ctx.Err()
	}
}

func parseStrictPreflightCM(raw []byte) (*cmNode, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty get-config reply")
	}
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	depth := 0
	rootCount := 0
	rootName := ""
	dataCount := 0
	hasRPCError := false
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("malformed get-config XML: %w", err)
		}
		switch typed := token.(type) {
		case xml.StartElement:
			if depth == 0 {
				rootCount++
				rootName = typed.Name.Local
			}
			depth++
			switch typed.Name.Local {
			case "data":
				dataCount++
			case "rpc-error":
				hasRPCError = true
			}
		case xml.EndElement:
			depth--
			if depth < 0 {
				return nil, errors.New("malformed get-config XML nesting")
			}
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(typed)) != "" {
				return nil, errors.New("get-config reply contains text outside its root element")
			}
		}
	}
	if depth != 0 || rootCount != 1 || rootName != "rpc-reply" {
		return nil, errors.New("get-config reply must contain exactly one rpc-reply root")
	}
	if hasRPCError {
		return nil, errors.New("get-config reply contains rpc-error")
	}
	if dataCount != 1 {
		return nil, fmt.Errorf("get-config reply contains %d data elements; want exactly 1", dataCount)
	}
	root := parseCMReply(string(raw))
	if root == nil {
		return nil, errors.New("get-config data tree is unavailable")
	}
	return root, nil
}

func exactPreflightFunction(root *cmNode, component topology.Component) (*cmNode, error) {
	functionClass := component.Role.ManagedFunctionClass()
	if functionClass == "" {
		return nil, fmt.Errorf("role %q has no managed-function class", component.Role)
	}
	var matches []*cmNode
	for _, managedElement := range childrenWith(root, "ManagedElement") {
		if findChildText(managedElement, "id") != component.ExpectedFunction.ManagedElementID {
			continue
		}
		for _, child := range managedElement.Children {
			if child.Tag == functionClass && findChildText(child, "id") == component.ExpectedFunction.FunctionID {
				matches = append(matches, child)
			}
		}
	}
	if len(matches) != 1 {
		return nil, fmt.Errorf("expected exactly one ManagedElement[%s]/%s[%s], observed %d",
			component.ExpectedFunction.ManagedElementID, functionClass, component.ExpectedFunction.FunctionID, len(matches))
	}
	return matches[0], nil
}

func collectPreflightPLMNs(function *cmNode) (map[string]topology.PLMN, error) {
	out := make(map[string]topology.PLMN)
	var errs []error
	collect := func(attributes *cmNode) {
		if attributes == nil {
			return
		}
		for _, entry := range attributes.Children {
			switch entry.Tag {
			case "pLMNInfoList", "pLMNIdList", "pLMNId":
			default:
				continue
			}
			mcc, mnc := findChildText(entry, "mcc"), findChildText(entry, "mnc")
			if mcc == "" || mnc == "" {
				errs = append(errs, fmt.Errorf("%s entry requires mcc and mnc", entry.Tag))
			} else {
				out[mcc+"|"+mnc] = topology.PLMN{MCC: mcc, MNC: mnc}
			}
		}
	}
	// The local CM trees publish a function-level PLMN list (CU-UP and
	// pLMNId variants) or a serving-cell PLMN list (CU-CP/DU). Restrict the
	// walk to those serving identities so neighbor-relation PLMNs do not
	// contaminate the gNB's observed union.
	collect(findChild(function, "attributes"))
	for _, child := range function.Children {
		if cellTags[child.Tag] {
			collect(findChild(child, "attributes"))
		}
	}
	return out, errors.Join(errs...)
}

func comparePreflightPLMNs(desired []topology.PLMN, observed map[string]topology.PLMN) error {
	want := make(map[string]topology.PLMN, len(desired))
	for _, plmn := range desired {
		want[plmn.MCC+"|"+plmn.MNC] = plmn
	}
	if len(want) == len(observed) {
		equal := true
		for key := range want {
			if _, ok := observed[key]; !ok {
				equal = false
				break
			}
		}
		if equal {
			return nil
		}
	}
	display := func(values map[string]topology.PLMN) string {
		rows := make([]string, 0, len(values))
		for _, plmn := range values {
			rows = append(rows, plmn.MCC+"/"+plmn.MNC)
		}
		sort.Strings(rows)
		return strings.Join(rows, ",")
	}
	return fmt.Errorf("observed non-RIC PLMN union [%s] does not exactly match desired [%s]", display(observed), display(want))
}

func (p *topologyPreflight) validateSnapshot(ctx context.Context, component topology.Component, token string) error {
	body, err := p.fetchJSON(ctx, component.Observability.SnapshotURL, token)
	if err != nil {
		return err
	}
	var document observabilitycontract.Document
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("observability document contains trailing data")
	}
	return document.Validate()
}

func (p *topologyPreflight) validateEffectiveConfig(ctx context.Context, component topology.Component, token string) error {
	body, err := p.fetchJSON(ctx, component.Observability.EffectiveConfigURL, token)
	if err != nil {
		return err
	}
	document, err := effectiveconfig.DecodeStrict(body)
	if err != nil {
		return err
	}
	if document.Instance != component.Observability.EffectiveConfigInstance {
		return fmt.Errorf("instance %q does not match configured instance %q", document.Instance, component.Observability.EffectiveConfigInstance)
	}
	if document.Role != string(component.Role) {
		return fmt.Errorf("role %q does not match component role %q", document.Role, component.Role)
	}
	return nil
}

func (p *topologyPreflight) fetchJSON(ctx context.Context, rawURL, token string) ([]byte, error) {
	requestCtx, cancel := context.WithTimeout(ctx, p.cfg.HTTPTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := p.httpClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("GET %s: %s", rawURL, response.Status)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, p.cfg.ResponseMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > p.cfg.ResponseMaxBytes {
		return nil, fmt.Errorf("GET %s: response exceeds %d bytes", rawURL, p.cfg.ResponseMaxBytes)
	}
	return body, nil
}

var _ TopologyPreflightDep = (*topologyPreflight)(nil)
