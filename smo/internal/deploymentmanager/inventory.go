// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sort"
	"time"

	o2ims_inventory "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/ims/inventory"
)

// O2ims_InfrastructureInventory Service API (O-RAN.WG6.TS.O2IMS-INTERFACE-
// R005-v12.00 clause 3.2). Every resource of Table 3.2.3-1 marked M is
// served; the inventory is the configuration, so it changes only when
// the configuration changes across a restart, which is when Inventory
// Change Notifications (clause 3.2.5) are sent.

const (
	collectionInventorySubscriptions = "inventorySubscriptions"
	collectionInventory              = "inventory"
	inventorySnapshotID              = "snapshot"
)

// Omittable complex attributes (ETSI GS NFV-SOL 013 clause 5.3: lower
// cardinality bound zero, not conditionally mandatory) per data type, and
// the default exclude sets the O2ims document defines: Tables 3.2.4.x.3.2-1
// give "TBD" for every container except the Alarm Dictionary List
// (alarmDefinition) and the Performance Dictionary List.
var (
	complexResourceType     = []string{"alarmDictionary", "extensions"}
	complexResourcePool     = []string{"extensions"}
	complexResource         = []string{"elements", "extensions", "groups", "tags"}
	complexDeploymentMgr    = []string{"capabilities", "capacity", "extensions"}
	complexAlarmDictionary  = []string{"alarmDefinition", "probableCauses"}
	defaultExcludeAlarmDict = []string{"alarmDefinition"}
	complexLocation         = []string{"civicAdress", "coordinate", "extensions", "oCloudSiteIds"}
	complexOCloudSite       = []string{"extensions", "resourcePools"}
)

type inventorySubscriptionRecord struct {
	SchemaVersion          string    `json:"schemaVersion"`
	SubscriptionID         string    `json:"subscriptionId"`
	ConsumerSubscriptionID *string   `json:"consumerSubscriptionId,omitempty"`
	Filter                 *string   `json:"filter,omitempty"`
	Callback               string    `json:"callback"`
	CreatedAt              time.Time `json:"createdAt"`
}

const inventorySubscriptionSchemaVersion = "vendor.inventorySubscription/v1"

func (r inventorySubscriptionRecord) info() o2ims_inventory.InventorySubscriptionInfo {
	return o2ims_inventory.InventorySubscriptionInfo{SubscriptionId: r.SubscriptionID, ConsumerSubscriptionId: r.ConsumerSubscriptionID, Filter: r.Filter, Callback: r.Callback}
}

func (s *Server) serveInventory(w http.ResponseWriter, r *http.Request, parts []string) {
	if p := checkVersion(w, r, apiInventory); p != nil {
		writeProblem(w, r, p)
		return
	}
	config := s.Config
	switch {
	case len(parts) == 0:
		if r.Method != http.MethodGet {
			methodNotAllowed(w, r, http.MethodGet)
			return
		}
		writeJSON(w, http.StatusOK, config.OCloudInfo())
	case parts[0] == "resourceTypes":
		s.serveResourceTypes(w, r, parts[1:])
	case parts[0] == "alarmDictionaries":
		dictionaries := config.AlarmDictionaries()
		s.serveCollection(w, r, parts[1:], len(dictionaries), func(i int) (string, any) {
			return dictionaries[i].AlarmDictionaryId, dictionaries[i]
		}, complexAlarmDictionary, defaultExcludeAlarmDict)
	case parts[0] == "performanceDictionaries":
		// No resource type of this O-Cloud declares a performanceDictionaryId.
		s.serveCollection(w, r, parts[1:], 0, nil, nil, nil)
	case parts[0] == "resourcePools":
		s.serveResourcePools(w, r, parts[1:])
	case parts[0] == "deploymentManagers":
		managers := []o2ims_inventory.DeploymentManagerInfo{config.DeploymentManagerInfo()}
		s.serveCollection(w, r, parts[1:], len(managers), func(i int) (string, any) {
			return managers[i].DeploymentManagerId, managers[i]
		}, complexDeploymentMgr, nil)
	case parts[0] == "locations":
		locations := config.LocationInfos()
		s.serveCollection(w, r, parts[1:], len(locations), func(i int) (string, any) {
			return locations[i].GlobalLocationId, locations[i]
		}, complexLocation, nil)
	case parts[0] == "oCloudSites":
		sites := config.OCloudSiteInfos()
		s.serveCollection(w, r, parts[1:], len(sites), func(i int) (string, any) {
			return sites[i].OCloudSiteId, sites[i]
		}, complexOCloudSite, nil)
	case parts[0] == "subscriptions":
		s.serveInventorySubscriptions(w, r, parts[1:])
	default:
		writeProblem(w, r, notFound("%s is not a resource of the O2ims_InfrastructureInventory API", r.URL.Path))
	}
}

