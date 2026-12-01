// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package webservice

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
)

func TestConnectionMapSharedAcrossGNBAndComponentWorkspaces(t *testing.T) {
	s, router, _ := componentWorkspaceHarness(t)
	for _, id := range []string{"", "cp-1", "up-1", "du-1"} {
		rr := httptest.NewRecorder()
		if id == "" {
			ctx := s.gnbOperationsContext("12347")
			ctx["gnb_id"] = "12347"
			s.render(rr, "gnb_detail.html", "gnb", ctx)
		} else {
			router.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, gnbComponentPath("12347", id), nil))
		}
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: status %d", id, rr.Code)
		}
		body := rr.Body.String()
		for _, element := range []string{"ops-connection-map", "ops-connection-warning", "ops-connection-evidence", "ops-connection-fields", "ops-interface-body"} {
			if strings.Count(body, `id="`+element+`"`) != 1 {
				t.Fatalf("%s: missing or duplicate %s", id, element)
			}
		}
		if !strings.Contains(body, "not packet flow or proof that Setup completed") {
			t.Fatalf("%s: missing evidence boundary", id)
		}
	}
}

func TestObservedInterfacesKeepRunAndSocketIdentitiesSeparate(t *testing.T) {
	var logs []observability.LogEntry
	for _, identity := range []struct{ run, local, id string }{
		{"a", "local-a", "1"}, {"a", "local-b", "1"}, {"b", "local-a", "1"}, {"a", "local-a", "0"},
	} {
		entry := observability.LogEntry{At: time.Now(), Sequence: 2, Component: "du-1", RunID: identity.run,
			Association: &contract.Association{Interface: "f1-c", Transport: "sctp", LocalEndpoint: identity.local,
				AssociationID: identity.id, PeerNode: "reported-peer", State: "down"}}
		logs = append(logs, entry)
	}
	older := logs[0]
	copyAssociation := *older.Association
	copyAssociation.State = "connected"
	older.Association = &copyAssociation
	older.Sequence = 1
	logs = append([]observability.LogEntry{older}, logs...) // equal time, lower sequence must not win
	rows := observedInterfaceRows(logs)
	if len(rows) != 4 {
		t.Fatalf("got %d identities, want 4", len(rows))
	}
	for _, row := range rows {
		if row["state"] != "down" {
			t.Fatalf("older state won: %#v", row)
		}
	}
}
