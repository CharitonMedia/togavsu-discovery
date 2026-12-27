package discovery

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// d02Reads is the thirteen reads D02 verifies, as the OpenAPI document must list
// them: the operationId the core names an agent's tool after, and the
// module-relative path the core calls as "/m/" + module id + the listed path.
// The acceptance suite (agents_read_pg_test.go) replays each name end to end.
var d02Reads = []struct{ op, path string }{
	{"getSetupChecklist", "/api/setup"},
	{"getFirmBlock", "/api/setup/firm-block"},
	{"getCaptionSettings", "/api/setup/caption"},
	{"getSetupSettings", "/api/setup/settings"},
	{"listTemplates", "/api/setup/templates"},
	{"listChecklists", "/api/checklists"},
	{"listLocalRuleCourts", "/api/local-rules"},
	{"listHomeSets", "/api/home"},
	{"listDueSets", "/api/widget/due"},
	{"listSets", "/api/sets"},
	{"listObjections", "/api/objections"},
	{"listClientSets", "/api/client/sets"},
	{"listClientQuestions", "/api/questions"},
}

// TestOpenAPIListsModuleRelativePaths asserts no listed path carries the
// module's own prefix. The core builds each agent tool's call target as
// "/m/" + module id + the listed path (internal/core mcp_modules.go), so a
// prefixed path doubles the prefix: the core calls
// /m/discovery/m/discovery/api/sets, the module's mux serves no such route, and
// the agent gets a bare "404 page not found" -- the bare 404s D02 reports.
func TestOpenAPIListsModuleRelativePaths(t *testing.T) {
	s := &Server{}
	rec := httptest.NewRecorder()
	s.openapi(rec, httptest.NewRequest(http.MethodGet, "/api/openapi.json", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("openapi: %d", rec.Code)
	}
	var doc struct {
		Servers []struct {
			URL string `json:"url"`
		} `json:"servers"`
		Paths map[string]map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Servers) != 1 || doc.Servers[0].URL != Prefix {
		t.Errorf("OpenAPI servers = %+v, want [{URL:%q}] so standard OpenAPI clients resolve %s/api/...", doc.Servers, Prefix, Prefix)
	}
	for p := range doc.Paths {
		if !strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, Prefix) {
			t.Errorf("OpenAPI lists %q; listed paths must be module-relative /api/... paths, because the core calls \"/m/\"+module id+path", p)
		}
	}
}

// TestOpenAPIListsTheThirteenReads asserts each read D02 verifies is listed at
// its module-relative path, as a GET with its operationId and the context token
// security the core builds tools from.
func TestOpenAPIListsTheThirteenReads(t *testing.T) {
	s := &Server{}
	paths := openapiDoc(t, s)
	for _, read := range d02Reads {
		op, ok := paths[read.path]["get"]
		if !ok {
			t.Errorf("OpenAPI lacks GET %s (%s)", read.path, read.op)
			continue
		}
		if id, _ := op["operationId"].(string); id != read.op {
			t.Errorf("GET %s: operationId %q, want %q", read.path, id, read.op)
		}
		if _, ok := op["security"]; !ok {
			t.Errorf("GET %s (%s): no security, so the core builds no tool from it", read.path, read.op)
		}
	}
}
