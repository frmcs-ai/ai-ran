// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package topology owns the SMO's canonical managed-component and logical-gNB
// inventory. It contains deployment relationships and endpoint contracts only;
// observed O1 state, logs, KPIs, faults, and effective configuration remain
// owned by their respective runtime collectors.
package topology

import (
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/mmt/mmt-studio-gnb/smo/internal/localid"
)

const (
	// CurrentSchemaVersion makes incompatible on-disk topology shapes fail
	// closed instead of being guessed or silently migrated.
	CurrentSchemaVersion = "mmt.smo.topology/v3"

	// These bounds match the repository's existing local NCI composition
	// invariant in smo/internal/webservice.composeNCI. They are not fallback
	// values: every gNB document must still provide its ID length explicitly.
	MinGNBIDLength int32 = 22
	MaxGNBIDLength int32 = 32
)

// Lifecycle separates an incomplete operator draft from an inventory entry
// that is eligible for runtime reconciliation.
type Lifecycle string

const (
	LifecycleDraft  Lifecycle = "draft"
	LifecycleActive Lifecycle = "active"
)

// DesiredRunState is the NfDeployment intent reconciled through the gNB's
// O-Cloud deployment manager (O2dms instantiate / terminate). It is independent
// from draft/active topology registration.
type DesiredRunState string

const (
	DesiredStopped DesiredRunState = "stopped"
	DesiredRunning DesiredRunState = "running"
)

// Role is the explicit managed-component function. No role is inferred from a
// component name, address, or referenced gNB.
type Role string

const (
	RoleOCUCP Role = "o-cu-cp"
	RoleOCUUP Role = "o-cu-up"
	RoleODU   Role = "o-du"
	RoleRIC   Role = "near-rt-ric"
)

// AuthMode identifies which local secret file supplies O1 client credentials.
// Secret contents never belong in the topology document.
type AuthMode string

const (
	AuthPasswordFile   AuthMode = "password-file"
	AuthPrivateKeyFile AuthMode = "private-key-file"
)

// ObservabilityScope is explicit relationship policy for the operations UI.
type ObservabilityScope string

const (
	ScopeGNB       ObservabilityScope = "gnb"
	ScopeRICDomain ObservabilityScope = "ric-domain"
)

// ObservabilityAuthMode makes an unauthenticated HTTP contract an explicit
// deployment decision instead of treating an omitted token path as a fallback.
type ObservabilityAuthMode string

const (
	ObservabilityAuthNone       ObservabilityAuthMode = "none"
	ObservabilityAuthBearerFile ObservabilityAuthMode = "bearer-file"
)

// Document is the complete persisted topology. Revision is incremented once
// for every successful atomic mutation and is used for optimistic concurrency.
type Document struct {
	SchemaVersion string      `json:"schema_version"`
	Revision      uint64      `json:"revision"`
	Components    []Component `json:"components"`
	GNBs          []GNB       `json:"gnbs"`
}

// Component is one CU, DU, or Near-RT RIC managed by the SMO. All endpoint
// locations are explicit; callers must not derive paths or ports from Role.
type Component struct {
	ID               string                  `json:"id"`
	Role             Role                    `json:"role"`
	ExpectedFunction ManagedFunctionIdentity `json:"expected_function"`
	O1               O1Endpoint              `json:"o1"`
	Observability    ObservabilityEndpoint   `json:"observability"`
	LocalOperator    LocalOperatorEndpoint   `json:"local_operator"`
}

// ManagedFunctionIdentity is the exact local CM identity expected during O1
// preflight. The two IDs select a ManagedElement and function instance without
// parsing a display DN. CU/DU class and key shapes mirror the checked-in NRM
// YANG; the RIC class label remains a local preflight contract.
type ManagedFunctionIdentity struct {
	ManagedElementID string `json:"managed_element_id"`
	FunctionID       string `json:"function_id"`
}

