package webservice

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestSimpleNavigationRetainsEveryDestination(t *testing.T) {
	seen := map[string]bool{}
	for _, group := range navItems {
		for _, item := range group["items"].([]map[string]string) {
			if seen[item["key"]] {
				t.Fatal("duplicate navigation", item["key"])
			}
			seen[item["key"]] = true
		}
	}
	if len(seen) != 21 {
		t.Fatalf("navigation destinations changed: %d", len(seen))
	}
	s, _, _ := componentWorkspaceHarness(t)
	for _, key := range []string{"gnb", "config", "inventory-o-cloud", "nonrtric-intents"} {
		w := httptest.NewRecorder()
		s.render(w, "gnb_detail.html", key, map[string]any{"gnb_id": "12347"})
		blocks := regexp.MustCompile(`(?s)<details class="sidebar-group" ([^>]*)>(.*?)</details>`).FindAllStringSubmatch(w.Body.String(), -1)
		for _, block := range blocks {
			if strings.Contains(block[2], "active bg-primary") && !strings.Contains(block[1], "open") {
				t.Fatal("active navigation hidden", key)
			}
		}
	}
}

func TestProtocolAdvancedControlsRemainAvailableButCollapsed(t *testing.T) {
	_, router, _ := componentWorkspaceHarness(t)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/gnb/12347/components/du-1/protocols", nil))
	body := w.Body.String()
	advanced := regexp.MustCompile(`(?s)<details[^>]*id="trace-advanced"([^>]*)>(.*?)</details>`).FindStringSubmatch(body)
	if len(advanced) != 3 || strings.Contains(advanced[1], "open") {
		t.Fatal("advanced controls not closed by default")
	}
	for _, id := range []string{"identity", "from", "to", "observation", "start", "next", "auto", "clear"} {
		if !strings.Contains(advanced[2], `id="trace-`+id+`"`) {
			t.Fatal("advanced control lost", id)
		}
	}
	for _, id := range []string{"display-filter", "protocol", "status", "delete-result"} {
		if strings.Count(body, `id="trace-`+id+`"`) != 1 {
			t.Fatal("missing/duplicate primary control", id)
		}
	}
	if !strings.Contains(body, `role="alert">Protocol packet access requires authenticated HTTPS`) {
		t.Fatal("authorization error hidden")
	}
}
