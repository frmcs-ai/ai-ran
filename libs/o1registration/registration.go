// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package o1registration implements the O-RAN WG10 O1 registration
// notification as checked in locally:
//
//   - codecs/api/openapi/o1-interface/O1_RegistrationNotification.yaml
//     (NotifyO1Registration: NotificationHeader + registration attributes)
//   - codecs/api/openapi/o1-interface/O1_Notifications.yaml
//     (POST {notificationRecipientAddress}/ → 204)
//
// The NF (O-CU-CP, O-CU-UP, O-DU) is the notification sender: once its O1
// NETCONF server listens it announces itself to the SMO's
// notificationRecipientAddress (the TS 28.622 NtfSubscriptionControl
// attribute name the O1 document refers to). The SMO is the receiver and
// keeps the last registration per systemDN.
//
// The header and the common definitions (Uri, NotificationId, DateTime,
// SystemDN, AttributeNameValuePairSet) are those of 3GPP TS 28.623
// TS28623_ComDefs.yaml, which the local O1 documents reference.
package o1registration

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
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// NotificationTypeO1Registration is the O1NotificationTypes enum value.
const NotificationTypeO1Registration = "notifyO1Registration"

// AttributeNameValuePair is one entry of TS 28.623 AttributeNameValuePairSet.
type AttributeNameValuePair struct {
	AttributeName  string `json:"attributeName"`
	AttributeValue string `json:"attributeValue"`
}

// Attribute names carried in additionalInformation. The schema's
// extension point is the only place for values the registration
// attributes do not cover; these names are vendor definitions.
const (
	AttrNetconfPort                    = "netconfPort"
	AttrNetconfSSHHostKey              = "netconfSshHostKey"
	AttrVendorObservabilitySnapshotURL = "vendorObservabilitySnapshotUrl"
	AttrVendorEffectiveConfigURL       = "vendorEffectiveConfigUrl"
	AttrVendorEffectiveConfigInstance  = "vendorEffectiveConfigInstance"
	AttrVendorLocalConfigURL           = "vendorLocalConfigUrl"
)

// NotifyO1Registration is the notification body: the NotificationHeader
// (required href, notificationId, notificationType, eventTime, systemDN)
// plus the registration attributes (oamIpAddress required).
type NotifyO1Registration struct {
	Href             string `json:"href"`
	NotificationID   int64  `json:"notificationId"`
	NotificationType string `json:"notificationType"`
	EventTime        string `json:"eventTime"`
	SystemDN         string `json:"systemDN"`

	SerialNumber          string                   `json:"serialNumber,omitempty"`
	VendorName            string                   `json:"vendorName,omitempty"`
	OamIPAddress          string                   `json:"oamIpAddress"`
	MacAddress            string                   `json:"macAddress,omitempty"`
	UnitFamily            string                   `json:"unitFamily,omitempty"`
	UnitType              string                   `json:"unitType,omitempty"`
	ModelNumber           string                   `json:"modelNumber,omitempty"`
	SoftwareVersion       string                   `json:"softwareVersion,omitempty"`
	SoftwareName          string                   `json:"softwareName,omitempty"`
	RestartReason         string                   `json:"restartReason,omitempty"`
	ManufactureDate       string                   `json:"manufactureDate,omitempty"`
	LastServiceDate       string                   `json:"lastServiceDate,omitempty"`
	AdditionalInformation []AttributeNameValuePair `json:"additionalInformation,omitempty"`
}

// Validate enforces the schema's required fields and types.
func (n NotifyO1Registration) Validate() error {
	var errs []error
	if parsed, err := url.Parse(n.Href); err != nil || parsed.Scheme == "" || parsed.Host == "" {
		errs = append(errs, errors.New("href must be an absolute URI"))
	}
	if n.NotificationID <= 0 {
		errs = append(errs, errors.New("notificationId must be a positive integer"))
	}
	if n.NotificationType != NotificationTypeO1Registration {
		errs = append(errs, fmt.Errorf("notificationType must be %q", NotificationTypeO1Registration))
	}
	if _, err := time.Parse(time.RFC3339, n.EventTime); err != nil {
		errs = append(errs, errors.New("eventTime must be an RFC 3339 date-time"))
	}
	if !strings.HasPrefix(n.SystemDN, "ManagedElement=") || len(n.SystemDN) <= len("ManagedElement=") {
		errs = append(errs, errors.New("systemDN must be a distinguished name starting with ManagedElement="))
	}
	if net.ParseIP(n.OamIPAddress) == nil {
		errs = append(errs, errors.New("oamIpAddress must be an IPv4 or IPv6 address"))
	}
	for i, pair := range n.AdditionalInformation {
		if strings.TrimSpace(pair.AttributeName) == "" {
			errs = append(errs, fmt.Errorf("additionalInformation[%d].attributeName is required", i))
		}
	}
	return errors.Join(errs...)
}