// serveCollection serves a container resource (GET with filter and
// selectors) and its individual resources (GET without query parameters,
// Tables 3.2.4.x.3.2-1 list n/a).
func (s *Server) serveCollection(w http.ResponseWriter, r *http.Request, parts []string, count int, item func(int) (string, any), complexAttributes, defaultExclude []string) {
	switch len(parts) {
	case 0:
		if r.Method != http.MethodGet {
			methodNotAllowed(w, r, http.MethodGet)
			return
		}
		resources := make([]any, 0, count)
		for i := 0; i < count; i++ {
			_, resource := item(i)
			resources = append(resources, resource)
		}
		s.writeList(w, r, resources, complexAttributes, defaultExclude)
	case 1:
		if r.Method != http.MethodGet {
			methodNotAllowed(w, r, http.MethodGet)
			return
		}
		if len(r.URL.Query()) != 0 {
			writeProblem(w, r, badRequest("this resource supports no URI query parameters"))
			return
		}
		for i := 0; i < count; i++ {
			id, resource := item(i)
			if id == parts[0] {
				writeJSON(w, http.StatusOK, resource)
				return
			}
		}
		writeProblem(w, r, notFound("%s does not exist", r.URL.Path))
	default:
		writeProblem(w, r, notFound("%s does not exist", r.URL.Path))
	}
}

// writeList runs the container query and answers 200 with the matching
// representations.
func (s *Server) writeList(w http.ResponseWriter, r *http.Request, resources []any, complexAttributes, defaultExclude []string) {
	query, p := parseListQuery(r.URL.Query(), true)
	if p != nil {
		writeProblem(w, r, p)
		return
	}
	out, p := query.run(resources, s.Config.Vendor.MaxQueryResultEntries, complexAttributes, defaultExclude)
	if p != nil {
		writeProblem(w, r, p)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) serveResourceTypes(w http.ResponseWriter, r *http.Request, parts []string) {
	types := s.Config.ResourceTypeInfos()
	if len(parts) <= 1 {
		s.serveCollection(w, r, parts, len(types), func(i int) (string, any) { return types[i].ResourceTypeId, types[i] }, complexResourceType, nil)
		return
	}
	if r.Method != http.MethodGet {
		methodNotAllowed(w, r, http.MethodGet)
		return
	}
	for _, resourceType := range types {
		if resourceType.ResourceTypeId != parts[0] {
			continue
		}
		switch {
		case len(parts) == 2 && parts[1] == "alarmDictionary":
			writeJSON(w, http.StatusOK, resourceType.AlarmDictionary)
		case len(parts) == 2 && parts[1] == "performanceDictionary":
			writeProblem(w, r, notFound("resource type %s declares no performance dictionary", parts[0]))
		default:
			writeProblem(w, r, notFound("%s does not exist", r.URL.Path))
		}
		return
	}
	writeProblem(w, r, notFound("resource type %s does not exist", parts[0]))
}

func (s *Server) serveResourcePools(w http.ResponseWriter, r *http.Request, parts []string) {
	pools := s.Config.ResourcePoolInfos()
	if len(parts) <= 1 {
		s.serveCollection(w, r, parts, len(pools), func(i int) (string, any) { return pools[i].ResourcePoolId, pools[i] }, complexResourcePool, nil)
		return
	}
	resources, ok := s.Config.ResourceInfos(parts[0])
	if !ok || parts[1] != "resources" {
		writeProblem(w, r, notFound("%s does not exist", r.URL.Path))
		return
	}
	s.serveCollection(w, r, parts[2:], len(resources), func(i int) (string, any) { return resources[i].ResourceId, resources[i] }, complexResource, nil)
}

// serveInventorySubscriptions is the Inventory Subscription List (clause
// 3.2.4.11: POST 201, GET) and Description (clause 3.2.4.12: GET, DELETE
// 204).
func (s *Server) serveInventorySubscriptions(w http.ResponseWriter, r *http.Request, parts []string) {
	switch len(parts) {
	case 0:
		switch r.Method {
		case http.MethodGet:
			records, err := s.inventorySubscriptions()
			if err != nil {
				writeError(w, r, err)
				return
			}
			resources := make([]any, 0, len(records))
			for _, record := range records {
				resources = append(resources, record.info())
			}
			s.writeList(w, r, resources, nil, nil)
		case http.MethodPost:
			var request o2ims_inventory.InventorySubscriptionRequest
			if p := decodeBody(w, r, s.Config.Vendor.MaxBodyBytes, "application/json", &request); p != nil {
				writeProblem(w, r, p)
				return
			}
			record, p := s.createInventorySubscription(request)
			if p != nil {
				writeProblem(w, r, p)
				return
			}
			w.Header().Set("Location", s.Config.Vendor.APIRoot+apiInventory.prefix()+"/subscriptions/"+record.SubscriptionID)
			writeJSON(w, http.StatusCreated, record.info())
		default:
			methodNotAllowed(w, r, http.MethodGet, http.MethodPost)
		}
	case 1:
		var record inventorySubscriptionRecord
		err := s.store.read(collectionInventorySubscriptions, parts[0], &record)
		if errors.Is(err, os.ErrNotExist) {
			writeProblem(w, r, notFound("subscription %s does not exist", parts[0]))
			return
		}
		if err != nil {
			writeError(w, r, err)
			return
		}
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, record.info())
		case http.MethodDelete:
			s.mu.Lock()
			err := s.store.delete(collectionInventorySubscriptions, parts[0])
			s.mu.Unlock()
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				writeError(w, r, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			methodNotAllowed(w, r, http.MethodGet, http.MethodDelete)
		}
	default:
		writeProblem(w, r, notFound("%s does not exist", r.URL.Path))
	}
}

