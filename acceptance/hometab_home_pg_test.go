package acceptance

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	discovery "github.com/CharitonMedia/togavsu-discovery"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// homeJSON is GET /api/home as the acceptance tests read it.
type homeJSON struct {
	Data []struct {
		ID            string `json:"id"`
		Title         string `json:"title"`
		MatterID      string `json:"matter_id"`
		Type          string `json:"type"`
		StatusKey     string `json:"status_key"`
		StatusWord    string `json:"status_word"`
		Deadline      string `json:"deadline"`
		Overdue       bool   `json:"overdue"`
		ClientDueDate string `json:"client_due_date"`
		Group         string `json:"group"`
		WaitingOn     string `json:"waiting_on"`
		NextStep      struct {
			Label    string `json:"label"`
			Endpoint string `json:"endpoint"`
		} `json:"next_step"`
	} `json:"data"`
	Total   int `json:"total"`
	Summary struct {
		Open          int `json:"open"`
		Overdue       int `json:"overdue"`
		WaitingOnFirm int `json:"waiting_on_firm"`
		OpenQuestions int `json:"open_questions"`
	} `json:"summary"`
}

func (k *kit) home(who, query string) homeJSON {
	k.t.Helper()
	var out homeJSON
	k.decode(k.want(k.do(who, "GET", "/api/home"+query, "", nil), http.StatusOK), &out)
	return out
}

func (h homeJSON) titles() string {
	var out []string
	for _, d := range h.Data {
		out = append(out, d.Title)
	}
	return strings.Join(out, ",")
}

// homeSet starts a set on matter from a new served file and gives it a title and a
// firm deadline days from today (no deadline when days is nil).
func (k *kit) homeSet(matter, title string, days *int) string {
	k.t.Helper()
	fid, _ := k.publishMD(coretest.Attorney, matter, strings.ReplaceAll(title, " ", "-")+".pdf", k.fixture("served-1-rogs-only.md"))
	id := str(k.startSet(coretest.Attorney, matter, fid, "requests_received")["id"])
	var due any
	if days != nil {
		due = time.Now().UTC().AddDate(0, 0, *days).Format(time.DateOnly)
	}
	if _, err := k.ModuleDB(discovery.ID).Exec(`UPDATE sets SET title = $2, response_deadline = $3::date WHERE id = $1`, id, title, due); err != nil {
		k.t.Fatal(err)
	}
	return id
}

func days(n int) *int { return &n }

