// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package oam wraps the CU O1 surface: the NETCONF/SSH server in
// ocu/internal/oam/netconf, plus per-CU FM (alarms) and PM (counters)
// stores. The package mirrors odu/internal/oam in structure but
// publishes CU-shape data (NG association state, PDU session counts,
// per-DU connection state).
package oam

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/mmt/mmt-studio-gnb/ocu/internal/oam/netconf"
)

// Config groups the OAM listeners.
type Config struct {
	NETCONF netconf.Config `yaml:"netconf"`
	VES     VESConfig      `yaml:"ves"`
	PM      PMConfig       `yaml:"pm"`
}

// Logger is the minimal contract.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Server is the CU's O1 surface.
type Server struct {
	cfg Config
	log Logger
	ds  *netconf.Datastore
	nc  *netconf.Server
	ves *VESClient
	pm  *PMWriter
	not *notifier

	mu     sync.Mutex
	alarms []Alarm

	pmTicker  *time.Ticker
	pmSampler func() map[string]uint64 // counter snapshot for PM files
	stop      chan struct{}
}

// SetPMSampleSource installs a counter-snapshot function the PM file
// writer samples each granularity period (TS 28.532). Typically the
// cpCounters/upCounters Snapshot. Safe to call before Start.
func (s *Server) SetPMSampleSource(fn func() map[string]uint64) {
	s.mu.Lock()
	s.pmSampler = fn
	s.mu.Unlock()
}

// Alarm mirrors the 3GPP FM shape.
type Alarm struct {
	Source    string
	EventType string
	Severity  string
	Cause     string
	Detail    string
}

// New constructs an unstarted Server.
func New(cfg Config, log Logger) (*Server, error) {
	if cfg.NETCONF.NotificationQueueEntries <= 0 {
		return nil, errors.New("oam: NETCONF notification queue capacity must be explicitly configured and positive")
	}
	ds := netconf.NewDatastore()
	s := &Server{
		cfg:  cfg,
		log:  log,
		ds:   ds,
		not:  newNotifier(cfg.NETCONF.NotificationQueueEntries),
		stop: make(chan struct{}),
	}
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
	if cfg.PM.Enable {
		pm, err := NewPMWriter(cfg.PM, log)
		if err != nil {
			return nil, err
		}
		s.pm = pm
	}
	return s, nil
}

// Start launches the NETCONF listener + PM file scheduler.
func (s *Server) Start(ctx context.Context) error {
	if s.nc != nil {
		if err := s.nc.Start(ctx); err != nil {
			return err
		}
	}
	if s.pm != nil {
		s.pmTicker = time.NewTicker(time.Duration(s.cfg.PM.GranularitySec) * time.Second)
		go s.pmLoop(ctx)
	}
	return nil
}

// Stop tears everything down.
func (s *Server) Stop() {
	close(s.stop)
	if s.pmTicker != nil {
		s.pmTicker.Stop()
	}
	if s.nc != nil {
		s.nc.Stop()
	}
}

func (s *Server) pmLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.stop:
			return
		case <-s.pmTicker.C:
			// Snapshot the current counters into the PM file's
			// granularity period, then flush if the period elapsed.
			s.mu.Lock()
			sampler := s.pmSampler
			s.mu.Unlock()
			pmSampleAndFlush(s.pm, sampler, s.log)
		}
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

// PublishAlarm records one FM event. The event is:
//   - appended to the in-memory active-alarm list
//   - fanned out to NETCONF notification subscribers
//   - POSTed to the VES collector when configured.
func (s *Server) PublishAlarm(a Alarm) {
	s.mu.Lock()
	s.alarms = append(s.alarms, a)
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
			ctx, cancel := context.WithTimeout(context.Background(), s.cfg.VES.HTTPTimeout)
			defer cancel()
			if err := s.ves.Post(ctx, a); err != nil {
				s.log.Warnf("[oam/ves] alarm: %v", err)
			}
		}(a)
	}
}

// PublishCounter records one PM sample. Goes to the PM file writer
// (if enabled) + notification subscribers.
func (s *Server) PublishCounter(name string, value int64) {
	s.log.Infof("[oam] counter %s=%d", name, value)
	if s.pm != nil {
		s.pm.Append(PMSample{At: time.Now(), Name: name, Value: value})
	}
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

// Alarms returns a snapshot.
func (s *Server) Alarms() []Alarm {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Alarm, len(s.alarms))
	copy(out, s.alarms)
	return out
}

// Nop preserves the old shim contract for tests that don't need a
// real listener.
type Nop struct{}

func (Nop) Start() error                 { return nil }
func (Nop) Stop()                        {}
func (Nop) PublishAlarm(Alarm)           {}
func (Nop) PublishCounter(string, int64) {}