// O1Endpoint is the pinned NETCONF/SSH contract for one component.
type O1Endpoint struct {
	Address        string   `json:"address"`
	Username       string   `json:"username"`
	AuthMode       AuthMode `json:"auth_mode"`
	PasswordFile   string   `json:"password_file"`
	PrivateKeyFile string   `json:"private_key_file"`
	HostKey        string   `json:"host_key"`
}

// ObservabilityEndpoint is the component-owned, read-only operations contract.
// AuthMode records whether the deployment intentionally exposes the endpoint
// without authentication or supplies a bearer token through a protected file.
type ObservabilityEndpoint struct {
	Scope                   ObservabilityScope    `json:"scope"`
	SnapshotURL             string                `json:"snapshot_url"`
	EffectiveConfigURL      string                `json:"effective_config_url"`
	EffectiveConfigInstance string                `json:"effective_config_instance"`
	AuthMode                ObservabilityAuthMode `json:"auth_mode"`
	BearerTokenFile         string                `json:"bearer_token_file"`
}

// LocalOperatorEndpoint links to the component-owned restart-only
// configuration console. It is distinct from O1 configuration management.
type LocalOperatorEndpoint struct {
	URL                       string `json:"url"`
	MaintenanceCredentialFile string `json:"maintenance_credential_file"`
}

// GNB is the local topology document's canonical identity/PLMN record.
// Component references are explicit; allowing one RIC reference to appear in
// multiple gNB records is SMO product policy, not a TS 28.541 ownership rule.
type GNB struct {
	ID        string    `json:"id"`
	IDLength  int32     `json:"id_length"`
	Label     string    `json:"label"`
	Lifecycle Lifecycle `json:"lifecycle"`
	// DeploymentManagerID and VnfdID name the O-Cloud deployment manager
	// (O2ims inventory) and the VNF package (vnfdId, instantiated over the
	// manager's O2dms) this gNB is deployed from.
	DeploymentManagerID string          `json:"deployment_manager_id"`
	VnfdID              string          `json:"vnfd_id"`
	DesiredRunState     DesiredRunState `json:"desired_run_state"`
	PLMNs               []PLMN          `json:"plmns"`
	CUCPComponent       string          `json:"cu_cp"`
	CUUPComponents      []string        `json:"cu_ups"`
	DUComponents        []string        `json:"dus"`
	RICComponents       []string        `json:"rics"`
}

// PLMN is a structured identity, not a delimiter-dependent display string.
type PLMN struct {
	MCC string `json:"mcc"`
	MNC string `json:"mnc"`
}

// EmptyDocument returns the only valid empty topology state.
func EmptyDocument() Document {
	return Document{
		SchemaVersion: CurrentSchemaVersion,
		Components:    []Component{},
		GNBs:          []GNB{},
	}
}

