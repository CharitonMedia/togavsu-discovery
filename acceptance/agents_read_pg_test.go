package acceptance

import (
	"net/http"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// D02: the thirteen Discovery reads an agent's tools are built from. The core
// names each tool discovery__<operationId> and calls it as "/m/discovery" + the
// path the module's OpenAPI document lists. The document lists module-relative
// paths, so the call lands on the module's own mux; a prefixed path there sent
// the core to /m/discovery/m/discovery/..., which the mux does not serve -- the
// bare 404s D02 reports. These tests replay every name the way an agent reaches
// it (through the core's /m/discovery route and over /mcp), on empty and
// populated fixtures, with the eligible roles, and assert the structured
// answers a missing context token or a refused role must get.

var d02FirmRoles = []string{coretest.Admin, coretest.Attorney, coretest.Staff}

// d02Reads is the thirteen reads: the operationId, the method and module-relative
// path the document lists, and the roles the module serves (everyone else gets
// the guard's structured 404).
var d02Reads = []struct {
	op, method, path string
	roles            []string
}{
	{"getSetupChecklist", "GET", "/api/setup", d02FirmRoles},
	{"getFirmBlock", "GET", "/api/setup/firm-block", d02FirmRoles},
	{"getCaptionSettings", "GET", "/api/setup/caption", d02FirmRoles},
	{"getSetupSettings", "GET", "/api/setup/settings", d02FirmRoles},
	{"listTemplates", "GET", "/api/setup/templates", d02FirmRoles},
	{"listChecklists", "GET", "/api/checklists", d02FirmRoles},
	{"listLocalRuleCourts", "GET", "/api/local-rules", d02FirmRoles},
	{"listHomeSets", "GET", "/api/home", d02FirmRoles},
	{"listDueSets", "GET", "/api/widget/due", d02FirmRoles},
	{"listSets", "GET", "/api/sets", d02FirmRoles},
	{"listObjections", "GET", "/api/objections", d02FirmRoles},
	{"listClientSets", "GET", "/api/client/sets", append(append([]string{}, d02FirmRoles...), coretest.ClientRole)},
	{"listClientQuestions", "GET", "/api/questions", d02FirmRoles},
}

// d02Data decodes a read's answer and returns its "data" entries.
func d02Data(t *testing.T, k *kit, r coretest.Resp) []map[string]any {
	t.Helper()
	var out struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(r, &out)
	return out.Data
}

func d02HasID(rows []map[string]any, id string) bool {
	for _, row := range rows {
		if str(row["id"]) == id {
			return true
		}
	}
	return false
}

// TestD02AgentReadsEmptyFixture replays all thirteen reads on the empty fixture:
// every eligible role reaches the read, and each answers its JSON shape with an
// empty list where the fixture holds nothing (the seeded objection library is
// the one list that is never empty).
func TestD02AgentReadsEmptyFixture(t *testing.T) {
	k := installed(t)
	for _, read := range d02Reads {
		read := read
		t.Run(read.op, func(t *testing.T) {
			// The attorney is every read's first eligible role; staff sees the
			// same firm lists.
			for _, who := range []string{read.roles[1], coretest.Staff} {
				r := k.want(k.do(who, read.method, read.path, "", nil), http.StatusOK)
				switch read.op {
				case "getSetupChecklist":
					var out struct {
						Data      []map[string]any `json:"data"`
						Done      int              `json:"done"`
						Total     int              `json:"total"`
						CanChange bool             `json:"can_change"`
					}
					k.decode(r, &out)
					if len(out.Data) != len(setupKeys) || out.Total != len(setupKeys) {
						t.Fatalf("checklist has %d of %d lines: %v", len(out.Data), len(setupKeys), out.Data)
					}
					if out.Done < 0 || out.Done > out.Total {
						t.Fatalf("done %d of %d", out.Done, out.Total)
					}
					if who == coretest.Attorney && out.CanChange {
						t.Error("an attorney's checklist says it can change")
					}
					for _, l := range out.Data {
						if str(l["name"]) == "" || str(l["detail"]) == "" || str(l["key"]) == "" {
							t.Errorf("line has no key, name or detail: %v", l)
						}
					}
				case "getFirmBlock":
					var out map[string]any
					k.decode(r, &out)
					for _, key := range []string{"firm_block", "done", "missing", "fields"} {
						if _, ok := out[key]; !ok {
							t.Errorf("firm block lacks %q: %v", key, out)
						}
					}
				case "getCaptionSettings":
					var out struct {
						Caption map[string]any   `json:"caption"`
						Layouts []map[string]any `json:"layouts"`
					}
					k.decode(r, &out)
					if len(out.Caption) == 0 || len(out.Layouts) == 0 {
						t.Fatalf("caption settings: %+v", out)
					}
				case "getSetupSettings":
					var out struct {
						Data     []map[string]any `json:"data"`
						ChangeAt string           `json:"change_at"`
					}
					k.decode(r, &out)
					if len(out.Data) == 0 || out.ChangeAt == "" {
						t.Fatalf("settings: %s", r.Body)
					}
					for _, g := range out.Data {
						settings, _ := g["settings"].([]any)
						if str(g["key"]) == "" || str(g["name"]) == "" || len(settings) == 0 {
							t.Errorf("group has no key, name or settings: %v", g)
						}
					}
				case "listTemplates":
					if rows := d02Data(t, k, r); len(rows) == 0 {
						t.Fatalf("no template slots: %s", r.Body)
					}
				case "listChecklists", "listLocalRuleCourts", "listHomeSets", "listDueSets", "listSets", "listClientSets", "listClientQuestions":
					if rows := d02Data(t, k, r); len(rows) != 0 {
						t.Fatalf("empty fixture has entries: %s", r.Body)
					}
					if read.op == "listHomeSets" {
						if !strings.Contains(r.Body, `"total":0`) {
							t.Errorf("home total: %s", r.Body)
						}
					}
					if read.op == "listDueSets" && !strings.Contains(r.Body, `"days":`) {
						t.Errorf("widget lacks its window: %s", r.Body)
					}
				case "listObjections":
					// The seeded library: never empty, whatever the fixture.
					rows := d02Data(t, k, r)
					if len(rows) < 8 {
						t.Fatalf("seeded objections missing: %s", r.Body)
					}
					found := false
					for _, row := range rows {
						if str(row["key"]) == "overbroad" {
							found = true
						}
					}
					if !found {
						t.Errorf("the library lacks the seeded objections: %s", r.Body)
					}
				}
			}
		})
	}
}

// TestD02AgentReadsPopulatedFixture replays all thirteen reads on the populated
// fixture -- Example Law LLC's firm block on the harness's Open matter, with an
// open set due in two days shared with the client, a client question on it, a
// saved firm checklist and a court's local rules -- and compares the lists and
// the settings with the screens.
func TestD02AgentReadsPopulatedFixture(t *testing.T) {
	k := installedWithAI(t, &fakeAI{rules: map[string]string{"Circuit Court": circuitRulesAI}})
	w := k.world()
	// The set lives on the harness's Open matter, whose client party is the
	// client the portal tests use, so the client can share, ask and answer on
	// it; world() supplies the firm block and the county.
	matter := k.Open
	setID := k.homeSet(matter, "D02 agent read set", days(2))
	k.shareWithClient(matter, setID)
	qid := k.questionIDs(matter, setID)[0]
	k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/questions/"+qid+"/ask", matter,
		map[string]any{"text": "Does this include my old employer?"}), http.StatusCreated)
	saved := k.uploadChecklist("d02-checklist.txt", checklistTxt)
	rules := k.want(k.do(coretest.Admin, "POST", "/api/local-rules", "", &form{
		fields:   map[string]string{"court": "Circuit Court", "county_id": w.County},
		fileName: "d02-rules.txt", data: []byte("Local Rules of the Circuit Court\n\nRule 50 Courtroom decorum\nPhones are silenced in the courtroom.\n")}), http.StatusCreated)
	var court map[string]any
	k.decode(rules, &court)

	for _, read := range d02Reads {
		read := read
		t.Run(read.op, func(t *testing.T) {
			switch read.op {
			case "getSetupChecklist":
				r := k.want(k.do(coretest.Admin, read.method, read.path, "", nil), http.StatusOK)
				var out struct {
					Data      []map[string]any `json:"data"`
					CanChange bool             `json:"can_change"`
				}
				k.decode(r, &out)
				if !out.CanChange {
					t.Error("an admin's checklist doesn't say it can change")
				}
				lines := map[string]map[string]any{}
				for _, l := range out.Data {
					lines[str(l["key"])] = l
				}
				if !done(lines["checklists"]) {
					t.Errorf("the checklists line isn't Done after a save: %v", lines["checklists"])
				}
				// The screen shows the same lines the endpoint answers.
				page := k.want(k.do(coretest.Admin, "GET", "/admin/setup", "", nil), http.StatusOK).Body
				for _, l := range out.Data {
					if !containsFold(page, str(l["name"])) {
						t.Errorf("the setup screen lacks the line %q", str(l["name"]))
					}
				}
			case "getFirmBlock":
				r := k.want(k.do(coretest.Attorney, read.method, read.path, "", nil), http.StatusOK)
				if !strings.Contains(r.Body, "Example Law LLC") {
					t.Errorf("the firm block lacks the firm's name: %s", r.Body)
				}
				if page := k.want(k.do(coretest.Attorney, "GET", "/admin/setup/firm", "", nil), http.StatusOK).Body; !strings.Contains(page, "Example Law LLC") {
					t.Error("the firm screen lacks the firm's name")
				}
			case "getCaptionSettings":
				k.want(k.do(coretest.Attorney, read.method, read.path, "", nil), http.StatusOK)
			case "getSetupSettings":
				r := k.want(k.do(coretest.Attorney, read.method, read.path, "", nil), http.StatusOK)
				var out struct {
					Data []map[string]any `json:"data"`
				}
				k.decode(r, &out)
				if len(out.Data) == 0 {
					t.Fatalf("no setting groups: %s", r.Body)
				}
				// The screen offers the same groups.
				page := k.want(k.do(coretest.Attorney, "GET", "/admin/setup/settings", "", nil), http.StatusOK).Body
				for _, g := range out.Data {
					if !containsFold(page, str(g["name"])) {
						t.Errorf("the settings screen lacks the group %q", str(g["name"]))
					}
				}
			case "listTemplates":
				r := k.want(k.do(coretest.Attorney, read.method, read.path, "", nil), http.StatusOK)
				if rows := d02Data(t, k, r); len(rows) == 0 {
					t.Fatalf("no template slots: %s", r.Body)
				}
			case "listChecklists":
				r := k.want(k.do(coretest.Staff, read.method, read.path, "", nil), http.StatusOK)
				if !d02HasID(d02Data(t, k, r), str(saved["id"])) || !strings.Contains(r.Body, "Dissolution intake documents") {
					t.Errorf("the saved checklist isn't listed: %s", r.Body)
				}
			case "listLocalRuleCourts":
				r := k.want(k.do(coretest.Staff, read.method, read.path, "", nil), http.StatusOK)
				if !d02HasID(d02Data(t, k, r), str(court["id"])) {
					t.Errorf("the court's rules aren't listed: %s", r.Body)
				}
			case "listHomeSets":
				r := k.want(k.do(coretest.Staff, read.method, read.path, "", nil), http.StatusOK)
				rows := d02Data(t, k, r)
				if !d02HasID(rows, setID) {
					t.Errorf("home lacks the open set: %s", r.Body)
				}
				if page := k.want(k.do(coretest.Staff, "GET", "/home", "", nil), http.StatusOK).Body; !strings.Contains(page, "D02 agent read set") {
					t.Error("the Home screen lacks the open set")
				}
			case "listDueSets":
				r := k.want(k.do(coretest.Staff, read.method, read.path, "", nil), http.StatusOK)
				if !d02HasID(d02Data(t, k, r), setID) {
					t.Errorf("the widget lacks the set due in two days: %s", r.Body)
				}
				if page := k.want(k.do(coretest.Staff, "GET", "/widget/due", "", nil), http.StatusOK).Body; !strings.Contains(page, "D02 agent read set") {
					t.Error("the widget screen lacks the set due in two days")
				}
			case "listSets":
				for _, matterID := range []string{"", matter} {
					path := read.path
					if matterID != "" {
						path += "?matter_id=" + matterID
					}
					r := k.want(k.do(coretest.Attorney, read.method, path, matterID, nil), http.StatusOK)
					if !d02HasID(d02Data(t, k, r), setID) {
						t.Errorf("listSets (matter_id=%q) lacks the set: %s", matterID, r.Body)
					}
				}
			case "listObjections":
				rows := d02Data(t, k, k.want(k.do(coretest.Attorney, read.method, read.path, "", nil), http.StatusOK))
				if len(rows) < 8 {
					t.Errorf("the seeded library shrank: %d rows", len(rows))
				}
			case "listClientSets":
				// The client sees the set shared with it; the firm's own view
				// answers too.
				r := k.want(k.do(coretest.ClientRole, read.method, read.path, matter, nil), http.StatusOK)
				if !d02HasID(d02Data(t, k, r), setID) {
					t.Errorf("the client's list lacks the shared set: %s", r.Body)
				}
				k.want(k.do(coretest.Attorney, read.method, read.path, matter, nil), http.StatusOK)
			case "listClientQuestions":
				r := k.want(k.do(coretest.Staff, read.method, read.path, "", nil), http.StatusOK)
				if !strings.Contains(r.Body, "old employer") {
					t.Errorf("the inbox lacks the client's question: %s", r.Body)
				}
				// The client's own questions are the firm's inbox, not the
				// client's read (portal_qa asserts the same 404).
			}
		})
	}
}

