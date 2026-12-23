package discovery

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

var hometabToday = time.Date(2026, time.December, 19, 9, 0, 0, 0, time.UTC)

// hometabRow is a row the way homeData builds one, for a set due on date.
func hometabRow(id, title, matter, typ, status, date string) homeRow {
	due := newDeadline(date, hometabToday)
	key, word := setTone(status, due.Overdue)
	r := homeRow{setSummary: setSummary{ID: id, Title: title, Matter: matter, MatterID: "m-" + matter, Status: key, Word: word, Due: due,
		Strip: questionStrip("Requests", nil, nil, due.Overdue, false)},
		Stored: status, Direction: "requests_received", Type: typ, TypeWord: typeWord(typ), Group: homeGroupOf(due)}
	if typ == typeAnswersReceived {
		r.Direction, r.TypeWord = "answers_received", "Answers received"
	}
	if key == stOverdue {
		_, r.Stage = setTone(status, false)
	}
	r.Waiting = waitingOn(status, r.Direction, false)
	r.FirmTurn = firmTurn(status, r.Waiting)
	r.HasClient = r.Direction == "requests_received"
	r.Client = progressBar{Value: 1, Max: 3, Label: "Client answers"}
	r.Next = homeNext(setFlow{Set: setRow{ID: id, Status: status, Direction: r.Direction}}, "ctx-token", "/home", true)
	return r
}

func hometabRows() []homeRow {
	over := hometabRow("overdue", "First interrogatories", "2026-0001 Sample v. Placeholder", "interrogatories", "in_progress", "2026-12-10")
	over.ClientDue = newDeadline("2026-12-05", hometabToday)
	return []homeRow{
		hometabRow("later", "Second requests for production", "2026-0001 Sample v. Placeholder", "requests_for_production", "shared", "2027-01-30"),
		hometabRow("none", "Answers to our interrogatories", "2026-0001 Sample v. Placeholder", typeAnswersReceived, "ready", ""),
		hometabRow("soon", "Requests for admission", "2026-0002 Example v. Testcounty", "requests_for_admission", "submitted", "2026-12-26"),
		over,
		hometabRow("today", "Checklist for Avery Sample", "2026-0002 Example v. Testcounty", "checklist", "attorney_approved", "2026-12-19"),
	}
}

func ids(rows []homeRow) string {
	var out []string
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return strings.Join(out, ",")
}

// Rows sort by the firm deadline with no deadline last, and fall into Overdue, the
// next 7 days (today and the seventh day included), Later and No deadline yet.
func TestHometabSortAndGroups(t *testing.T) {
	rows := hometabRows()
	sortHomeRows(rows)
	if got := ids(rows); got != "overdue,today,soon,later,none" {
		t.Fatalf("sorted %s", got)
	}
	groups := groupHomeRows(rows)
	var got []string
	for _, g := range groups {
		got = append(got, g.Key+"="+ids(g.Rows))
	}
	if strings.Join(got, " ") != "overdue=overdue soon=today,soon later=later none=none" {
		t.Fatalf("groups %v", got)
	}
	if groups[zero].Title != "Overdue" || groups[one].Title != "Due in the next 7 days" || groups[zero].CountText() != "1 set" || groups[one].CountText() != "2 sets" {
		t.Fatalf("group titles %+v", groups)
	}
	for date, want := range map[string]string{"2026-12-18": groupOverdue, "2026-12-19": groupSoon, "2026-12-26": groupSoon, "2026-12-27": groupLater, "": groupNone} {
		if g := homeGroupOf(newDeadline(date, hometabToday)); g != want {
			t.Errorf("%q groups as %s, want %s", date, g, want)
		}
	}
	if len(groupHomeRows(nil)) != zero {
		t.Error("no rows should make no groups")
	}
	// Equal dates keep the order they came in.
	same := []homeRow{hometabRow("b", "B", "", "mixed", "ready", "2027-01-02"), hometabRow("a", "A", "", "mixed", "ready", "2027-01-02")}
	sortHomeRows(same)
	if ids(same) != "b,a" {
		t.Errorf("equal dates reordered: %s", ids(same))
	}
}

