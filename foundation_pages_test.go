package discovery

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// samplePages is every page template with data shaped like its handler's, so each page
// is drawn once in the tests.
func samplePages(t *testing.T) map[string]pageData {
	t.Helper()
	today := time.Date(2026, time.December, 19, 9, 0, 0, 0, time.UTC)
	admin := viewer{UserID: "u1", Roles: []string{"admin"}, Token: "ctx-token"}
	client := viewer{UserID: "c1", Roles: []string{"client"}, Token: "ctx-token"}
	m := &coreMatter{ID: "m1", Number: "2026-0001", Name: "Sample v. Placeholder"}
	qs := []questionRow{
		{ID: "q1", Number: "1", ItemType: "interrogatory", ExactText: "State your full name and every address.\nInclude dates.", PlainText: "What is your name and where have you lived?",
			ClientAnswer: "Avery Sample, 1 Test Lane", AnswerState: "draft", ValidationStatus: "pass", ValidationMessage: "This answer covers the question."},
		{ID: "q2", Number: "2", ItemType: "request_for_production", ExactText: "Produce all bank statements.", PlainText: "Send your bank statements.",
			AnswerState: "draft", ValidationStatus: "needs_attention", ValidationMessage: "Some months are missing.", ValidationMissing: "March 2026"},
		{ID: "q3", Number: "5a", ItemType: "request_for_admission", ExactText: "Admit the contract was signed.", SubParts: []string{"the date", "the place"}, Hint: "A yes or no, with any reason."},
		{ID: "q4", Number: "3 to 5", ItemType: "interrogatory", ExactText: "Describe the events.", ComeBack: true, ObjectionText: "Overly broad.", ReviewNotes: "Ask about dates."},
	}
	anchor := func(q questionRow) string { return "#" + questionAnchor(q.Number) }
	rows := []setSummary{
		{ID: "s1", Title: "First interrogatories", Matter: "2026-0001 Sample v. Placeholder", Status: stOverdue, Word: "Overdue",
			Due: newDeadline("2026-12-10", today), Strip: questionStrip("Requests", qs, nil, true, false)},
		{ID: "s2", Title: "Requests for production", Matter: "2026-0001 Sample v. Placeholder", Status: stAttention, Word: "Client finished: review",
			Due: newDeadline("2026-12-30", today), Strip: questionStrip("Requests", qs, nil, false, false)},
		{ID: "s3", Title: "Answers received", Status: stNone, Word: "Ready to send", Strip: questionStrip("Requests", nil, nil, false, false)},
	}
	s := &Server{}
	nav := s.nav(admin, "ctx-token", m.ID, "sets")
	files := []startFile{{ID: "f1", Name: "Served interrogatories.pdf", Added: "2026-12-18", Checked: true}, {ID: "f2", Name: "Letter.docx", Added: "2026-12-01"}}
	head := func(title, nav string, actions ...action) pageHead {
		return pageHead{Title: title, Subtitle: "2026-0001 Sample v. Placeholder", Nav: nav, Actions: actions}
	}
	next := action{Label: "Send to client", Kind: "primary", API: "sets/s1/share", Return: "/sets/s1"}
	st := questionStrip("Client answers", qs, anchor, false, true)
	cst := questionStrip("Your answers", qs, anchor, false, true).Called("Question")
	var todo []chip
	for _, c := range st.Cells {
		if c.Status != stDone {
			todo = append(todo, chip{Label: "Question " + c.Number, Href: c.Href, Status: c.Status})
		}
	}
	return map[string]pageData{
		"home":     {Title: "Discovery", Context: "ctx-token", CSRF: "csrf", Viewer: admin, Head: head("Discovery", "sets"), Nav: s.nav(admin, "ctx-token", "", "sets"), Data: map[string]any{"Sets": rows}},
		"home/0":   {Title: "Discovery", Context: "ctx-token", Viewer: admin, Head: head("Discovery", "sets"), Nav: nav, Data: map[string]any{"Sets": []setSummary(nil)}},
		"widget":   {Title: "Discovery due", Context: "ctx-token", Viewer: admin, Data: map[string]any{"Sets": rows, "Days": 14}},
		"widget/0": {Title: "Discovery due", Context: "ctx-token", Viewer: admin, Data: map[string]any{"Sets": []setSummary(nil), "Days": 14}},
		"matter": {Title: "Discovery", Context: "ctx-token", Viewer: admin, Matter: m, Head: head("Discovery", "sets"), Nav: nav, Message: "Set started",
			Data: map[string]any{"MatterID": m.ID, "Sets": rows, "Flags": []string{"Client completed: review"}, "Start": action{Label: "Start a set from a document", Kind: "primary", Href: "/m/discovery/matter/start?context=x"}}},
		"matter/0": {Title: "Discovery", Context: "ctx-token", Viewer: admin, Matter: m, Head: head("Discovery", "sets"), Nav: nav,
			Data: map[string]any{"MatterID": m.ID, "Sets": []setSummary(nil), "Start": action{Label: "Start a set from a document", Kind: "primary", Href: "/m/discovery/matter/start?context=x"}}},
		"start":       {Title: "Start", Context: "ctx-token", CSRF: "csrf", Viewer: admin, Matter: m, Head: head("Start a discovery set", "sets"), Nav: nav, Data: map[string]any{"MatterID": m.ID, "Files": files, "Listed": true, "Back": "/m/discovery/matter"}},
		"start/0":     {Title: "Start", Context: "ctx-token", CSRF: "csrf", Viewer: admin, Matter: m, Head: head("Start a discovery set", "sets"), Nav: nav, Data: map[string]any{"MatterID": m.ID, "Files": []startFile(nil), "Listed": true, "Back": "/m/discovery/matter"}},
		"start/typed": {Title: "Start", Context: "ctx-token", CSRF: "csrf", Viewer: admin, Matter: m, Head: head("Start a discovery set", "sets"), Nav: nav, Data: map[string]any{"MatterID": m.ID, "Files": []startFile(nil), "Listed": false, "Back": "/m/discovery/matter"}},
		"set": {Title: "First interrogatories", Context: "ctx-token", CSRF: "csrf", Viewer: admin, Matter: m, Head: head("First interrogatories", "sets", next), Nav: nav,
			Data: map[string]any{"ID": "s1", "Title": "First interrogatories", "Status": stProgress, "Word": "Client answering", "Type": "Interrogatories",
				"ServingParty": "Riley Placeholder", "Received": "Dec 1, 2026", "Due": newDeadline("2026-12-19", today), "Strip": st,
				"Panel":     []panelSection{{Heading: "Instructions", Text: "Answer under oath."}, {Heading: "Definitions"}},
				"Questions": qs, "Flags": []string{"Firm reviewed: attorney review"}, "Back": "/m/discovery/matter"}},
		"set/0": {Title: "Set", Context: "ctx-token", Viewer: admin, Matter: m, Head: head("Set", "sets"), Nav: nav,
			Data: map[string]any{"ID": "s1", "Status": stNone, "Type": "Type not set", "Strip": questionStrip("Client answers", nil, nil, false, true), "Questions": []questionRow(nil), "Back": "/m/discovery/matter"}},
		"client": {Title: "First interrogatories", Context: "ctx-token", Viewer: client, Head: pageHead{Title: "First interrogatories"},
			Data: map[string]any{"Title": "First interrogatories", "Questions": qs, "Strip": cst, "Todo": todo, "Submitted": false, "Instructions": "Answer each one."}},
		"client/sent": {Title: "First interrogatories", Context: "ctx-token", Viewer: client, Head: pageHead{Title: "First interrogatories"},
			Data: map[string]any{"Title": "First interrogatories", "Questions": []questionRow(nil), "Strip": questionStrip("Your answers", nil, nil, false, true), "Submitted": true}},
		"admin":   {Title: "Setup", Context: "ctx-token", Viewer: admin, Head: head("Setup", "setup"), Nav: s.nav(admin, "ctx-token", "", "setup"), Data: map[string]any{"Objections": []objectionRow{{Key: "overbroad", Label: "Overly broad", Body: "The request is overly broad."}}}},
		"admin/0": {Title: "Setup", Context: "ctx-token", Viewer: admin, Head: head("Setup", "setup"), Nav: nav, Data: map[string]any{"Objections": []objectionRow(nil)}},
	}
}