// TestD02AgentReadsMissingContext calls each read through the core's
// /m/discovery route with no context token: the module refuses with its
// structured JSON, never a bare 404 or a sign-in page.
func TestD02AgentReadsMissingContext(t *testing.T) {
	k := installed(t)
	for _, read := range d02Reads {
		read := read
		t.Run(read.op, func(t *testing.T) {
			u := k.As(read.roles[1])
			r := u.Do("GET", "/m/discovery"+read.path, nil)
			if r.Code != http.StatusUnauthorized {
				t.Fatalf("%s: status %d, want 401: %s", read.op, r.Code, r.Body)
			}
			var out struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			}
			k.decode(r, &out)
			if out.Code != "unauthenticated" || out.Message == "" {
				t.Fatalf("%s: %s", read.op, r.Body)
			}
		})
	}
}

// TestD02AgentReadsRoleRestrictions keeps the guard's role lines: an accountant
// and a client get the structured 404 on the firm reads, the client keeps its
// own list, and the firm keeps the client's inbox.
func TestD02AgentReadsRoleRestrictions(t *testing.T) {
	k := installed(t)
	for _, read := range d02Reads {
		read := read
		t.Run(read.op, func(t *testing.T) {
			// An accountant is no more than a stranger to every read.
			r := k.do(coretest.Accountant, read.method, read.path, "", nil)
			if r.Code != http.StatusNotFound {
				t.Fatalf("accountant: status %d, want 404: %s", r.Code, r.Body)
			}
			var out struct {
				Code string `json:"code"`
			}
			k.decode(r, &out)
			if out.Code != "not_found" {
				t.Fatalf("accountant: %s", r.Body)
			}
			// The client keeps its own list and gets the structured 404 on the
			// firm reads, the questions inbox included. The client's context
			// token names the matter the client answers on.
			matter := k.Open
			r = k.do(coretest.ClientRole, read.method, read.path, matter, nil)
			want := http.StatusNotFound
			if read.op == "listClientSets" {
				want = http.StatusOK
			}
			if r.Code != want {
				t.Fatalf("client: status %d, want %d: %s", r.Code, want, r.Body)
			}
			if want == http.StatusNotFound {
				k.decode(r, &out)
				if out.Code != "not_found" {
					t.Fatalf("client: %s", r.Body)
				}
			}
		})
	}
}

