// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package notify is the SMO's NETCONF notification consumer.
//
// Every connected NE can emit RFC 5277 NETCONF notifications
// describing alarms, configuration changes, and PM milestones. The
// SMO's o1.Manager already routes them to a registered consumer;
// this package implements that consumer so they reach:
//
//   - the audit recorder (event-style row per notification), and
//   - the alarm correlator (notifications carrying alarm semantics
//     turn into raise/clear transitions).
//
// Notifications are stripped of XML envelope and classified by a
// local rule set over the element names seen in configured NE notifications.
// Everything else falls through as an "info" audit event so the operator
// still sees the trail.
package notify

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/mmt/mmt-studio-gnb/smo/internal/audit"
	"github.com/mmt/mmt-studio-gnb/smo/internal/o1"
)

// AlarmSink is the narrow alarm-raising contract. The OCU's
// oam.AlarmStore satisfies it directly; the SMO oam package's
// alarm correlator implements the same shape.
type AlarmSink interface {
	Raise(source, typ, severity, specific string) uint64
	Clear(source, typ string)
}

// Logger — minimal contract.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Consumer implements o1.EventConsumer and routes each
// notification to the audit log + alarm sink.
type Consumer struct {
	audit audit.Sink
	alarm AlarmSink
	log   Logger
}

// New constructs a consumer. Either side may be nil — nil audit
// means notifications are still alarm-routed; nil alarm means
// they're still audit-routed.
func New(auditSink audit.Sink, alarmSink AlarmSink, log Logger) *Consumer {
	return &Consumer{audit: auditSink, alarm: alarmSink, log: log}
}

// OnNotification implements o1.EventConsumer.
func (c *Consumer) OnNotification(target string, n o1.Notification) {
	cls := classify(n.XML)
	if c.audit != nil {
		c.audit.Record(audit.Event{
			Actor:     "ne",
			Subsystem: "o1-notify",
			Action:    cls.action,
			Resource:  "target:" + target,
			Status:    cls.status,
			Message:   cls.summary,
			At:        n.At,
		})
	}
	if c.alarm != nil && cls.alarmType != "" {
		src := target + ":" + cls.source
		if cls.cleared {
			c.alarm.Clear(src, cls.alarmType)
		} else {
			c.alarm.Raise(src, cls.alarmType, cls.severity, cls.specific)
		}
	}
}

// classification is the parsed view of one notification.
type classification struct {
	action    string
	status    string
	summary   string
	alarmType string // when non-empty → routed to alarm sink
	severity  string
	specific  string
	source    string
	cleared   bool
}

func classify(xml string) classification {
	// Default classification — every notification at least audit-logs.
	out := classification{
		action:  "notify",
		status:  "info",
		summary: trimXML(xml),
	}
	// Try to pluck the notification element name and severity
	// fields. The local classifier recognizes the configured 3GPP-SA5-style
	// namespace/element forms such as "alarmNotif-EmergencyEventOccurred"
	// and "alarmCleared"; unknown forms remain audit-only.
	name := firstChildName(xml)
	out.summary = name
	switch {
	case strings.Contains(name, "alarmCleared") ||
		strings.Contains(name, "AlarmClear"):
		out.action = "alarm-clear"
		out.status = "info"
		out.cleared = true
		out.alarmType = matchAttr(xml, "alarmType")
		if out.alarmType == "" {
			out.alarmType = matchAttr(xml, "eventType")
		}
		out.source = matchAttr(xml, "objectInstance")
	case strings.Contains(name, "alarmNotif") ||
		strings.Contains(name, "AlarmRaised") ||
		strings.Contains(name, "alarmRaised"):
		out.action = "alarm-raise"
		sev := strings.ToUpper(matchAttr(xml, "perceivedSeverity"))
		if sev == "" {
			sev = "INDETERMINATE"
		}
		out.severity = sev
		if sev == "CRITICAL" || sev == "MAJOR" {
			out.status = "error"
		} else {
			out.status = "info"
		}
		out.alarmType = matchAttr(xml, "alarmType")
		if out.alarmType == "" {
			out.alarmType = matchAttr(xml, "eventType")
		}
		out.specific = matchAttr(xml, "additionalText")
		if out.specific == "" {
			out.specific = matchAttr(xml, "probableCause")
		}
		out.source = matchAttr(xml, "objectInstance")
	case strings.Contains(name, "notifyMOAttributeValueChange") ||
		strings.Contains(name, "configChange"):
		out.action = "cm-change"
	case strings.Contains(name, "notifyFileReady") ||
		strings.Contains(name, "PMFileReady"):
		out.action = "pm-file"
	}
	return out
}

// trimXML returns a short textual summary of the notification —
// the first 200 chars with whitespace collapsed. Good enough for
// the audit message field.
func trimXML(xml string) string {
	s := strings.Join(strings.Fields(xml), " ")
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// firstChildName returns the local name of the first child element
// inside <notification>.
func firstChildName(xml string) string {
	i := strings.Index(xml, "</eventTime>")
	if i < 0 {
		return ""
	}
	rest := xml[i+len("</eventTime>"):]
	j := strings.IndexByte(rest, '<')
	if j < 0 {
		return ""
	}
	rest = rest[j+1:]
	k := strings.IndexAny(rest, " >\t\n/")
	if k < 0 {
		return ""
	}
	name := rest[:k]
	if i := strings.IndexByte(name, ':'); i >= 0 {
		return name[i+1:]
	}
	return name
}

// matchAttr extracts the text content of the first <attr>…</attr>
// element in the XML, namespace-tolerant.
func matchAttr(xml, attr string) string {
	re := regexp.MustCompile(`<(?:[A-Za-z0-9_-]+:)?` + regexp.QuoteMeta(attr) + `>([^<]*)</`)
	m := re.FindStringSubmatch(xml)
	if len(m) < 2 {
		return ""
	}
	return strings.TrimSpace(m[1])
}

// Start has no goroutines today — the consumer is purely
// callback-driven via o1.Manager.SetConsumer. Kept for symmetry
// with other subsystems' lifecycle API in case we add periodic
// retention later.
func (c *Consumer) Start(_ context.Context) {}

// Stop is similarly a no-op today.
func (c *Consumer) Stop() {}

// silence unused warnings on time.Time in this file
var _ = time.Time{}