// drawPage executes a page template, sample keys like "home/0" naming the template
// before the slash.
func drawPage(t *testing.T, key string, data any) string {
	t.Helper()
	name, _, _ := strings.Cut(key, "/")
	var buf bytes.Buffer
	if err := pages.ExecuteTemplate(&buf, name, data); err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	return buf.String()
}

var (
	tagRE   = regexp.MustCompile(`<(/?)([a-zA-Z][a-zA-Z0-9]*)\b[^>]*?(/?)>`)
	idRE    = regexp.MustCompile(`\sid="([^"]+)"`)
	forRE   = regexp.MustCompile(`\s(?:for|aria-labelledby|aria-describedby)="([^"]+)"`)
	hrefRE  = regexp.MustCompile(`\shref="#([^"]+)"`)
	textRE  = regexp.MustCompile(`>([^<]*)<`)
	voidTag = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true, "input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true}
)

// checkMarkup reports unbalanced tags, duplicate ids, labels and references to ids that
// aren't on the page, and in-page links to missing anchors.
func checkMarkup(t *testing.T, key, page string) {
	t.Helper()
	body := regexp.MustCompile(`(?s)<!doctype html>`).ReplaceAllString(page, "")
	var stack []string
	for _, m := range tagRE.FindAllStringSubmatch(body, -1) {
		closing, name, self := m[1] == "/", strings.ToLower(m[2]), m[3] == "/"
		if voidTag[name] || self {
			continue
		}
		if !closing {
			stack = append(stack, name)
			continue
		}
		if len(stack) == zero || stack[len(stack)-1] != name {
			t.Errorf("%s: </%s> closes %v", key, name, stack)
			return
		}
		stack = stack[:len(stack)-1]
	}
	if len(stack) != zero {
		t.Errorf("%s: unclosed tags %v", key, stack)
	}
	ids := map[string]bool{}
	for _, m := range idRE.FindAllStringSubmatch(page, -1) {
		if ids[m[1]] {
			t.Errorf("%s: duplicate id %q", key, m[1])
		}
		ids[m[1]] = true
	}
	for _, m := range forRE.FindAllStringSubmatch(page, -1) {
		for _, ref := range strings.Fields(m[1]) {
			if !ids[ref] {
				t.Errorf("%s: a label or aria reference names id %q, which isn't on the page", key, ref)
			}
		}
	}
	for _, m := range hrefRE.FindAllStringSubmatch(page, -1) {
		if !ids[m[1]] {
			t.Errorf("%s: a link goes to #%s, which isn't on the page", key, m[1])
		}
	}
	if strings.Count(page, "<h1") != one && !strings.Contains(key, "widget") {
		t.Errorf("%s: %d h1 headings, want 1", key, strings.Count(page, "<h1"))
	}
}