// An overdue set reads Overdue in red, keeps its step beside it, and counts in the summary.
func TestHometabOverdueAndSummary(t *testing.T) {
	rows := hometabRows()
	var over homeRow
	for _, r := range rows {
		if r.ID == "overdue" {
			over = r
		}
	}
	if over.Status != stOverdue || over.Word != "Overdue" || over.Stage != "Client answering" || !over.Due.Overdue {
		t.Fatalf("overdue row %+v", over)
	}
	sum := summarizeHome(rows)
	// Waiting on the firm: the approved set, the submitted set and the answers received
	// set; not the two with the client.
	if sum.Open != 5 || sum.Overdue != one || sum.WaitingOnFirm != 3 {
		t.Fatalf("summary %+v", sum)
	}
	if sum.Text() != "5 open sets. 1 overdue. 3 waiting on the firm." {
		t.Errorf("summary text %q", sum.Text())
	}
	if (homeSummary{Open: one}).Text() != "1 open set. 0 overdue. 0 waiting on the firm." {
		t.Errorf("one set reads %q", (homeSummary{Open: one}).Text())
	}
	if (homeSummary{OpenQuestions: one}).QuestionsText() != "1 open question from a client" || (homeSummary{OpenQuestions: 2}).QuestionsText() != "2 open questions from clients" {
		t.Error("question counts read wrong")
	}
}

// What each status waits on, and when it is the firm's move.
func TestHometabWaitingOn(t *testing.T) {
	cases := []struct {
		status, direction string
		made              bool
		want              string
		firm              bool
	}{
		{"processing", "requests_received", false, "", false},
		{"ready", "requests_received", false, "", true},
		{"shared", "requests_received", false, waitClient, false},
		{"in_progress", "requests_received", false, waitClient, false},
		{"submitted", "requests_received", false, waitReview, true},
		{"firm_reviewed", "requests_received", false, waitReview, true},
		{"attorney_approved", "requests_received", false, waitResponse, true},
		{"attorney_approved", "requests_received", true, waitServe, true},
		{"failed", "requests_received", false, "", true},
		{"analyzing", "answers_received", false, "", false},
		{"ready", "answers_received", false, "", true},
	}
	for _, c := range cases {
		got := waitingOn(c.status, c.direction, c.made)
		if got != c.want || firmTurn(c.status, got) != c.firm {
			t.Errorf("%s %s made=%v: waiting %q firm %v, want %q %v", c.status, c.direction, c.made, got, firmTurn(c.status, got), c.want, c.firm)
		}
	}
}

// Filters: unknown values are dropped; type, waiting, words and the due window narrow.
func TestHometabFilters(t *testing.T) {
	f := parseHomeFilter(url.Values{"type": {"bogus"}, "waiting": {"nobody"}, "q": {"  first   interrog "}, "due_within": {"-3"}})
	if f.Type != "" || f.Waiting != "" || f.Query != "first interrog" || f.DueWithin != zero || !f.Set() {
		t.Fatalf("parsed %+v", f)
	}
	if (homeFilter{}).Set() {
		t.Error("an empty filter reads as set")
	}
	rows := hometabRows()
	sortHomeRows(rows)
	for q, want := range map[string]string{
		"type=interrogatories":     "overdue",
		"type=answers_received":    "none",
		"type=checklist":           "today",
		"waiting=client":           "overdue,later",
		"waiting=review":           "soon",
		"waiting=response":         "today",
		"waiting=serve":            "",
		"q=placeholder":            "overdue,later,none",
		"q=Testcounty+admission":   "soon",
		"q=answers+received":       "none",
		"q=nothing+like+this":      "",
		"due_within=7":             "overdue,today,soon",
		"due_within=14":            "overdue,today,soon",
		"due_within=60":            "overdue,today,soon,later",
		"type=interrogatories&q=x": "",
		"waiting=client&q=second":  "later",
	} {
		v, err := url.ParseQuery(q)
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(filterHomeRows(rows, parseHomeFilter(v))); got != want {
			t.Errorf("%s: %s, want %s", q, got, want)
		}
	}
	if got := ids(widgetRows(rows, 14)); got != "overdue,today,soon" {
		t.Errorf("widget rows %s", got)
	}
	if r := homeReturn(homeFilter{Type: "mixed", Query: "a b"}); r != "/home?q=a+b&type=mixed" {
		t.Errorf("return %q", r)
	}
	if homeReturn(homeFilter{}) != "/home" {
		t.Error("an empty filter should return to /home")
	}
	opts := options(homeWaits, waitReview)
	if !opts[one].Selected || opts[zero].Selected || homeWaits[one].Selected {
		t.Errorf("options %+v", opts)
	}
}

