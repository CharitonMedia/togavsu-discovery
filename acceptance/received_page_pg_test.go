package acceptance

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// candorSecret is planted in the candor pass so a leak into any output shows.
const candorSecret = "Speculative read: the witness list answer looks evasive"

// receivedSet starts answers received from the fixture and returns the matter and set.
func (k *kit) receivedSet(name string) (matter, setID string) {
	k.t.Helper()
	w := k.world()
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, name, k.fixture("answers-1.md"))
	set := k.startSet(coretest.Attorney, w.Matter, fid, "answers_received")
	return w.Matter, str(set["id"])
}

// plantPass saves a pass as done with result, as a finished AI pass would.
func (k *kit) plantPass(setID, pass, result string) {
	k.t.Helper()
	if _, err := k.ModuleDB("discovery").Exec(`
UPDATE analyses SET status = 'done', result = $3::jsonb, error_message = '', finished_at = now()
 WHERE set_id = $1 AND pass = $2`, setID, pass, result); err != nil {
		k.t.Fatal(err)
	}
}

// plantAIPasses fills the three AI-only passes the test core can't run.
func (k *kit) plantAIPasses(setID string) {
	k.t.Helper()
	k.plantPass(setID, "sufficiency", `{"items": [
	  {"question_number": "1", "meets_call": true, "completeness": "complete", "missing": "", "why": ""},
	  {"question_number": "2", "meets_call": false, "completeness": "partial", "missing": "the names of the other drivers", "why": "The answer promises more names later."},
	  {"question_number": "10", "meets_call": false, "completeness": "refused", "missing": "every trial witness", "why": ""}]}`)
	k.plantPass(setID, "consistency", `{"conflicts": [{"kind": "date", "description": "Two different first delivery dates.",
	  "a": {"question_number": "3", "quote": "April 14, 2025"}, "b": {"question_number": "6", "quote": "April 21, 2025"}}]}`)
	k.plantPass(setID, "candor", `{"internal": true, "items": [{"question_number": "10", "quote": "", "reason": "`+candorSecret+`"}]}`)
}

// plantTextTemplate makes kind's template a firm file and the active firm template row,
// as the setup screen does.
func (k *kit) plantTextTemplate(matter, kind, body string) {
	k.t.Helper()
	fid := k.file(coretest.Admin, matter, kind+"-template.txt", []byte(body), nil)
	if _, err := k.ModuleDB("discovery").Exec(`UPDATE templates SET active = false WHERE kind = $1`, kind); err != nil {
		k.t.Fatal(err)
	}
	if _, err := k.ModuleDB("discovery").Exec(`
INSERT INTO templates (id, kind, name, file_id, active, updated_at, origin, file_name)
VALUES ($1, $2, $3, $4, true, now(), 'firm', $5)`,
		"tmpl-test-"+kind, kind, kind+" template", fid, kind+"-template.txt"); err != nil {
		k.t.Fatal(err)
	}
}

// formPost posts a page form to an endpoint and returns where it sends the browser.
func (k *kit) formPost(who, matter, path string, fields url.Values) string {
	k.t.Helper()
	r := k.want(k.do(who, "POST", path, matter, fields), http.StatusSeeOther)
	if !strings.Contains(r.Loc, "/m/discovery/sets/") {
		k.t.Fatalf("%s went to %q", path, r.Loc)
	}
	return r.Loc
}

func flashOf(loc string) string {
	u, err := url.Parse(loc)
	if err != nil {
		return ""
	}
	return u.Query().Get("message")
}

