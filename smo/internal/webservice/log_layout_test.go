// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package webservice

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/flosch/pongo2/v6"
	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
)

func TestAllLogTablesUseSingleLineRows(t *testing.T) {
	s, _, _ := componentWorkspaceHarness(t)
	row := map[string]any{"at": "2026-08-29T21:16:35.096Z", "level": "INFO", "component": "test-target",
		"service": "test-target", "layer": "oam", "module": "oam.netconf", "run_id": "run-1", "correlation_id": "corr-1",
		"ue_id": "ue-1", "rnti": "0x1234", "message": "first line\nsecond <line>",
		"association": &contract.Association{Interface: "e2", State: "connected", Procedure: "test-procedure", PeerNode: "test-peer"}}
	for _, page := range []struct{ name, rows string }{
		{"logs.html", "entries"}, {"operations.html", "estate_logs"}, {"shared_operations.html", "target_logs"},
	} {
		t.Run(page.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			s.render(rr, page.name, "logs", pongo2.Context{page.rows: []map[string]any{row}, "target_name": "test-target"})
			if rr.Code != http.StatusOK {
				t.Fatalf("render status=%d: %s", rr.Code, rr.Body.String())
			}
			if !strings.Contains(rr.Body.String(), "d-md-flex flex-column flex-shrink-0") {
				t.Fatal("wide log content must not shrink the navigation sidebar")
			}
			if page.name != "logs.html" {
				heading := regexp.MustCompile(`(?s)<div class="card-header ops-log-heading"[^>]*>(.*?)</div>`).FindStringSubmatch(rr.Body.String())
				if len(heading) != 2 || !strings.Contains(heading[1], "<h2>") || !strings.Contains(heading[1], "ops-scope-chip") {
					t.Fatal("scope and title must be in one compact log heading")
				}
			}
			table := regexp.MustCompile(`(?s)<table class="[^"]*ops-log-table[^"]*">.*?<tbody>(.*?)</tbody>`).FindStringSubmatch(rr.Body.String())
			if len(table) != 2 || strings.Contains(table[1], "<div") || strings.Contains(table[1], "<br") {
				t.Fatal("log table must use nowrap layout and contain no block cells")
			}
			if !strings.Contains(table[1], "first line\nsecond &lt;line&gt;") {
				t.Fatal("message content must remain complete and escaped")
			}
		})
	}
}