// Home lists every open set the viewer can see, soonest deadline first with Overdue in
// red, filters by type, what it waits on and words, counts open client questions, and
// leaves out a walled matter's set; staff and attorneys see the same list.
func TestHometabHomeList(t *testing.T) {
	k := installed(t)
	matter := k.Open
	later := k.homeSet(matter, "Home later set", days(30))
	none := k.homeSet(matter, "Home undated set", nil)
	over := k.homeSet(matter, "Home overdue set", days(-10))
	window := k.homeSet(matter, "Home window set", days(12))
	soon := k.homeSet(matter, "Home soon set", days(3))

	staff := k.home(coretest.Staff, "")
	if got := staff.titles(); got != "Home overdue set,Home soon set,Home window set,Home later set,Home undated set" {
		t.Fatalf("Home order: %s", got)
	}
	groups := map[string]string{}
	for _, d := range staff.Data {
		groups[d.ID] = d.Group
	}
	if groups[over] != "overdue" || groups[soon] != "soon" || groups[window] != "later" || groups[later] != "later" || groups[none] != "none" {
		t.Fatalf("groups %v", groups)
	}
	first := staff.Data[0]
	if !first.Overdue || first.StatusKey != "overdue" || first.StatusWord != "Overdue" {
		t.Fatalf("the overdue set doesn't read Overdue: %+v", first)
	}
	if first.NextStep.Label != "Send to client" || first.NextStep.Endpoint != "/m/discovery/api/sets/"+over+"/share" {
		t.Fatalf("next step %+v", first.NextStep)
	}
	if staff.Summary.Open != 5 || staff.Summary.Overdue != 1 || staff.Summary.WaitingOnFirm != 5 {
		t.Fatalf("summary %+v", staff.Summary)
	}

	// Staff and attorneys see the same list and the same page.
	att := k.home(coretest.Attorney, "")
	if att.titles() != staff.titles() || att.Summary != staff.Summary {
		t.Fatalf("attorney list %s %+v differs from staff %s %+v", att.titles(), att.Summary, staff.titles(), staff.Summary)
	}
	staffPage := k.want(k.do(coretest.Staff, "GET", "/home", "", nil), http.StatusOK).Body
	attPage := k.want(k.do(coretest.Attorney, "GET", "/home", "", nil), http.StatusOK).Body
	for _, page := range []string{staffPage, attPage} {
		for _, want := range []string{`id="hometab-group-overdue"`, "<strong>Overdue</strong>", "5 open sets. 1 overdue. 5 waiting on the firm.",
			`/api/sets/` + over + `/share"`, `name="_return" value="/home"`, "Client answers", `class="strip`} {
			if !strings.Contains(page, want) {
				t.Errorf("Home lacks %q", want)
			}
		}
		if strings.Index(page, "Home overdue set") > strings.Index(page, "Home soon set") || strings.Index(page, "Home later set") > strings.Index(page, "Home undated set") {
			t.Error("Home isn't soonest deadline first")
		}
	}

	// A walled matter's set shows to the attorney on the wall, never to staff.
	walled := k.homeSet(k.Walled, "WALLED HOME SECRET", days(-20))
	if got := k.home(coretest.Staff, ""); strings.Contains(got.titles(), "WALLED") || got.Summary.Open != 5 {
		t.Fatalf("staff see the walled set: %s %+v", got.titles(), got.Summary)
	}
	if got := k.home(coretest.Attorney, ""); len(got.Data) != 6 || got.Data[0].ID != walled {
		t.Fatalf("the attorney on the wall should see the walled set first: %s", got.titles())
	}
	for _, path := range []string{"/home", "/widget/due", "/api/widget/due"} {
		if body := k.want(k.do(coretest.Staff, "GET", path, "", nil), http.StatusOK).Body; strings.Contains(body, "WALLED") || strings.Contains(body, walled) {
			t.Errorf("%s shows the walled set to staff", path)
		}
	}

	// Filters: what it waits on, its type and words, by query parameter on the page too.
	k.shareWithClient(matter, soon)
	if _, err := k.ModuleDB(discovery.ID).Exec(`UPDATE sets SET type_override = 'requests_for_production' WHERE id = $1`, later); err != nil {
		t.Fatal(err)
	}
	if got := k.home(coretest.Staff, "?waiting=client"); got.titles() != "Home soon set" || got.Data[0].WaitingOn != "client" || got.Total != 1 || got.Summary.Open != 5 {
		t.Fatalf("waiting=client: %s %+v", got.titles(), got.Summary)
	}
	if got := k.home(coretest.Staff, "?type=requests_for_production"); got.titles() != "Home later set" {
		t.Fatalf("type filter: %s", got.titles())
	}
	if got := k.home(coretest.Staff, "?q=window"); got.titles() != "Home window set" {
		t.Fatalf("search: %s", got.titles())
	}
	if got := k.home(coretest.Staff, "?limit=2&offset=1"); got.titles() != "Home soon set,Home window set" || got.Total != 5 {
		t.Fatalf("paging: %s total %d", got.titles(), got.Total)
	}
	page := k.want(k.do(coretest.Staff, "GET", "/home?"+url.Values{"q": {"undated"}}.Encode(), "", nil), http.StatusOK).Body
	if !strings.Contains(page, "Home undated set") || strings.Contains(page, "Home overdue set") || !strings.Contains(page, "Showing 1 of 5 open sets") || !strings.Contains(page, `value="undated"`) {
		t.Error("the search box doesn't filter the page by query parameter")
	}

	// The client due date shows when slice A has one, and open client questions count.
	clientDue := time.Now().UTC().AddDate(0, 0, -2).Format(time.DateOnly)
	if _, err := k.ModuleDB(discovery.ID).Exec(`INSERT INTO set_deadlines (set_id, client_due_date, updated_at) VALUES ($1, $2::date, now())
ON CONFLICT (set_id) DO UPDATE SET client_due_date = EXCLUDED.client_due_date`, soon, clientDue); err != nil {
		t.Fatal(err)
	}
	qid := k.questionIDs(matter, soon)[0]
	k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+soon+"/questions/"+qid+"/ask", matter, map[string]any{"text": "Does this include my old job?"}), http.StatusCreated)
	got := k.home(coretest.Staff, "?waiting=client")
	if got.Summary.OpenQuestions != 1 {
		t.Fatalf("open questions %+v", got.Summary)
	}
	if got.Data[0].ClientDueDate != clientDue {
		t.Fatalf("client due date %q, want %q", got.Data[0].ClientDueDate, clientDue)
	}
	page = k.want(k.do(coretest.Staff, "GET", "/home", "", nil), http.StatusOK).Body
	if !strings.Contains(page, "Client answers due") {
		t.Error("Home doesn't show the client due date")
	}
	if !strings.Contains(page, "1 open question from a client") || !strings.Contains(page, "/questions?") {
		t.Error("Home doesn't link the open client question")
	}
}