// Attribute returns one additionalInformation value.
func (n NotifyO1Registration) Attribute(name string) (string, bool) {
	for _, pair := range n.AdditionalInformation {
		if pair.AttributeName == name {
			return pair.AttributeValue, true
		}
	}
	return "", false
}

// ManagedElementID is the value of the systemDN's ManagedElement RDN.
func (n NotifyO1Registration) ManagedElementID() string {
	return strings.TrimPrefix(n.SystemDN, "ManagedElement=")
}

// SystemDN builds the DN of a ManagedElement.
func SystemDN(managedElementID string) string { return "ManagedElement=" + managedElementID }

// ───── NF side ─────────────────────────────────────────────────────

// SenderConfig is the NF's registration policy: where to announce and
// what to say about itself. Keys mirror the notification attributes.
type SenderConfig struct {
	Enable                       bool          `yaml:"enable"`
	NotificationRecipientAddress string        `yaml:"notification_recipient_address"`
	VendorName                   string        `yaml:"vendor_name"`
	UnitFamily                   string        `yaml:"unit_family"`
	UnitType                     string        `yaml:"unit_type"`
	ModelNumber                  string        `yaml:"model_number"`
	SerialNumber                 string        `yaml:"serial_number"`
	SoftwareName                 string        `yaml:"software_name"`
	HTTPTimeout                  time.Duration `yaml:"http_timeout"`
	RetryInterval                time.Duration `yaml:"retry_interval"`
}

// Validate checks the policy when enabled.
func (c SenderConfig) Validate() error {
	if !c.Enable {
		return nil
	}
	var errs []error
	if err := ValidateRecipientAddress(c.NotificationRecipientAddress); err != nil {
		errs = append(errs, fmt.Errorf("notification_recipient_address: %w", err))
	}
	for name, value := range map[string]string{"vendor_name": c.VendorName, "unit_type": c.UnitType, "software_name": c.SoftwareName} {
		if strings.TrimSpace(value) == "" {
			errs = append(errs, fmt.Errorf("%s is required", name))
		}
	}
	if c.HTTPTimeout <= 0 || c.RetryInterval <= 0 {
		errs = append(errs, errors.New("http_timeout and retry_interval must be positive"))
	}
	return errors.Join(errs...)
}

// ValidateRecipientAddress accepts an absolute http(s) URL; plain HTTP
// only toward an explicit numeric loopback address.
func ValidateRecipientAddress(value string) error {
	parsed, err := url.ParseRequestURI(value)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("must be an absolute HTTP(S) URL without credentials, query, or fragment")
	}
	if parsed.Scheme == "http" {
		host, _, splitErr := net.SplitHostPort(parsed.Host)
		ip := net.ParseIP(host)
		if splitErr != nil || ip == nil || !ip.IsLoopback() {
			return errors.New("plain HTTP recipients must be explicit numeric loopback addresses with a port")
		}
	}
	return nil
}

// Logger is the minimal contract shared across NF packages.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
}

// Sender announces one NotifyO1Registration until the recipient accepts
// it with 204.
type Sender struct {
	Config Config
	HTTP   *http.Client
	Log    Logger
}

// Config is the runtime form of SenderConfig.
type Config = SenderConfig

// NewSender wires a bounded, redirect-free client.
func NewSender(config SenderConfig, log Logger) (*Sender, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	return &Sender{Config: config, Log: log, HTTP: &http.Client{Timeout: config.HTTPTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("o1 registration: redirects are not allowed")
		}}}, nil
}

// Send posts the notification once. A 204 is success; anything else is
// an error.
func (s *Sender) Send(ctx context.Context, notification NotifyO1Registration) error {
	if err := notification.Validate(); err != nil {
		return err
	}
	body, err := json.Marshal(notification)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Config.NotificationRecipientAddress, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := s.HTTP.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("notification recipient answered HTTP %d", response.StatusCode)
	}
	return nil
}