// Validate checks the complete graph, including referential integrity and
// role correctness. It does not contact components or synthesize missing data.
func (d Document) Validate() error {
	var errs []error
	if d.SchemaVersion != CurrentSchemaVersion {
		errs = append(errs, fmt.Errorf("schema_version must be %q", CurrentSchemaVersion))
	}
	if d.Components == nil {
		errs = append(errs, errors.New("components must be a JSON array, not null or omitted"))
	}
	if d.GNBs == nil {
		errs = append(errs, errors.New("gnbs must be a JSON array, not null or omitted"))
	}

	components := make(map[string]Component, len(d.Components))
	for i, component := range d.Components {
		prefix := fmt.Sprintf("components[%d]", i)
		if err := component.validate(prefix); err != nil {
			errs = append(errs, err)
		}
		if _, exists := components[component.ID]; component.ID != "" && exists {
			errs = append(errs, fmt.Errorf("%s.id %q is duplicated", prefix, component.ID))
		}
		components[component.ID] = component
	}

	seenGNBs := make(map[string]struct{}, len(d.GNBs))
	componentOwners := make(map[string]string)
	for i, gnb := range d.GNBs {
		prefix := fmt.Sprintf("gnbs[%d]", i)
		if _, exists := seenGNBs[gnb.ID]; gnb.ID != "" && exists {
			errs = append(errs, fmt.Errorf("%s.id %q is duplicated", prefix, gnb.ID))
		}
		seenGNBs[gnb.ID] = struct{}{}
		if err := gnb.validate(prefix, components, componentOwners); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (c Component) validate(prefix string) error {
	var errs []error
	if err := localid.Validate(c.ID); err != nil {
		errs = append(errs, fmt.Errorf("%s.id: %w", prefix, err))
	}
	if !c.Role.valid() {
		errs = append(errs, fmt.Errorf("%s.role %q is not supported", prefix, c.Role))
	}
	if err := c.ExpectedFunction.validate(prefix + ".expected_function"); err != nil {
		errs = append(errs, err)
	}
	if c.Registered() {
		if err := c.O1.validate(prefix + ".o1"); err != nil {
			errs = append(errs, err)
		}
		if err := c.Observability.validate(prefix+".observability", c.Role); err != nil {
			errs = append(errs, err)
		}
		if err := c.LocalOperator.validate(prefix+".local_operator", c.Role); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Registered reports whether the component's O1 endpoint and vendor
// surfaces have been resolved from the NF's notifyO1Registration. Until
// the NF announces itself the component is identity only (O-RAN WG10 O1:
// the NF is deployed over O2 first, then registers); a draft gNB may hold
// such components, an active gNB may not.
func (c Component) Registered() bool {
	return c.O1.Address != "" || c.O1.HostKey != "" || c.Observability.SnapshotURL != "" || c.LocalOperator.URL != ""
}

// ComponentIDs lists every component the gNB references.
func (g GNB) ComponentIDs() []string {
	var ids []string
	if g.CUCPComponent != "" {
		ids = append(ids, g.CUCPComponent)
	}
	ids = append(ids, g.CUUPComponents...)
	ids = append(ids, g.DUComponents...)
	ids = append(ids, g.RICComponents...)
	return ids
}

func (r Role) valid() bool {
	switch r {
	case RoleOCUCP, RoleOCUUP, RoleODU, RoleRIC:
		return true
	default:
		return false
	}
}

// ManagedFunctionClass returns the local CM class label expected for a role.
// The CU/DU labels match the checked-in NRM YANG IOC lists. NearRTRICFunction
// is the SMO/RIC integration contract and is not attributed here to TS 28.541.
// Callers use the label with ExpectedFunction during strict O1 preflight.
func (r Role) ManagedFunctionClass() string {
	switch r {
	case RoleOCUCP:
		return "GNBCUCPFunction"
	case RoleOCUUP:
		return "GNBCUUPFunction"
	case RoleODU:
		return "GNBDUFunction"
	case RoleRIC:
		return "NearRTRICFunction"
	default:
		return ""
	}
}

func (i ManagedFunctionIdentity) validate(prefix string) error {
	var errs []error
	if i.ManagedElementID == "" || strings.TrimSpace(i.ManagedElementID) != i.ManagedElementID {
		errs = append(errs, fmt.Errorf("%s.managed_element_id must be non-empty and trimmed", prefix))
	}
	if i.FunctionID == "" || strings.TrimSpace(i.FunctionID) != i.FunctionID {
		errs = append(errs, fmt.Errorf("%s.function_id must be non-empty and trimmed", prefix))
	}
	return errors.Join(errs...)
}

func (e O1Endpoint) validate(prefix string) error {
	var errs []error
	if err := validateHostPort(e.Address); err != nil {
		errs = append(errs, fmt.Errorf("%s.address: %w", prefix, err))
	}
	if e.Username == "" || strings.TrimSpace(e.Username) != e.Username {
		errs = append(errs, fmt.Errorf("%s.username must be non-empty and trimmed", prefix))
	}
	switch e.AuthMode {
	case AuthPasswordFile:
		if err := validateAbsoluteFile(e.PasswordFile); err != nil {
			errs = append(errs, fmt.Errorf("%s.password_file: %w", prefix, err))
		}
		if e.PrivateKeyFile != "" {
			errs = append(errs, fmt.Errorf("%s.private_key_file must be empty for auth_mode %q", prefix, e.AuthMode))
		}
	case AuthPrivateKeyFile:
		if err := validateAbsoluteFile(e.PrivateKeyFile); err != nil {
			errs = append(errs, fmt.Errorf("%s.private_key_file: %w", prefix, err))
		}
		if e.PasswordFile != "" {
			errs = append(errs, fmt.Errorf("%s.password_file must be empty for auth_mode %q", prefix, e.AuthMode))
		}
	default:
		errs = append(errs, fmt.Errorf("%s.auth_mode must be %q or %q", prefix, AuthPasswordFile, AuthPrivateKeyFile))
	}
	if err := validatePinnedHostKey(e.HostKey); err != nil {
		errs = append(errs, fmt.Errorf("%s.host_key: %w", prefix, err))
	}
	return errors.Join(errs...)
}

func (e ObservabilityEndpoint) validate(prefix string, role Role) error {
	var errs []error
	wantScope := ScopeGNB
	if role == RoleRIC {
		wantScope = ScopeRICDomain
	}
	if e.Scope != wantScope {
		errs = append(errs, fmt.Errorf("%s.scope must be %q for role %q", prefix, wantScope, role))
	}
	if err := validateHTTPURL(e.SnapshotURL); err != nil {
		errs = append(errs, fmt.Errorf("%s.snapshot_url: %w", prefix, err))
	}
	if role == RoleRIC && e.EffectiveConfigURL == "" {
		// The checked-in Near-RT RIC has no effective CU/DU startup-config
		// contract. Absence is represented explicitly, never by a fake URL.
	} else if err := validateHTTPURL(e.EffectiveConfigURL); err != nil {
		errs = append(errs, fmt.Errorf("%s.effective_config_url: %w", prefix, err))
	}
	if e.EffectiveConfigURL == "" {
		if e.EffectiveConfigInstance != "" {
			errs = append(errs, fmt.Errorf("%s.effective_config_instance must be empty when effective_config_url is empty", prefix))
		}
	} else if e.EffectiveConfigInstance == "" || strings.TrimSpace(e.EffectiveConfigInstance) != e.EffectiveConfigInstance {
		errs = append(errs, fmt.Errorf("%s.effective_config_instance must be non-empty and trimmed", prefix))
	}
	switch e.AuthMode {
	case ObservabilityAuthNone:
		if e.BearerTokenFile != "" {
			errs = append(errs, fmt.Errorf("%s.bearer_token_file must be empty for auth_mode %q", prefix, e.AuthMode))
		}
	case ObservabilityAuthBearerFile:
		if err := validateAbsoluteFile(e.BearerTokenFile); err != nil {
			errs = append(errs, fmt.Errorf("%s.bearer_token_file: %w", prefix, err))
		}
	default:
		errs = append(errs, fmt.Errorf("%s.auth_mode must be %q or %q", prefix, ObservabilityAuthNone, ObservabilityAuthBearerFile))
	}
	return errors.Join(errs...)
}

func (e LocalOperatorEndpoint) validate(prefix string, role Role) error {
	var errs []error
	if role == RoleRIC && e.URL == "" {
		if e.MaintenanceCredentialFile != "" {
			errs = append(errs, fmt.Errorf("%s.maintenance_credential_file must be empty when url is empty", prefix))
		}
		return errors.Join(errs...)
	}
	if err := ValidateLocalOperatorURL(e.URL); err != nil {
		errs = append(errs, fmt.Errorf("%s.url: %w", prefix, err))
	}
	if err := validateAbsoluteFile(e.MaintenanceCredentialFile); err != nil {
		errs = append(errs, fmt.Errorf("%s.maintenance_credential_file: %w", prefix, err))
	}
	return errors.Join(errs...)
}

// ValidateLocalOperatorURL enforces the private component-console boundary.
// The SMO is the only browser-facing entry point: canonical topology may name
// only an explicit HTTP listener on a numeric loopback address, rooted exactly
// at /local-config/. This prevents a topology edit from turning the operator
// console proxy into a general network or filesystem request primitive.
func ValidateLocalOperatorURL(raw string) error {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return errors.New("must be a non-empty trimmed absolute URL")
	}
	u, err := url.ParseRequestURI(raw)
	if err != nil || u.Scheme != "http" || u.Host == "" || u.Opaque != "" {
		return errors.New("must be an absolute http URL")
	}
	if u.User != nil {
		return errors.New("must not embed credentials")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errors.New("must not contain a query or fragment")
	}
	if u.Path != "/local-config/" || u.RawPath != "" {
		return errors.New("path must be exactly /local-config/")
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return errors.New("host must be a numeric loopback IP literal")
	}
	portText := u.Port()
	if portText == "" {
		return errors.New("an explicit port is required")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return errors.New("port must be in range 1..65535")
	}
	return nil
}

func (g GNB) validate(prefix string, components map[string]Component, owners map[string]string) error {
	var errs []error
	if err := validateGNBIdentity(g.ID, g.IDLength); err != nil {
		errs = append(errs, fmt.Errorf("%s: %w", prefix, err))
	}
	if g.Label != "" && strings.TrimSpace(g.Label) != g.Label {
		errs = append(errs, fmt.Errorf("%s.label must be trimmed", prefix))
	}
	switch g.Lifecycle {
	case LifecycleDraft, LifecycleActive:
	default:
		errs = append(errs, fmt.Errorf("%s.lifecycle must be %q or %q", prefix, LifecycleDraft, LifecycleActive))
	}
	if err := localid.Validate(g.DeploymentManagerID); err != nil {
		errs = append(errs, fmt.Errorf("%s.deployment_manager_id: %w", prefix, err))
	}
	if err := localid.Validate(g.VnfdID); err != nil {
		errs = append(errs, fmt.Errorf("%s.vnfd_id: %w", prefix, err))
	}
	if g.DesiredRunState != DesiredStopped && g.DesiredRunState != DesiredRunning {
		errs = append(errs, fmt.Errorf("%s.desired_run_state must be %q or %q", prefix, DesiredStopped, DesiredRunning))
	}
	if g.PLMNs == nil {
		errs = append(errs, fmt.Errorf("%s.plmns must be a JSON array, not null or omitted", prefix))
	}
	seenPLMNs := make(map[string]struct{}, len(g.PLMNs))
	for i, plmn := range g.PLMNs {
		if err := plmn.validate(); err != nil {
			errs = append(errs, fmt.Errorf("%s.plmns[%d]: %w", prefix, i, err))
		}
		key := plmn.MCC + "|" + plmn.MNC
		if _, exists := seenPLMNs[key]; exists {
			errs = append(errs, fmt.Errorf("%s.plmns[%d] duplicates %s/%s", prefix, i, plmn.MCC, plmn.MNC))
		}
		seenPLMNs[key] = struct{}{}
	}
	if g.CUUPComponents == nil {
		errs = append(errs, fmt.Errorf("%s.cu_ups must be a JSON array, not null or omitted", prefix))
	}
	if g.DUComponents == nil {
		errs = append(errs, fmt.Errorf("%s.dus must be a JSON array, not null or omitted", prefix))
	}
	if g.RICComponents == nil {
		errs = append(errs, fmt.Errorf("%s.rics must be a JSON array, not null or omitted", prefix))
	}
	if g.Lifecycle == LifecycleActive {
		if g.CUCPComponent == "" {
			errs = append(errs, fmt.Errorf("%s.cu_cp is required when active", prefix))
		}
		if len(g.CUUPComponents) == 0 {
			errs = append(errs, fmt.Errorf("%s.cu_ups requires at least one component when active", prefix))
		}
		if len(g.DUComponents) == 0 {
			errs = append(errs, fmt.Errorf("%s.dus requires at least one component when active", prefix))
		}
		if len(g.PLMNs) == 0 {
			errs = append(errs, fmt.Errorf("%s.plmns requires at least one identity when active", prefix))
		}
	}

	seenRefs := make(map[string]string)
	if g.CUCPComponent != "" {
		if err := validateOwnedReference(prefix+".cu_cp", g.CUCPComponent, RoleOCUCP, g.ID, components, seenRefs, owners); err != nil {
			errs = append(errs, err)
		}
	}
	for i, id := range g.CUUPComponents {
		if err := validateOwnedReference(fmt.Sprintf("%s.cu_ups[%d]", prefix, i), id, RoleOCUUP, g.ID, components, seenRefs, owners); err != nil {
			errs = append(errs, err)
		}
	}
	for i, id := range g.DUComponents {
		if err := validateOwnedReference(fmt.Sprintf("%s.dus[%d]", prefix, i), id, RoleODU, g.ID, components, seenRefs, owners); err != nil {
			errs = append(errs, err)
		}
	}
	for i, id := range g.RICComponents {
		if err := validateReference(fmt.Sprintf("%s.rics[%d]", prefix, i), id, RoleRIC, components, seenRefs); err != nil {
			errs = append(errs, err)
		}
	}
	if g.Lifecycle == LifecycleActive {
		for _, id := range g.ComponentIDs() {
			if component, ok := components[id]; ok && !component.Registered() {
				errs = append(errs, fmt.Errorf("%s: component %q has not sent notifyO1Registration; an active gNB needs every component's O1 endpoint", prefix, id))
			}
		}
	}
	return errors.Join(errs...)
}

func validateOwnedReference(pathName, id string, want Role, gnbID string, components map[string]Component, seen, owners map[string]string) error {
	if err := validateReference(pathName, id, want, components, seen); err != nil {
		return err
	}
	if previous, exists := owners[id]; exists && previous != gnbID {
		return fmt.Errorf("%s reuses component %q already owned by gNB %q", pathName, id, previous)
	}
	owners[id] = gnbID
	return nil
}

func validateReference(pathName, id string, want Role, components map[string]Component, seen map[string]string) error {
	if id == "" {
		return fmt.Errorf("%s must be non-empty", pathName)
	}
	if previous, exists := seen[id]; exists {
		return fmt.Errorf("%s duplicates component reference from %s", pathName, previous)
	}
	seen[id] = pathName
	component, exists := components[id]
	if !exists {
		return fmt.Errorf("%s references unknown component %q", pathName, id)
	}
	if component.Role != want {
		return fmt.Errorf("%s references role %q; want %q", pathName, component.Role, want)
	}
	return nil
}

func validateGNBIdentity(id string, idLength int32) error {
	if idLength < MinGNBIDLength || idLength > MaxGNBIDLength {
		return fmt.Errorf("id_length must be in local configured range %d..%d", MinGNBIDLength, MaxGNBIDLength)
	}
	if id == "" || !allDigits(id) || (len(id) > 1 && id[0] == '0') {
		return errors.New("id must be a canonical unsigned decimal string")
	}
	n, ok := new(big.Int).SetString(id, 10)
	if !ok {
		return errors.New("id is not a decimal integer")
	}
	if n.BitLen() > int(idLength) {
		return fmt.Errorf("id does not fit in configured id_length %d", idLength)
	}
	return nil
}

func (p PLMN) validate() error {
	if !digitsInRange(p.MCC, 3, 3) {
		return fmt.Errorf("mcc must be exactly 3 decimal digits, got %q", p.MCC)
	}
	if !digitsInRange(p.MNC, 2, 3) {
		return fmt.Errorf("mnc must be 2..3 decimal digits, got %q", p.MNC)
	}
	return nil
}

func validateHostPort(raw string) error {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return errors.New("must be a non-empty trimmed host:port")
	}
	host, portText, err := net.SplitHostPort(raw)
	if err != nil {
		return fmt.Errorf("must be host:port: %w", err)
	}
	if host == "" {
		return errors.New("host must be non-empty")
	}
	if host == "*" {
		return errors.New("wildcard destination host is not allowed")
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		return errors.New("unspecified destination IP is not allowed")
	}
	portNumber, err := strconv.Atoi(portText)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return errors.New("port must be in range 1..65535")
	}
	return nil
}

func validateHTTPURL(raw string) error {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return errors.New("must be a non-empty trimmed absolute URL")
	}
	u, err := url.ParseRequestURI(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("must be an absolute http(s) URL")
	}
	if u.User != nil {
		return errors.New("must not embed credentials")
	}
	return nil
}