// The widget shows the sets due within widget_due_days, Overdue first, and nothing later
// or undated; GET /api/home?due_within= answers the same window.
func TestHometabWidgetWindow(t *testing.T) {
	k := installed(t)
	matter := k.Open
	k.homeSet(matter, "Widget far set", days(20))
	k.homeSet(matter, "Widget undated set", nil)
	k.homeSet(matter, "Widget near set", days(12))
	k.homeSet(matter, "Widget overdue set", days(-4))
	k.homeSet(matter, "Widget soon set", days(2))

	body := k.want(k.do(coretest.Staff, "GET", "/widget/due", "", nil), http.StatusOK).Body
	for _, want := range []string{"Widget overdue set", "Widget soon set", "Widget near set", "Next 14 days, 1 overdue", "<strong>Overdue</strong>", `class="strip`} {
		if !strings.Contains(body, want) {
			t.Errorf("the widget lacks %q", want)
		}
	}
	for _, not := range []string{"Widget far set", "Widget undated set"} {
		if strings.Contains(body, not) {
			t.Errorf("the widget shows %q, outside 14 days", not)
		}
	}
	if !(strings.Index(body, "Widget overdue set") < strings.Index(body, "Widget soon set") && strings.Index(body, "Widget soon set") < strings.Index(body, "Widget near set")) {
		t.Error("the widget isn't Overdue first, then soonest")
	}
	if got := k.home(coretest.Staff, "?due_within=14"); got.titles() != "Widget overdue set,Widget soon set,Widget near set" {
		t.Fatalf("due_within=14: %s", got.titles())
	}
	// build 1's listDueSets still answers.
	k.want(k.do(coretest.Staff, "GET", "/api/widget/due", "", nil), http.StatusOK)

	// The window follows the widget_due_days setting.
	k.setModuleSettings(map[string]string{"widget_due_days": "30"})
	body = k.want(k.do(coretest.Attorney, "GET", "/widget/due", "", nil), http.StatusOK).Body
	if !strings.Contains(body, "Widget far set") || strings.Contains(body, "Widget undated set") || !strings.Contains(body, "Next 30 days") {
		t.Error("the widget doesn't follow widget_due_days")
	}
}

// Home with no open sets says how to start one.
func TestHometabEmpty(t *testing.T) {
	k := installed(t)
	body := k.want(k.do(coretest.Staff, "GET", "/home", "", nil), http.StatusOK).Body
	if !strings.Contains(body, "No open discovery sets") || !strings.Contains(body, "ROGs / RFP") || !strings.Contains(body, "0 open sets.") {
		t.Error("the empty Home doesn't say how to start a set")
	}
	if got := k.home(coretest.Staff, ""); len(got.Data) != 0 || got.Total != 0 {
		t.Fatalf("empty list %+v", got)
	}
}
