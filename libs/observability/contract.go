// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package observability defines the single machine-to-machine telemetry
// contract shared by every gNB control-plane component and the SMO.
package observability

import (
	"errors"
	"fmt"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const SchemaVersion = "mmt.gnb.observability/v2"

var (
	logModulePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	logIDPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	rntiPattern      = regexp.MustCompile(`^0x[0-9a-f]{4}$`)
)

type Health struct {
	Healthy bool   `json:"healthy"`
	Status  string `json:"status"`
}

type LogEntry struct {
	MessageContext *logpkg.MessageContext `json:"message_context,omitempty"`
	Sequence       uint64                 `json:"sequence"`
	At             time.Time              `json:"at"`
	Level          string                 `json:"level"`
	Layer          string                 `json:"layer"`
	Module         string                 `json:"module"`
	RunID          string                 `json:"run_id,omitempty"`
	GNBID          string                 `json:"gnb_id,omitempty"`
	CorrelationID  string                 `json:"correlation_id,omitempty"`
	Entity         *Entity                `json:"entity,omitempty"`
	Association    *Association           `json:"association,omitempty"`
	// SFN and Slot are the producer's own radio time when it has one (the
	// DU's MAC clock at emission); CU records carry none.
	SFN     string `json:"sfn,omitempty"`
	Slot    string `json:"slot,omitempty"`
	Message string `json:"message"`
}

// Association is filterable lifecycle evidence for NG, E1, F1, E2 and
// nFAPI boundaries. It deliberately reports transport and procedure as
// separate facts: an SCTP association becoming available is not the same as
// the corresponding NG/E1/F1/E2 Setup procedure completing.
type Association struct {
	Event          string `json:"event"`
	Interface      string `json:"interface"`
	State          string `json:"state"`
	Transport      string `json:"transport"`
	Procedure      string `json:"procedure,omitempty"`
	LocalEndpoint  string `json:"local_endpoint,omitempty"`
	RemoteEndpoint string `json:"remote_endpoint,omitempty"`
	AssociationID  string `json:"association_id,omitempty"`
	PeerNode       string `json:"peer_node,omitempty"`
	PPID           string `json:"ppid,omitempty"`
	Streams        string `json:"streams,omitempty"`
}

// Entity contains filterable radio/procedure identifiers. Subscriber
// identities and authentication material are deliberately absent: UEID is a
// deployment-owned alias suitable for operator display.
type Entity struct {
	CellID       string `json:"cell_id,omitempty"`
	UEID         string `json:"ue_id,omitempty"`
	RNTI         string `json:"rnti,omitempty"`
	CUUEF1APID   string `json:"cu_ue_f1ap_id,omitempty"`
	DUUEF1APID   string `json:"du_ue_f1ap_id,omitempty"`
	RANUENGAPID  string `json:"ran_ue_ngap_id,omitempty"`
	PDUSessionID string `json:"pdu_session_id,omitempty"`
	SRBID        string `json:"srb_id,omitempty"`
	DRBID        string `json:"drb_id,omitempty"`
}

type KPI struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

type Fault struct {
	ID       string    `json:"id"`
	Severity string    `json:"severity"`
	Source   string    `json:"source"`
	Problem  string    `json:"problem"`
	At       time.Time `json:"at"`
}

// Document is the complete response body of /api/v1/observability. The
// component identity, gNB association, polling policy, and configuration link
// remain deployment configuration owned by the SMO target inventory.
type Document struct {
	SchemaVersion string     `json:"schema_version"`
	GeneratedAt   time.Time  `json:"generated_at"`
	Health        Health     `json:"health"`
	Logs          []LogEntry `json:"logs"`
	KPIs          []KPI      `json:"kpis"`
	Faults        []Fault    `json:"faults"`
}

func (d Document) Validate() error {
	var errs []error
	if d.SchemaVersion != SchemaVersion {
		errs = append(errs, fmt.Errorf("schema_version must equal %q", SchemaVersion))
	}
	if d.GeneratedAt.IsZero() {
		errs = append(errs, errors.New("generated_at is required"))
	}
	if strings.TrimSpace(d.Health.Status) == "" {
		errs = append(errs, errors.New("health.status is required"))
	}
	if d.Logs == nil || d.KPIs == nil || d.Faults == nil {
		errs = append(errs, errors.New("logs, kpis, and faults must be JSON arrays"))
	}
	for i, entry := range d.Logs {
		prefix := fmt.Sprintf("logs[%d]", i)
		if entry.Sequence == 0 || entry.At.IsZero() || strings.TrimSpace(entry.Message) == "" {
			errs = append(errs, fmt.Errorf("%s requires sequence, at, and message", prefix))
		}
		switch entry.Level {
		case "DEBUG", "INFO", "WARN", "ERROR":
		default:
			errs = append(errs, fmt.Errorf("%s.level must be DEBUG, INFO, WARN, or ERROR", prefix))
		}
		if !logModulePattern.MatchString(entry.Layer) {
			errs = append(errs, fmt.Errorf("%s.layer must be a lower-case layer identifier", prefix))
		}
		if !logModulePattern.MatchString(entry.Module) {
			errs = append(errs, fmt.Errorf("%s.module must be a lower-case module identifier", prefix))
		}
		for name, value := range map[string]string{
			"run_id": entry.RunID, "gnb_id": entry.GNBID, "correlation_id": entry.CorrelationID,
		} {
			if value != "" && !logIDPattern.MatchString(value) {
				errs = append(errs, fmt.Errorf("%s.%s must be a 1-128 character identifier", prefix, name))
			}
		}
		if entry.Entity != nil {
			if err := entry.Entity.validate(prefix + ".entity"); err != nil {
				errs = append(errs, err)
			}
		}
		if entry.MessageContext != nil {
			if err := entry.MessageContext.Validate(); err != nil {
				errs = append(errs, fmt.Errorf("%s.message_context: %w", prefix, err))
			}
		}
		if entry.Association != nil {
			if err := entry.Association.validate(prefix + ".association"); err != nil {
				errs = append(errs, err)
			}
		}
	}
	for i, kpi := range d.KPIs {
		if strings.TrimSpace(kpi.Name) == "" {
			errs = append(errs, fmt.Errorf("kpis[%d].name is required", i))
		}
	}
	for i, fault := range d.Faults {
		if strings.TrimSpace(fault.ID) == "" || strings.TrimSpace(fault.Severity) == "" || strings.TrimSpace(fault.Problem) == "" || fault.At.IsZero() {
			errs = append(errs, fmt.Errorf("faults[%d] requires id, severity, problem, and at", i))
		}
	}
	return errors.Join(errs...)
}

func (a Association) validate(prefix string) error {
	var errs []error
	for name, value := range map[string]string{
		"event": a.Event, "interface": a.Interface, "state": a.State, "transport": a.Transport,
	} {
		if !logIDPattern.MatchString(value) {
			errs = append(errs, fmt.Errorf("%s.%s must be a 1-128 character identifier", prefix, name))
		}
	}
	for name, value := range map[string]string{
		"procedure": a.Procedure, "association_id": a.AssociationID, "peer_node": a.PeerNode,
	} {
		if value != "" && !logIDPattern.MatchString(value) {
			errs = append(errs, fmt.Errorf("%s.%s must be a 1-128 character identifier", prefix, name))
		}
	}
	for name, value := range map[string]string{"local_endpoint": a.LocalEndpoint, "remote_endpoint": a.RemoteEndpoint} {
		if value != "" && (value != strings.TrimSpace(value) || len(value) > 255 || strings.ContainsAny(value, "\r\n\t")) {
			errs = append(errs, fmt.Errorf("%s.%s must be a trimmed endpoint of at most 255 characters", prefix, name))
		}
	}
	for name, value := range map[string]string{"ppid": a.PPID, "streams": a.Streams} {
		if value == "" {
			continue
		}
		if _, err := strconv.ParseUint(value, 10, 32); err != nil {
			errs = append(errs, fmt.Errorf("%s.%s must be an unsigned decimal integer", prefix, name))
		}
	}
	return errors.Join(errs...)
}

func (e Entity) validate(prefix string) error {
	var errs []error
	values := map[string]string{
		"cell_id": e.CellID, "ue_id": e.UEID,
	}
	for name, value := range values {
		if value != "" && !logIDPattern.MatchString(value) {
			errs = append(errs, fmt.Errorf("%s.%s must be a 1-128 character identifier", prefix, name))
		}
	}
	if e.RNTI != "" && !rntiPattern.MatchString(e.RNTI) {
		errs = append(errs, fmt.Errorf("%s.rnti must use canonical 0x0000 hexadecimal form", prefix))
	}
	for name, value := range map[string]string{
		"cu_ue_f1ap_id": e.CUUEF1APID,
		"du_ue_f1ap_id": e.DUUEF1APID,
	} {
		if value == "" {
			continue
		}
		if _, err := strconv.ParseUint(value, 10, 32); err != nil {
			errs = append(errs, fmt.Errorf("%s.%s must be an unsigned 32-bit decimal value", prefix, name))
		}
	}
	if e.RANUENGAPID != "" {
		if _, err := strconv.ParseUint(e.RANUENGAPID, 10, 64); err != nil {
			errs = append(errs, fmt.Errorf("%s.ran_ue_ngap_id must be an unsigned decimal value", prefix))
		}
	}
	for name, value := range map[string]string{
		"pdu_session_id": e.PDUSessionID, "srb_id": e.SRBID, "drb_id": e.DRBID,
	} {
		if value == "" {
			continue
		}
		if _, err := strconv.ParseUint(value, 10, 8); err != nil {
			errs = append(errs, fmt.Errorf("%s.%s must be an unsigned 8-bit decimal value", prefix, name))
		}
	}
	if e == (Entity{}) {
		errs = append(errs, fmt.Errorf("%s must contain at least one identifier", prefix))
	}
	return errors.Join(errs...)
}