// validateSubscriptionFilter parses a subscription's filter, which this
// O-Cloud evaluates as an ETSI GS NFV-SOL 013 clause 5.2 expression on the
// notification: a notification is sent when it matches ("if a filter is
// not provided then all events are reported", Table 3.2.6.2.7-1).
func validateSubscriptionFilter(filter *string) *Problem {
	if filter == nil {
		return nil
	}
	if _, p := parseFilter(*filter); p != nil {
		return badRequest("subscription filter: %s", p.Detail)
	}
	return nil
}

func (s *Server) createInventorySubscription(request o2ims_inventory.InventorySubscriptionRequest) (inventorySubscriptionRecord, *Problem) {
	if request.SubscriptionId != nil {
		return inventorySubscriptionRecord{}, badRequest("subscriptionId is allocated by the O-Cloud and must not be sent")
	}
	if _, err := parseCallbackURL(request.Callback); err != nil {
		return inventorySubscriptionRecord{}, badRequest("callback: %v", err)
	}
	if p := validateSubscriptionFilter(request.Filter); p != nil {
		return inventorySubscriptionRecord{}, p
	}
	id, err := randomID()
	if err != nil {
		return inventorySubscriptionRecord{}, problem(http.StatusInternalServerError, "%v", err)
	}
	record := inventorySubscriptionRecord{SchemaVersion: inventorySubscriptionSchemaVersion, SubscriptionID: id,
		ConsumerSubscriptionID: request.ConsumerSubscriptionId, Filter: request.Filter, Callback: request.Callback, CreatedAt: s.now()}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.write(collectionInventorySubscriptions, id, record); err != nil {
		return inventorySubscriptionRecord{}, problem(http.StatusInternalServerError, "%v", err)
	}
	return record, nil
}

