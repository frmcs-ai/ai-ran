// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o2

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"

	lccn "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/dms/notification"
	o2ims_inventory "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/ims/inventory"
	o2ims_monitoring "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/ims/monitoring"
)

// The SMO's notification endpoints. Each answers POST with 204 No Content;
// the O2dms endpoint also answers the GET endpoint test with 204 (ETSI GS
// NFV-SOL 003 clause 5.4.20.3.2).
const (
	InventoryCallbackPath = "/o2/ims/inventory"
	AlarmCallbackPath     = "/o2/ims/alarms"
	VnflcmCallbackPath    = "/o2/dms/vnflcm"
)

// InventoryConsumer receives Inventory Change Notifications.
type InventoryConsumer func(o2ims_inventory.InventoryEventNotification)

// AlarmConsumer receives Alarm Change Notifications.
type AlarmConsumer func(o2ims_monitoring.AlarmEventNotification)

// LcmConsumer receives VNF LCM operation occurrence notifications.
type LcmConsumer func(lccn.VnfLcmOperationOccurrenceNotification)

// Callbacks hosts the receivers. BearerToken, when set, must be presented
// by the O-Cloud on every notification; MaxBodyBytes bounds each body.
type Callbacks struct {
	log          Logger
	BearerToken  string
	MaxBodyBytes int64

	mu          sync.RWMutex
	onInventory InventoryConsumer
	onAlarm     AlarmConsumer
	onLcm       LcmConsumer
}

// NewCallbacks constructs the receivers.
func NewCallbacks(log Logger, bearerToken string, maxBodyBytes int64) *Callbacks {
	return &Callbacks{log: log, BearerToken: bearerToken, MaxBodyBytes: maxBodyBytes}
}

// SetInventoryConsumer binds the inventory change sink.
func (c *Callbacks) SetInventoryConsumer(fn InventoryConsumer) {
	c.mu.Lock()
	c.onInventory = fn
	c.mu.Unlock()
}

// SetAlarmConsumer binds the alarm change sink.
func (c *Callbacks) SetAlarmConsumer(fn AlarmConsumer) {
	c.mu.Lock()
	c.onAlarm = fn
	c.mu.Unlock()
}

// SetLcmConsumer binds the VNF LCM sink.
func (c *Callbacks) SetLcmConsumer(fn LcmConsumer) {
	c.mu.Lock()
	c.onLcm = fn
	c.mu.Unlock()
}

// MountRoutes binds the three receivers on mux.
func (c *Callbacks) MountRoutes(mux *http.ServeMux) {
	mux.HandleFunc(InventoryCallbackPath, c.HandleInventory)
	mux.HandleFunc(AlarmCallbackPath, c.HandleAlarm)
	mux.HandleFunc(VnflcmCallbackPath, c.HandleVnflcm)
}

// accept authenticates and reads one bounded JSON body; a GET is the
// endpoint test and is answered 204 without a body.
func (c *Callbacks) accept(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if c.BearerToken != "" {
		presented := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if len(presented) != len(c.BearerToken) || subtle.ConstantTimeCompare([]byte(presented), []byte(c.BearerToken)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="o2-callback"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return nil, false
		}
	}
	switch r.Method {
	case http.MethodGet:
		w.WriteHeader(http.StatusNoContent)
		return nil, false
	case http.MethodPost:
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return nil, false
	}
	if c.MaxBodyBytes <= 0 {
		http.Error(w, "callback receiver is not configured", http.StatusServiceUnavailable)
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, c.MaxBodyBytes+1))
	if err != nil || int64(len(raw)) > c.MaxBodyBytes {
		http.Error(w, "callback body is unreadable or exceeds the configured bound", http.StatusRequestEntityTooLarge)
		return nil, false
	}
	return raw, true
}

func decodeOne(raw []byte, out any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(out); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("trailing data after the JSON document")
	}
	return nil
}

// HandleInventory receives one InventoryEventNotification.
func (c *Callbacks) HandleInventory(w http.ResponseWriter, r *http.Request) {
	raw, ok := c.accept(w, r)
	if !ok {
		return
	}
	var notification o2ims_inventory.InventoryEventNotification
	if err := decodeOne(raw, &notification); err != nil {
		http.Error(w, "InventoryEventNotification: "+err.Error(), http.StatusBadRequest)
		return
	}
	switch notification.NotificationEventType {
	case o2ims_inventory.N0, o2ims_inventory.N1, o2ims_inventory.N2:
	default:
		http.Error(w, "InventoryEventNotification: notificationEventType is not 0, 1 or 2", http.StatusBadRequest)
		return
	}
	c.mu.RLock()
	fn := c.onInventory
	c.mu.RUnlock()
	if fn != nil {
		fn(notification)
	}
	w.WriteHeader(http.StatusNoContent)
}

// HandleAlarm receives one AlarmEventNotification.
func (c *Callbacks) HandleAlarm(w http.ResponseWriter, r *http.Request) {
	raw, ok := c.accept(w, r)
	if !ok {
		return
	}
	var notification o2ims_monitoring.AlarmEventNotification
	if err := decodeOne(raw, &notification); err != nil {
		http.Error(w, "AlarmEventNotification: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := errors.Join(requireString("globalCloudId", notification.GlobalCloudId), requireString("alarmEventRecordId", notification.AlarmEventRecordId),
		requireString("objectId", notification.ObjectId), requireString("alarmDefinitionId", notification.AlarmDefinitionId)); err != nil {
		http.Error(w, "AlarmEventNotification: "+err.Error(), http.StatusBadRequest)
		return
	}
	c.mu.RLock()
	fn := c.onAlarm
	c.mu.RUnlock()
	if fn != nil {
		fn(notification)
	}
	w.WriteHeader(http.StatusNoContent)
}

// HandleVnflcm receives one of the three VNF LCM notification types
// (Table 5.4.20.3.1-2), discriminated by notificationType.
func (c *Callbacks) HandleVnflcm(w http.ResponseWriter, r *http.Request) {
	raw, ok := c.accept(w, r)
	if !ok {
		return
	}
	var head struct {
		NotificationType string `json:"notificationType"`
	}
	if err := decodeOne(raw, &head); err != nil {
		http.Error(w, "notification: "+err.Error(), http.StatusBadRequest)
		return
	}
	switch head.NotificationType {
	case string(lccn.VnfLcmOperationOccurrenceNotificationNotificationTypeVnfLcmOperationOccurrenceNotification):
		var notification lccn.VnfLcmOperationOccurrenceNotification
		if err := decodeOne(raw, &notification); err != nil || notification.Id == "" || notification.VnfInstanceId == "" || notification.VnfLcmOpOccId == "" {
			http.Error(w, "VnfLcmOperationOccurrenceNotification: invalid", http.StatusBadRequest)
			return
		}
		c.mu.RLock()
		fn := c.onLcm
		c.mu.RUnlock()
		if fn != nil {
			fn(notification)
		}
	case string(lccn.VnfIdentifierCreationNotificationNotificationTypeVnfIdentifierCreationNotification), string(lccn.VnfIdentifierDeletionNotificationNotificationTypeVnfIdentifierDeletionNotification):
		var notification lccn.VnfIdentifierCreationNotification
		if err := decodeOne(raw, &notification); err != nil || notification.Id == "" || notification.VnfInstanceId == "" {
			http.Error(w, head.NotificationType+": invalid", http.StatusBadRequest)
			return
		}
		c.log.Infof("[o2/dms] %s vnfInstanceId=%s", head.NotificationType, notification.VnfInstanceId)
	default:
		http.Error(w, "notificationType is not one of the VNF LCM notification types", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