func validateAbsoluteFile(raw string) error {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return errors.New("must be a non-empty trimmed absolute file path")
	}
	if strings.IndexByte(raw, 0) >= 0 || (!filepath.IsAbs(raw) && !path.IsAbs(raw)) {
		return errors.New("must be an absolute file path")
	}
	return nil
}

func validatePinnedHostKey(raw string) error {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return errors.New("must be a non-empty trimmed OpenSSH public key")
	}
	_, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(raw))
	if err != nil {
		return fmt.Errorf("must be an OpenSSH public key: %w", err)
	}
	if len(strings.TrimSpace(string(rest))) != 0 {
		return errors.New("must contain exactly one OpenSSH public key")
	}
	return nil
}

func digitsInRange(value string, minLen, maxLen int) bool {
	return len(value) >= minLen && len(value) <= maxLen && allDigits(value)
}

func allDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func canonicalize(d *Document) {
	sort.Slice(d.Components, func(i, j int) bool { return d.Components[i].ID < d.Components[j].ID })
	sort.Slice(d.GNBs, func(i, j int) bool { return d.GNBs[i].ID < d.GNBs[j].ID })
	for i := range d.GNBs {
		g := &d.GNBs[i]
		sort.Slice(g.PLMNs, func(i, j int) bool {
			if g.PLMNs[i].MCC != g.PLMNs[j].MCC {
				return g.PLMNs[i].MCC < g.PLMNs[j].MCC
			}
			return g.PLMNs[i].MNC < g.PLMNs[j].MNC
		})
		sort.Strings(g.CUUPComponents)
		sort.Strings(g.DUComponents)
		sort.Strings(g.RICComponents)
	}
}

func cloneDocument(in Document) Document {
	out := in
	out.Components = append([]Component(nil), in.Components...)
	out.GNBs = make([]GNB, len(in.GNBs))
	for i, gnb := range in.GNBs {
		out.GNBs[i] = gnb
		out.GNBs[i].PLMNs = append([]PLMN(nil), gnb.PLMNs...)
		out.GNBs[i].CUUPComponents = cloneStrings(gnb.CUUPComponents)
		out.GNBs[i].DUComponents = cloneStrings(gnb.DUComponents)
		out.GNBs[i].RICComponents = cloneStrings(gnb.RICComponents)
	}
	if in.Components != nil && out.Components == nil {
		out.Components = []Component{}
	}
	if in.GNBs != nil && out.GNBs == nil {
		out.GNBs = []GNB{}
	}
	return out
}

// cloneStrings copies a slice and keeps an empty slice empty rather than
// nil: `rics: []` is a valid, required JSON array and must survive a clone.
func cloneStrings(in []string) []string {
	if in == nil {
		return nil
	}
	return append(make([]string, 0, len(in)), in...)
}