func (s *Server) inventorySubscriptions() ([]inventorySubscriptionRecord, error) {
	ids, err := s.store.ids(collectionInventorySubscriptions)
	if err != nil {
		return nil, err
	}
	out := make([]inventorySubscriptionRecord, 0, len(ids))
	for _, id := range ids {
		var record inventorySubscriptionRecord
		if err := s.store.read(collectionInventorySubscriptions, id, &record); err != nil {
			return nil, err
		}
		if record.SchemaVersion != inventorySubscriptionSchemaVersion || record.SubscriptionID != id {
			return nil, errors.New("inventory subscription " + id + ": schema or identity mismatch")
		}
		out = append(out, record)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

// ───── Inventory Change Notifications (clause 3.2.5) ──────────────────

// inventoryObjects lists every inventory object with its objectRef URL and
// JSON representation (priorObjectState/postObjectState are Strings).
func (s *Server) inventoryObjects() (map[string]string, error) {
	root := s.Config.Vendor.APIRoot + apiInventory.prefix()
	out := map[string]string{}
	add := func(ref string, value any) error {
		encoded, err := json.Marshal(value)
		if err != nil {
			return err
		}
		out[ref] = string(encoded)
		return nil
	}
	if err := add(root+"/", s.Config.OCloudInfo()); err != nil {
		return nil, err
	}
	dm := s.Config.DeploymentManagerInfo()
	if err := add(root+"/deploymentManagers/"+dm.DeploymentManagerId, dm); err != nil {
		return nil, err
	}
	for _, resourceType := range s.Config.ResourceTypeInfos() {
		if err := add(root+"/resourceTypes/"+resourceType.ResourceTypeId, resourceType); err != nil {
			return nil, err
		}
	}
	for _, pool := range s.Config.ResourcePoolInfos() {
		if err := add(root+"/resourcePools/"+pool.ResourcePoolId, pool); err != nil {
			return nil, err
		}
		resources, _ := s.Config.ResourceInfos(pool.ResourcePoolId)
		for _, resource := range resources {
			if err := add(root+"/resourcePools/"+pool.ResourcePoolId+"/resources/"+resource.ResourceId, resource); err != nil {
				return nil, err
			}
		}
	}
	for _, location := range s.Config.LocationInfos() {
		if err := add(root+"/locations/"+location.GlobalLocationId, location); err != nil {
			return nil, err
		}
	}
	for _, site := range s.Config.OCloudSiteInfos() {
		if err := add(root+"/oCloudSites/"+site.OCloudSiteId, site); err != nil {
			return nil, err
		}
	}
	return out, nil
}

type inventorySnapshot struct {
	SchemaVersion string            `json:"schemaVersion"`
	Objects       map[string]string `json:"objects"`
}

const inventorySnapshotSchemaVersion = "vendor.inventorySnapshot/v1"

// publishInventory compares the inventory with the last published
// snapshot, sends one Inventory Change Notification per created, modified
// or deleted object to every matching subscription, and stores the
// snapshot. A first start publishes nothing: there is no prior state to
// report a change against.
func (s *Server) publishInventory(ctx context.Context) error {
	current, err := s.inventoryObjects()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var previous inventorySnapshot
	err = s.store.read(collectionInventory, inventorySnapshotID, &previous)
	first := errors.Is(err, os.ErrNotExist)
	if err != nil && !first {
		return err
	}
	if !first {
		var notifications []o2ims_inventory.InventoryEventNotification
		refs := make([]string, 0, len(current)+len(previous.Objects))
		for ref := range current {
			refs = append(refs, ref)
		}
		for ref := range previous.Objects {
			if _, still := current[ref]; !still {
				refs = append(refs, ref)
			}
		}
		sort.Strings(refs)
		for _, ref := range refs {
			objectRef := ref
			post, isCurrent := current[ref]
			prior, wasPrevious := previous.Objects[ref]
			switch {
			case isCurrent && !wasPrevious:
				notifications = append(notifications, o2ims_inventory.InventoryEventNotification{NotificationEventType: o2ims_inventory.N0, ObjectRef: &objectRef, PostObjectState: &post})
			case isCurrent && wasPrevious && post != prior:
				notifications = append(notifications, o2ims_inventory.InventoryEventNotification{NotificationEventType: o2ims_inventory.N1, ObjectRef: &objectRef, PriorObjectState: &prior, PostObjectState: &post})
			case !isCurrent && wasPrevious:
				notifications = append(notifications, o2ims_inventory.InventoryEventNotification{NotificationEventType: o2ims_inventory.N2, PriorObjectState: &prior})
			}
		}
		if len(notifications) > 0 {
			subscriptions, err := s.inventorySubscriptions()
			if err != nil {
				return err
			}
			for _, notification := range notifications {
				s.notifyInventoryLocked(ctx, subscriptions, notification)
			}
		}
	}
	return s.store.write(collectionInventory, inventorySnapshotID, inventorySnapshot{SchemaVersion: inventorySnapshotSchemaVersion, Objects: current})
}

func (s *Server) notifyInventoryLocked(ctx context.Context, subscriptions []inventorySubscriptionRecord, notification o2ims_inventory.InventoryEventNotification) {
	if s.Sender == nil {
		return
	}
	for _, subscription := range subscriptions {
		body := notification
		body.ConsumerSubscriptionId = subscription.ConsumerSubscriptionID
		if subscription.Filter != nil {
			filters, p := parseFilter(*subscription.Filter)
			if p != nil {
				continue
			}
			rep, err := representation(body)
			if err != nil {
				continue
			}
			if matched, p := matchFilter(rep, filters); p != nil || !matched {
				continue
			}
		}
		s.deliver(ctx, subscription.Callback, body)
	}
}

// deliver sends one notification without blocking the caller.
func (s *Server) deliver(ctx context.Context, callback string, body any) {
	if s.Sender == nil {
		return
	}
	go func() {
		sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.Durations.Callback)
		defer cancel()
		if err := s.Sender.Send(sendCtx, callback, body); err != nil && s.Log != nil {
			s.Log("notification to %s: %v", callback, err)
		}
	}()
}