// Every page draws with sample data into balanced markup with working references,
// and every word a person reads follows the writing rules.
func TestPagesDraw(t *testing.T) {
	for key, data := range samplePages(t) {
		page := drawPage(t, key, data)
		checkMarkup(t, key, page)
		for _, m := range textRE.FindAllStringSubmatch(page, -1) {
			checkCopy(t, key, m[1])
		}
		if strings.Contains(page, "<no value>") {
			t.Errorf("%s: a template printed <no value>", key)
		}
		if strings.Contains(page, " style=") {
			t.Errorf("%s: an inline style; the page CSP refuses them", key)
		}
	}
	errPage := drawPage(t, "error", map[string]any{"Status": 422, "Body": map[string]any{"message": "file_id is required"}, "Context": "x"})
	checkMarkup(t, "error", errPage)
	checkMarkup(t, "error/404", drawPage(t, "error", map[string]any{"Status": 404, "Body": map[string]any{}, "Context": "x"}))
}

// The firm shell links every embedded stylesheet with style.css first, marks the
// current navigation item, and shows Setup only to admins; the client shell has no
// navigation and has the text size control.
func TestShells(t *testing.T) {
	sp := samplePages(t)
	home := drawPage(t, "home", sp["home"])
	if !strings.Contains(home, `href="/m/discovery/static/style.css"`) || strings.Index(home, "style.css") > strings.Index(home, "app.js") {
		t.Error("the firm shell doesn't link style.css first")
	}
	if !regexp.MustCompile(`aria-current="page">Sets<`).MatchString(home) {
		t.Error("Sets is not marked current on Home")
	}
	if !strings.Contains(home, ">Setup<") {
		t.Error("an admin doesn't see Setup")
	}
	staff := (&Server{}).nav(viewer{Roles: []string{"staff"}}, "x", "", "sets")
	staffSetup := false
	for _, it := range staff {
		staffSetup = staffSetup || it.Key == "setup"
		// Staff see the setup checklist read-only (PRD-2 MOD-DSC-34: only settings refuse
		// staff); the admin-only pages never show in their navigation.
		if it.Key == "setup" && !strings.Contains(it.Href, "/admin/setup?") {
			t.Errorf("staff Setup goes to %q, not the read-only checklist", it.Href)
		}
		if strings.Contains(it.Href, "/admin/library") {
			t.Error("staff see the admin-only objection library page")
		}
		if it.Href == "" || !strings.Contains(it.Href, "context=x") {
			t.Errorf("nav %s has no context link: %q", it.Key, it.Href)
		}
	}
	if !staffSetup {
		t.Error("staff don't see the setup checklist")
	}
	inMatter := (&Server{}).nav(viewer{Roles: []string{"staff"}}, "x", "m1", "sets")
	if len(inMatter) == zero || !strings.Contains(inMatter[zero].Href, "/matter?") || !strings.Contains(inMatter[zero].Href, "matter_id=m1") {
		t.Errorf("Sets inside a matter should go to the matter tab: %+v", inMatter)
	}
	client := drawPage(t, "client", sp["client"])
	if strings.Contains(client, "side-nav") || !strings.Contains(client, "data-text-size-control") {
		t.Error("the client shell has navigation or lacks the text size control")
	}
	for _, css := range stylesheets() {
		if _, err := pagesFS.ReadFile("pages/" + css); err != nil {
			t.Errorf("listed stylesheet %s isn't embedded", css)
		}
	}
}