// The answers received page draws every pass tab with its status, its results and
// Run or Retry, and the deficiency list tab; staff reach all of it.
func TestReceivedPageDrawsEveryTab(t *testing.T) {
	k := installed(t)
	matter, id := k.receivedSet("answers-page.pdf")
	base := "/sets/" + id + "/received"

	// Without an AI provider the AI passes fail; their tabs say so and offer Retry.
	suff := k.want(k.do(coretest.Staff, "GET", base+"?tab=sufficiency", matter, nil), http.StatusOK).Body
	for _, want := range []string{"This pass failed", "Retry sufficiency", `class="badge st-attention"`, "Failed"} {
		if !strings.Contains(suff, want) {
			t.Errorf("failed sufficiency tab lacks %q", want)
		}
	}

	k.plantAIPasses(id)
	tabs := map[string][]string{
		"inventory":    {`aria-current="page">Inventory<`, "Interrogatory 5", "Objected", "Interrogatory 10", "Blank", "Run inventory again", "read by rule"},
		"people":       {"Example Geotech Labs, LLC", "Add as witness", "Organization"},
		"sufficiency":  {"Interrogatory 2", "Falls short", "the names of the other drivers", "Meets the call"},
		"consistency":  {"Dates conflict", "April 14, 2025", "April 21, 2025"},
		"candor":       {"Internal only: never goes in anything sent out", candorSecret},
		"admissions":   {"Admissions", `class="badge st-done"`},
		"deficiencies": {"Deficiency list", "Interrogatory 5", "Interrogatory 9", "Interrogatory 10", "No answer was given.", "Export to Word", "Filter by kind"},
	}
	for tab, wants := range tabs {
		body := k.want(k.do(coretest.Staff, "GET", base+"?tab="+tab, matter, nil), http.StatusOK).Body
		for _, want := range append(wants, `class="side-nav"`, "File the report to the matter", "Run every pass", "Finished") {
			if tab == "deficiencies" && want == "Finished" {
				continue
			}
			if !strings.Contains(body, want) {
				t.Errorf("%s tab lacks %q", tab, want)
			}
		}
		if tab != "candor" && strings.Contains(body, candorSecret) {
			t.Errorf("candor shows on the %s tab", tab)
		}
		if strings.Contains(body, "<no value>") || strings.Count(body, "<h1") != 1 {
			t.Errorf("%s tab: <no value> or not one h1", tab)
		}
	}
	// A set of requests received has no answers received page.
	_, reqSet, _ := k.readyRogSet()
	k.want(k.do(coretest.Staff, "GET", "/sets/"+reqSet+"/received", k.Open, nil), http.StatusConflict)

	// The JSON view says the same, for agents.
	var view struct {
		Passes []map[string]any `json:"passes"`
		Counts map[string]int   `json:"deficiency_counts"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+id+"/received", matter, nil), http.StatusOK), &view)
	if len(view.Passes) != 6 || view.Counts["blank"] != 1 || view.Counts["objected"] != 2 || view.Counts["deficient"] != 1 {
		t.Fatalf("received view: %+v", view)
	}
	for _, p := range view.Passes {
		if str(p["pass"]) == "candor" && p["internal"] != true {
			t.Error("candor is not marked internal in the JSON view")
		}
	}
}

// MOD-DSC-10 from the page: Retry on a failed pass runs it again and comes back to its
// tab with a message, while the passes that finished stand.
func TestReceivedRetryFromPage(t *testing.T) {
	k := installed(t)
	matter, id := k.receivedSet("answers-retry.pdf")
	page := k.want(k.do(coretest.Attorney, "GET", "/sets/"+id+"/received?tab=consistency", matter, nil), http.StatusOK).Body
	if !strings.Contains(page, `action="/m/discovery/api/sets/`+id+`/passes/consistency/retry"`) {
		t.Fatal("the failed consistency tab has no Retry form")
	}
	loc := k.formPost(coretest.Staff, matter, "/api/sets/"+id+"/passes/consistency/retry",
		url.Values{"_return": {"/sets/" + id + "/received?tab=consistency"}})
	if !strings.Contains(loc, "tab=consistency") || !strings.Contains(flashOf(loc), "Consistency did not finish") {
		t.Fatalf("retry came back to %q", loc)
	}
	after := k.want(k.do(coretest.Staff, "GET", "/sets/"+id+"/received?tab=consistency&message="+url.QueryEscape(flashOf(loc)), matter, nil), http.StatusOK).Body
	if !strings.Contains(after, "Retry consistency") || !strings.Contains(after, "Consistency did not finish") {
		t.Fatal("after retry the tab lacks Retry or the message")
	}
	if k.moduleCount(`SELECT COUNT(*) FROM analyses WHERE set_id = $1 AND pass IN ('people', 'admissions', 'inventory') AND status = 'done'`, id) != 3 {
		t.Fatal("the passes that finished no longer stand after a retry")
	}
	// Run every pass from the header comes back to the page too.
	loc = k.formPost(coretest.Staff, matter, "/api/sets/"+id+"/process", url.Values{"_return": {"/sets/" + id + "/received?tab=inventory"}})
	if flashOf(loc) == "" {
		t.Fatalf("run every pass came back with no message: %q", loc)
	}
	// The JSON answer for agents is unchanged.
	var out map[string]any
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/passes/candor/retry", matter, nil), http.StatusOK), &out)
	if out["retry"] != true || str(out["pass"]) != "candor" {
		t.Fatalf("retry JSON: %v", out)
	}
}

// People found: Add as witness makes a contact; when the firm already has a contact
// with the name, the duplicate check links it and the page says so.
func TestReceivedAddWitness(t *testing.T) {
	k := installed(t)
	matter, id := k.receivedSet("answers-people.pdf")
	var people struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+id+"/people", matter, nil), http.StatusOK), &people)
	byName := map[string]string{}
	for _, p := range people.Data {
		byName[str(p["name"])] = str(p["id"])
	}
	lab, firm := byName["Example Geotech Labs, LLC"], byName["Placeholder Legal, LLC"]
	if lab == "" || firm == "" {
		t.Fatalf("people found: %v", byName)
	}
	k.As(coretest.Staff).Must(http.StatusCreated, "POST", "/api/v1/contacts", map[string]any{"kind": "organization", "organization_name": "Placeholder Legal, LLC"})

	ret := url.Values{"_return": {"/sets/" + id + "/received?tab=people"}}
	if msg := flashOf(k.formPost(coretest.Staff, matter, "/api/people/"+lab+"/add-contact", ret)); !strings.Contains(msg, "Added Example Geotech Labs, LLC as a witness") {
		t.Errorf("add message %q", msg)
	}
	if msg := flashOf(k.formPost(coretest.Staff, matter, "/api/people/"+firm+"/add-contact", ret)); !strings.Contains(msg, "already exists") {
		t.Errorf("duplicate message %q", msg)
	}
	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+id+"/received?tab=people", matter, nil), http.StatusOK).Body
	if !strings.Contains(page, "Added as a witness") || !strings.Contains(page, "Linked to the existing contact") {
		t.Fatal("the people tab doesn't show the duplicate check's result")
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+id+"/people", matter, nil), http.StatusOK), &people)
	for _, p := range people.Data {
		if str(p["id"]) == firm && p["matched_existing_contact"] != true {
			t.Errorf("the duplicate isn't marked in JSON: %v", p)
		}
	}
}

// The deficiency list filters by kind, exports to Word as a file every firm user can
// open, and never carries candor (MOD-DSC-12).
func TestReceivedDeficiencyList(t *testing.T) {
	k := installed(t)
	matter, id := k.receivedSet("answers-defs.pdf")
	k.plantAIPasses(id)

	var list struct {
		Data   []map[string]any `json:"data"`
		Counts map[string]int   `json:"counts"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+id+"/deficiencies?kind=blank", matter, nil), http.StatusOK), &list)
	if len(list.Data) != 1 || str(list.Data[0]["number"]) != "10" || list.Counts["all"] != 4 {
		t.Fatalf("blank list: %+v", list)
	}
	k.want(k.do(coretest.Staff, "GET", "/api/sets/"+id+"/deficiencies?kind=candor", matter, nil), http.StatusUnprocessableEntity)
	objected := k.want(k.do(coretest.Staff, "GET", "/sets/"+id+"/received?tab=deficiencies&kind=objected", matter, nil), http.StatusOK).Body
	if !strings.Contains(objected, "Interrogatory 5") || strings.Contains(objected, "Interrogatory 10:") || strings.Contains(objected, ">Interrogatory 10<") {
		t.Fatal("the objected filter shows other kinds")
	}
	if !strings.Contains(objected, `name="kind" value="objected"`) {
		t.Fatal("the export form doesn't carry the filter")
	}

	var out map[string]any
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deficiencies/export", matter, map[string]any{}), http.StatusCreated), &out)
	text := docxText(k.downloadFile(coretest.Staff, str(out["file_id"])))
	for _, want := range []string{"DEFICIENCY LIST", "Interrogatory 2: Deficient", "Interrogatory 5: Objected", "Interrogatory 10: Blank", "the names of the other drivers"} {
		if !strings.Contains(text, want) {
			t.Errorf("deficiency export lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, candorSecret) || strings.Contains(strings.ToLower(text), "candor") {
		t.Fatalf("candor in the deficiency export:\n%s", text)
	}
	if msg := flashOf(k.formPost(coretest.Staff, matter, "/api/sets/"+id+"/deficiencies/export",
		url.Values{"kind": {"blank"}, "_return": {"/sets/" + id + "/received?tab=deficiencies&kind=blank"}})); !strings.Contains(msg, "deficiency list") {
		t.Errorf("export message %q", msg)
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deficiencies/export", matter, map[string]any{"kind": "other"}), http.StatusUnprocessableEntity)
}

// The letter and motion buttons draft from the firm's templates, every output opens for
// staff, and none carries candor (MOD-DSC-12). With a template removed, the button is
// replaced by the line naming the template to add on the Setup screen.
func TestReceivedLetterMotionAndTemplates(t *testing.T) {
	k := installed(t)
	matter, id := k.receivedSet("answers-outputs.pdf")
	k.plantAIPasses(id)
	k.plantTextTemplate(matter, "motion", "MOTION TO COMPEL\n{{matter}}\n{{discovery}}\n{{body}}")
	k.plantTextTemplate(matter, "letter", "GOLDEN RULE LETTER\n{{date}}\n{{recipient}}\nDear {{salutation}}:\n{{body}}")

	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+id+"/received?tab=deficiencies", matter, nil), http.StatusOK).Body
	for _, want := range []string{"Draft the motion to compel", "Draft the Golden Rule letter", `/api/sets/` + id + `/motion"`, `/api/sets/` + id + `/letter"`} {
		if !strings.Contains(page, want) {
			t.Errorf("with templates loaded the page lacks %q", want)
		}
	}
	ret := url.Values{"_return": {"/sets/" + id + "/received?tab=deficiencies"}}
	for path, msg := range map[string]string{"/motion": "motion to compel", "/letter": "Golden Rule letter", "/report": "analysis report"} {
		if got := flashOf(k.formPost(coretest.Staff, matter, "/api/sets/"+id+path, ret)); !strings.Contains(got, msg) {
			t.Errorf("%s came back with %q", path, got)
		}
		var out map[string]any
		k.decode(k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+path, matter, nil), http.StatusCreated), &out)
		// Staff open it: outputs are visible to every firm user.
		text := docxText(k.downloadFile(coretest.Staff, str(out["file_id"])))
		if strings.Contains(text, candorSecret) || strings.Contains(strings.ToLower(text), "candor") {
			t.Fatalf("candor in %s:\n%s", path, text)
		}
		switch path {
		case "/motion":
			if !strings.Contains(text, "MOTION TO COMPEL") || !strings.Contains(text, "Interrogatory 5") || !strings.Contains(text, "Interrogatory 2") {
				t.Errorf("motion from the firm template:\n%s", text)
			}
		case "/letter":
			if !strings.Contains(text, "GOLDEN RULE LETTER") || !strings.Contains(text, "Interrogatory 10") {
				t.Errorf("letter from the firm template:\n%s", text)
			}
		}
	}

	if _, err := k.ModuleDB("discovery").Exec(`DELETE FROM templates WHERE kind IN ('motion', 'letter')`); err != nil {
		t.Fatal(err)
	}
	staff := k.want(k.do(coretest.Staff, "GET", "/sets/"+id+"/received", matter, nil), http.StatusOK).Body
	for _, want := range []string{"Add your motion to compel template on the Setup screen", "Add your Golden Rule letter template on the Setup screen", "An admin can add it."} {
		if !strings.Contains(staff, want) {
			t.Errorf("without templates the staff page lacks %q", want)
		}
	}
	if strings.Contains(staff, "Draft the motion to compel") || strings.Contains(staff, "Draft the Golden Rule letter") {
		t.Error("the draft buttons show with no template loaded")
	}
	admin := k.want(k.do(coretest.Admin, "GET", "/sets/"+id+"/received", matter, nil), http.StatusOK).Body
	if !strings.Contains(admin, `/m/discovery/admin/`) || !strings.Contains(admin, `">Add your motion to compel template on the Setup screen</a>`) {
		t.Error("an admin's template line doesn't link to the setup screen")
	}
	var view struct {
		Outputs map[string]any `json:"outputs"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+id+"/received", matter, nil), http.StatusOK), &view)
	motion, _ := view.Outputs["motion"].(map[string]any)
	if motion["template_loaded"] != false || motion["has_items"] != true {
		t.Fatalf("outputs view: %v", view.Outputs)
	}
}
