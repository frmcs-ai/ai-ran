// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package oam holds the Near-RT RIC's O1 surface: the NETCONF/SSH
// server, FM alarms, PM counters, RFC 5277 notification fan-out, and
// an outbound VES collector client. Mirrors ocu/internal/oam in
// structure but publishes RIC-shape data (xApp inventory, E2 association
// state, slice policy enforcement).
package oam

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/o1registration"
	"github.com/mmt/mmt-studio-gnb/ric/internal/oam/netconf"
)

// Config groups the OAM listeners.
type Config struct {
	NETCONF                  netconf.Config `yaml:"netconf"`
	VES                      VESConfig      `yaml:"ves"`
	NotificationQueueEntries int            `yaml:"notification_queue_entries"`
	AlarmHistoryEntries      int            `yaml:"alarm_history_entries"`
	// Registration is the O-RAN WG10 notifyO1Registration policy: once the
	// NETCONF listener is up the RIC announces its O1 endpoint to the SMO.
	Registration o1registration.SenderConfig `yaml:"registration"`
}

func (c Config) Enabled() bool { return c.NETCONF.Enable || c.VES.Enable }

// Validate treats OAM resource bounds as explicit local policy; no normative
// O-RAN O1 text is checked in for deriving deployment timer or capacity values.
func (c Config) Validate() error {
	if !c.Enabled() {
		return nil
	}
	if c.NotificationQueueEntries <= 0 || c.AlarmHistoryEntries <= 0 {
		return fmt.Errorf("oam: notification_queue_entries and alarm_history_entries must be > 0")
	}
	if err := c.NETCONF.Validate(); err != nil {
		return err
	}
	if err := c.VES.Validate(); err != nil {
		return err
	}
	if err := c.Registration.Validate(); err != nil {
		return fmt.Errorf("oam: registration: %w", err)
	}
	if c.Registration.Enable && !c.NETCONF.Enable {
		return fmt.Errorf("oam: registration.enable requires netconf.enable (there is no O1 endpoint to announce)")
	}
	return nil
}

// ManagedElementIDs lists the ManagedElement instances in the running
// O1 datastore — the systemDN candidates for notifyO1Registration.
func (s *Server) ManagedElementIDs() []string {
	var ids []string
	for id := range s.ds.Running().ManagedElement {
		ids = append(ids, id)
	}
	return ids
}

// Logger is the minimal contract.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Alarm mirrors the 3GPP FM shape.
type Alarm struct {
	Source    string
	EventType string
	Severity  string
	Cause     string
	Detail    string
}

// Server is the RIC's O1 surface.
type Server struct {
	cfg Config
	log Logger
	ds  *netconf.Datastore
	nc  *netconf.Server
	ves *VESClient
	not *notifier

	mu     sync.Mutex
	alarms []Alarm
}

func New(cfg Config, log Logger) (*Server, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	ds := netconf.NewDatastore()
	if p := cfg.NETCONF.StorePath; p != "" {
		if err := ds.SetStorePath(p); err != nil {
			return nil, fmt.Errorf("netconf: load store %s: %w", p, err)
		} else {
			log.Infof("[netconf] persisting running tier to %s", p)
		}
	}
	s := &Server{cfg: cfg, log: log, ds: ds, not: newNotifier(cfg.NotificationQueueEntries)}
	if cfg.NETCONF.Enable {
		nc, err := netconf.NewServer(cfg.NETCONF, ds, log)
		if err != nil {
			return nil, err
		}
		s.nc = nc
	}
	if cfg.VES.Enable {
		ves, err := NewVESClient(cfg.VES, log)
		if err != nil {
			return nil, err
		}
		s.ves = ves
	}
	return s, nil
}

func (s *Server) Start(ctx context.Context) error {
	if s.nc == nil {
		return nil
	}
	return s.nc.Start(ctx)
}

func (s *Server) Stop() {
	if s.nc != nil {
		s.nc.Stop()
	}
}

// SubscribeNotifications registers a NETCONF-style notification
// subscriber. Returns the subscription id + channel; caller must
// call UnsubscribeNotifications.
func (s *Server) SubscribeNotifications() (uint64, <-chan Notification) {
	return s.not.Subscribe()
}

func (s *Server) UnsubscribeNotifications(id uint64) {
	s.not.Unsubscribe(id)
}

func (s *Server) PublishAlarm(a Alarm) {
	s.mu.Lock()
	s.alarms = append(s.alarms, a)
	if len(s.alarms) > s.cfg.AlarmHistoryEntries {
		s.alarms = append([]Alarm(nil), s.alarms[len(s.alarms)-s.cfg.AlarmHistoryEntries:]...)
	}
	s.mu.Unlock()
	s.log.Infof("[oam] alarm %s/%s sev=%s cause=%s", a.Source, a.EventType, a.Severity, a.Cause)
	s.not.publish(Notification{
		EventTime: time.Now(),
		Kind:      "alarm",
		Source:    a.Source,
		Body:      a,
	})
	// Stream to active NETCONF <create-subscription> sessions
	// (RFC 5277) as an ietf-alarms notification.
	if s.nc != nil {
		s.nc.Notifier().PublishAlarm(a.Source, a.EventType, a.Severity, a.Cause)
	}
	if s.ves != nil {
		go func(a Alarm) {
			ctx, cancel := context.WithTimeout(context.Background(), s.cfg.VES.RequestTimeout)
			defer cancel()
			if err := s.ves.Post(ctx, a); err != nil {
				s.log.Warnf("[oam/ves] alarm: %v", err)
			}
		}(a)
	}
}

func (s *Server) PublishCounter(name string, value int64) {
	s.log.Infof("[oam] counter %s=%d", name, value)
	s.not.publish(Notification{
		EventTime: time.Now(),
		Kind:      "counter",
		Source:    name,
		Body:      value,
	})
	if s.nc != nil {
		s.nc.Notifier().PublishCounter(name, value)
	}
}

func (s *Server) Alarms() []Alarm {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Alarm, len(s.alarms))
	copy(out, s.alarms)
	return out
}