// Announce sends the notification, retrying every RetryInterval until it
// is accepted or ctx ends. It returns when accepted.
func (s *Sender) Announce(ctx context.Context, notification NotifyO1Registration) {
	for {
		err := s.Send(ctx, notification)
		if err == nil {
			if s.Log != nil {
				s.Log.Infof("[o1/registration] %s registered at %s", notification.SystemDN, s.Config.NotificationRecipientAddress)
			}
			return
		}
		if s.Log != nil {
			s.Log.Warnf("[o1/registration] %s not accepted by %s: %v (retry in %s)", notification.SystemDN, s.Config.NotificationRecipientAddress, err, s.Config.RetryInterval)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.Config.RetryInterval):
		}
	}
}

// ───── SMO side ────────────────────────────────────────────────────

// Registration is a received notification with its receipt time.
type Registration struct {
	Notification NotifyO1Registration `json:"notification"`
	ReceivedAt   time.Time            `json:"receivedAt"`
	RemoteAddr   string               `json:"remoteAddr"`
}

// Store keeps the last registration per systemDN in one JSON file.
type Store struct {
	path string

	mu            sync.RWMutex
	registrations map[string]Registration
}

// OpenStore loads the registrations file (absent is empty).
func OpenStore(path string) (*Store, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("o1 registrations file must be an absolute path")
	}
	store := &Store{path: path, registrations: map[string]Registration{}}
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	var persisted map[string]Registration
	if err := json.Unmarshal(body, &persisted); err != nil {
		return nil, fmt.Errorf("o1 registrations file: %w", err)
	}
	for dn, registration := range persisted {
		if err := registration.Notification.Validate(); err != nil || registration.Notification.SystemDN != dn {
			return nil, fmt.Errorf("o1 registrations file: entry %q is invalid", dn)
		}
	}
	store.registrations = persisted
	return store, nil
}

// Put records a registration and persists the file atomically.
func (s *Store) Put(registration Registration) error {
	if err := registration.Notification.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.registrations[registration.Notification.SystemDN] = registration
	body, err := json.MarshalIndent(s.registrations, "", "  ")
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(s.path), ".o1-registrations-*")
	if err != nil {
		return err
	}
	name := temporary.Name()
	if _, err := temporary.Write(append(body, '\n')); err != nil {
		_ = temporary.Close()
		_ = os.Remove(name)
		return err
	}
	if err := errors.Join(temporary.Chmod(0o600), temporary.Sync(), temporary.Close()); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Rename(name, s.path)
}

// Lookup returns the registration of a systemDN.
func (s *Store) Lookup(systemDN string) (Registration, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	registration, ok := s.registrations[systemDN]
	return registration, ok
}

// List returns every registration ordered by systemDN.
func (s *Store) List() []Registration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	dns := make([]string, 0, len(s.registrations))
	for dn := range s.registrations {
		dns = append(dns, dn)
	}
	sort.Strings(dns)
	out := make([]Registration, 0, len(dns))
	for _, dn := range dns {
		out = append(out, s.registrations[dn])
	}
	return out
}

// Receiver serves `POST /` of O1_Notifications.yaml for the
// notifyO1Registration body.
type Receiver struct {
	Store        *Store
	MaxBodyBytes int64
	Log          Logger
	Now          func() time.Time
}

func (r Receiver) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Store == nil || r.MaxBodyBytes <= 0 {
		http.Error(w, "notification receiver is not configured", http.StatusServiceUnavailable)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(request.Body, r.MaxBodyBytes+1))
	if err != nil || int64(len(raw)) > r.MaxBodyBytes {
		http.Error(w, "notification body is unreadable or exceeds the configured bound", http.StatusRequestEntityTooLarge)
		return
	}
	var notification NotifyO1Registration
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&notification); err != nil {
		http.Error(w, "notification body: "+err.Error(), http.StatusBadRequest)
		return
	}
	if _, err := decoder.Token(); err != io.EOF {
		http.Error(w, "notification body has trailing data", http.StatusBadRequest)
		return
	}
	if err := notification.Validate(); err != nil {
		http.Error(w, "notifyO1Registration: "+err.Error(), http.StatusBadRequest)
		return
	}
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	if err := r.Store.Put(Registration{Notification: notification, ReceivedAt: now(), RemoteAddr: request.RemoteAddr}); err != nil {
		http.Error(w, "store registration: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if r.Log != nil {
		r.Log.Infof("[o1/registration] %s registered from %s (oamIpAddress %s, %s %s)", notification.SystemDN, request.RemoteAddr, notification.OamIPAddress, notification.VendorName, notification.UnitType)
	}
	w.WriteHeader(http.StatusNoContent)
}