// Each set has one next step: the set page's, coming back to Home after a form posts;
// Check the answers for answers received; Open set when there is nothing else.
func TestHometabNextStep(t *testing.T) {
	ready := homeNext(setFlow{Set: setRow{ID: "s1", Status: "ready", Direction: "requests_received"}}, "x", "/home?type=mixed", true)
	if ready.Label != "Send to client" || ready.API != "sets/s1/share" || ready.Return != "/home?type=mixed" || ready.Kind != "primary" {
		t.Errorf("ready %+v", ready)
	}
	review := homeNext(setFlow{Set: setRow{ID: "s1", Status: "submitted", Direction: "requests_received"}, ReviewPage: true}, "x", "/home", true)
	if review.Label != "Review answers" || !strings.Contains(review.Href, "/sets/s1/review?") {
		t.Errorf("review %+v", review)
	}
	serve := homeNext(setFlow{Set: setRow{ID: "s1", Status: "attorney_approved", Direction: "requests_received"}, ResponseMade: true}, "x", "/home", true)
	if serve.Label != "Serve" || serve.Return != "/home" {
		t.Errorf("serve %+v", serve)
	}
	got := homeNext(setFlow{Set: setRow{ID: "s2", Status: "ready", Direction: "answers_received"}}, "x", "/home", true)
	if got.Label != "Check the answers" || !strings.Contains(got.Href, "/sets/s2/received?") {
		t.Errorf("answers received %+v", got)
	}
	if got := homeNext(setFlow{Set: setRow{ID: "s2", Status: "ready", Direction: "answers_received"}}, "x", "/home", false); got.Label != "Open set" {
		t.Errorf("answers received without the page %+v", got)
	}
	if got := homeNext(setFlow{Set: setRow{ID: "s3", Status: "processing", Direction: "requests_received"}}, "x", "/home", true); got.Label != "Open set" || !strings.Contains(got.Href, "/sets/s3?") {
		t.Errorf("processing %+v", got)
	}
}

// hometabSamplePages is Home and the widget with data shaped like their handlers', for
// TestPagesDraw in foundation_pages_test.go.
func hometabSamplePages(t *testing.T) map[string]pageData {
	t.Helper()
	admin := viewer{UserID: "u1", Roles: []string{"admin"}, Token: "ctx-token"}
	s := &Server{}
	nav := s.nav(admin, "ctx-token", "", "sets")
	head := pageHead{Title: "Discovery", Subtitle: "Open sets on every matter you can see, soonest deadline first", Nav: "sets"}
	rows := hometabRows()
	sortHomeRows(rows)
	data := func(rows []homeRow, f homeFilter, questions int) homePageData {
		shown := filterHomeRows(rows, f)
		sum := summarizeHome(rows)
		sum.OpenQuestions = questions
		return homePageData{Summary: sum, Groups: groupHomeRows(shown), Filter: f, Shown: len(shown),
			Types: options(homeTypes, f.Type), Waits: options(homeWaits, f.Waiting), Questions: true,
			QuestionsHref: pageLink("ctx-token", "/questions"), Clear: pageLink("ctx-token", "/home"), Start: homeStart}
	}
	page := func(d any) pageData {
		return pageData{Title: "Discovery", Context: "ctx-token", CSRF: "csrf", Viewer: admin, Head: head, Nav: nav, Data: d}
	}
	widget := func(rows []homeRow) pageData {
		return pageData{Title: "Discovery due", Context: "ctx-token", Viewer: admin,
			Data: map[string]any{"Sets": rows, "Days": 14, "Overdue": one, "Home": pageLink("ctx-token", "/home")}}
	}
	return map[string]pageData{
		"home":          page(data(rows, homeFilter{}, 2)),
		"home/0":        page(data(nil, homeFilter{}, zero)),
		"home/filtered": page(data(rows, homeFilter{Waiting: waitClient, Query: "second"}, one)),
		"home/nomatch":  page(data(rows, homeFilter{Type: "mixed"}, zero)),
		"widget":        widget(widgetRows(rows, 14)),
		"widget/0":      widget(nil),
	}
}