// TestD02AgentReadsOverMCP replays the thirteen names the way the agent
// actually reaches them: the core's /mcp lists each as discovery__<operationId>
// and calls it with the tool_revision it listed. Before D02's fix every call
// came back a bare 404; each now answers the module's JSON with http_status 200.
func TestD02AgentReadsOverMCP(t *testing.T) {
	k := installed(t)
	u := k.As(coretest.Attorney)
	list := k.want(u.Do("POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]any{}}), http.StatusOK)
	var listed struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	k.decode(list, &listed)
	if listed.Error != nil {
		t.Fatalf("tools/list: %s", listed.Error.Message)
	}
	schemas := map[string]map[string]any{}
	for _, tool := range listed.Result.Tools {
		schemas[tool.Name] = tool.InputSchema
	}
	for _, read := range d02Reads {
		read := read
		t.Run(read.op, func(t *testing.T) {
			name := "discovery__" + read.op
			schema, ok := schemas[name]
			if !ok {
				t.Fatalf("tools/list has no %s", name)
			}
			// The core requires the tool_revision it listed on every call.
			args := map[string]any{}
			if props, _ := schema["properties"].(map[string]any); props != nil {
				if rev, _ := props["tool_revision"].(map[string]any); rev != nil {
					if constValue, _ := rev["const"].(string); constValue != "" {
						args["tool_revision"] = constValue
					}
				}
			}
			call := k.want(u.Do("POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/call",
				"params": map[string]any{"name": name, "arguments": args}}), http.StatusOK)
			var res struct {
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
				Result struct {
					IsError bool           `json:"isError"`
					Meta    map[string]any `json:"_meta"`
				} `json:"result"`
			}
			k.decode(call, &res)
			if res.Error != nil {
				t.Fatalf("%s: %s", name, res.Error.Message)
			}
			if res.Result.IsError {
				t.Fatalf("%s: the tool answered an error: %s", name, call.Body)
			}
			if got := res.Result.Meta["http_status"]; got != float64(http.StatusOK) {
				t.Fatalf("%s: http_status %v, want 200: %s", name, got, call.Body)
			}
		})
	}
}