// The strip counts statuses, words them, and labels every cell.
func TestStrip(t *testing.T) {
	qs := []questionRow{
		{Number: "1", AnswerState: "locked"},
		{Number: "2", AnswerState: "draft", ValidationStatus: "pass"},
		{Number: "3", AnswerState: "draft"},
		{Number: "4", AnswerState: "draft", ValidationStatus: "needs_attention"},
		{Number: "5", ComeBack: true},
		{Number: "6"},
	}
	st := questionStrip("Requests", qs, func(q questionRow) string { return "#" + questionAnchor(q.Number) }, false, true)
	if st.Done != 2 || st.Total != 6 {
		t.Fatalf("done %d of %d", st.Done, st.Total)
	}
	if got, want := st.Summary(), "2 of 6 done; 1 in progress, 2 need attention, 1 not started"; got != want {
		t.Errorf("summary %q, want %q", got, want)
	}
	if st.Cells[3].Label != "Request 4: Needs attention" || st.Cells[0].Href != "#q-1" {
		t.Errorf("cell %+v", st.Cells[3])
	}
	late := questionStrip("Requests", qs, nil, true, false)
	if late.Cells[5].Status != stOverdue || late.Cells[0].Status != stDone {
		t.Errorf("overdue strip %+v", late.Cells)
	}
	if questionAnchor("3 to 5") != "q-3-to-5" {
		t.Errorf("anchor %q", questionAnchor("3 to 5"))
	}
	if (strip{}).Summary() != "No requests yet" {
		t.Error("empty strip summary")
	}
}

// Deadlines count days in the firm's time zone and say Overdue once past.
func TestDeadline(t *testing.T) {
	today := time.Date(2026, time.December, 19, 23, 30, 0, 0, time.FixedZone("CST", -6*3600))
	cases := map[string]struct {
		overdue bool
		note    string
	}{
		"2026-12-18": {true, "by 1 day"},
		"2026-12-10": {true, "by 9 days"},
		"2026-12-19": {false, "Due today"},
		"2026-12-20": {false, "Due tomorrow"},
		"2027-01-02": {false, "Due in 14 days"},
	}
	for date, want := range cases {
		d := newDeadline(date, today)
		if d.Overdue != want.overdue || d.Note != want.note {
			t.Errorf("%s: overdue %v %q, want %v %q", date, d.Overdue, d.Note, want.overdue, want.note)
		}
	}
	if newDeadline("", today).Set() {
		t.Error("an empty date is set")
	}
	if k, w := setTone("submitted", true); k != stOverdue || w != "Overdue" {
		t.Errorf("an overdue submitted set reads %s %s", k, w)
	}
	if k, _ := setTone("served", true); k != stDone {
		t.Errorf("a served set reads %s", k)
	}
}

var (
	emDash      = regexp.MustCompile("\u2014|\u2013| -- ")
	bannedWords = regexp.MustCompile(`(?i)\bact[u]ally\b|\bfunnel\b|\b(your|its|their|our|his|her) own\b`)
)

func checkCopy(t *testing.T, where, text string) {
	t.Helper()
	if emDash.MatchString(text) {
		t.Errorf("%s: a dash where a period, comma or semicolon goes: %q", where, text)
	}
	if m := bannedWords.FindString(text); m != "" {
		t.Errorf("%s: %q breaks the writing rules: %q", where, m, text)
	}
}

// The writing rules hold in every page template, stylesheet, script and the build
// slices doc, comments included.
func TestCopyRules(t *testing.T) {
	var files []string
	for _, g := range []string{"pages/*", "docs/build-slices.md", "ui.go", "routes_foundation.go"} {
		m, err := filepath.Glob(g)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			checkCopy(t, f+":"+strconv.Itoa(i+one), line)
		}
	}
}