// Home draws the summary, the question count, the groups in order with the next step,
// keeps the filters, and says how to start a set when there is none.
func TestHometabPages(t *testing.T) {
	sp := hometabSamplePages(t)
	home := drawPage(t, "home", sp["home"])
	for _, want := range []string{"5 open sets. 1 overdue. 3 waiting on the firm.", "2 open questions from clients", `href="/m/discovery/questions?context=ctx-token"`,
		"Client answers due", "Response due", `name="type"`, `name="waiting"`, `name="q"`, "Send to client", "Check the answers", "Review answers",
		`class="strip`, "set-row", "<strong>Overdue</strong>", "Client answering", `name="_return" value="/home"`, "1 of 3"} {
		if !strings.Contains(home, want) {
			t.Errorf("Home lacks %q", want)
		}
	}
	order := []string{`id="hometab-group-overdue"`, `id="hometab-group-soon"`, `id="hometab-group-later"`, `id="hometab-group-none"`}
	last := -one
	for _, id := range order {
		i := strings.Index(home, id)
		if i < last {
			t.Errorf("%s is out of order", id)
		}
		last = i
	}
	if strings.Contains(home, "Clear filters") {
		t.Error("Clear filters shows with no filter")
	}
	filtered := drawPage(t, "home/filtered", sp["home/filtered"])
	for _, want := range []string{`<option value="client" selected>`, `value="second"`, "Showing 1 of 5 open sets", "Clear filters", "1 open question from a client"} {
		if !strings.Contains(filtered, want) {
			t.Errorf("filtered Home lacks %q", want)
		}
	}
	if strings.Contains(filtered, "First interrogatories") {
		t.Error("a set outside the filter shows")
	}
	if nomatch := drawPage(t, "home/nomatch", sp["home/nomatch"]); !strings.Contains(nomatch, "No sets match these filters") {
		t.Error("no empty state for filters that match nothing")
	}
	empty := drawPage(t, "home/0", sp["home/0"])
	if !strings.Contains(empty, "No open discovery sets") || !strings.Contains(empty, "ROGs / RFP") || strings.Contains(empty, `name="waiting"`) {
		t.Error("the empty Home doesn't say how to start a set")
	}
	widget := drawPage(t, "widget", sp["widget"])
	if strings.Index(widget, "First interrogatories") > strings.Index(widget, "Requests for admission") || strings.Contains(widget, "Second requests") {
		t.Error("the widget isn't overdue first within 14 days")
	}
	if !strings.Contains(widget, "Next 14 days, 1 overdue") || !strings.Contains(widget, `class="strip`) || !strings.Contains(widget, "See every open set") {
		t.Error("the widget lacks its line, strips or Home link")
	}
	if w := drawPage(t, "widget/0", sp["widget/0"]); !strings.Contains(w, "Nothing due in the next 14 days") {
		t.Error("the empty widget doesn't say so")
	}
}

// The JSON row carries the endpoint for a posted next step and the page for a link.
func TestHometabJSON(t *testing.T) {
	rows := hometabRows()
	byID := map[string]homeSetJSON{}
	for _, r := range rows {
		byID[r.ID] = homeJSON(r)
	}
	over := byID["overdue"]
	if !over.Overdue || over.DaysLeft == nil || *over.DaysLeft != -9 || over.Group != groupOverdue || over.WaitingOn != waitClient || over.ClientAnswered == nil {
		t.Errorf("overdue %+v", over)
	}
	if none := byID["none"]; none.DaysLeft != nil || none.ClientAnswered != nil || none.NextStep.Page == "" || none.Type != typeAnswersReceived {
		t.Errorf("answers received %+v", none)
	}
	if later := byID["later"]; later.NextStep.Page == "" || later.NextStep.Label != "Send to client" {
		t.Errorf("shared %+v", later)
	}
	ready := homeJSON(hometabRow("r", "Ready", "", "mixed", "ready", ""))
	if ready.NextStep.Method != "POST" || ready.NextStep.Endpoint != "/m/discovery/api/sets/r/share" {
		t.Errorf("ready step %+v", ready.NextStep)
	}
}
