package discovery

import (
	"strings"
	"testing"
	"time"
)

// matterbarPages is each slice A page with data shaped like its handler's.
func matterbarPages(t *testing.T) map[string]pageData {
	t.Helper()
	today := time.Date(2026, time.December, 19, 9, 0, 0, 0, time.UTC)
	staff := viewer{UserID: "u2", Roles: []string{"staff"}, Token: "ctx-token"}
	m := &coreMatter{ID: "m1", Number: "2026-0001", Name: "Sample v. Placeholder"}
	qs := []questionRow{{Number: "1", AnswerState: "locked"}, {Number: "2", AnswerState: "draft"}, {Number: "3"}}
	s := &Server{}
	menu := s.barMenu(staff, "ctx-token", m.ID)
	late := barSet{ID: "s1", Title: "First interrogatories", Href: "/m/discovery/sets/s1?context=x", Status: stOverdue, Word: "Overdue",
		Due: newDeadline("2026-12-10", today), Strip: questionStrip("Requests", qs, nil, true, false), NeedsPick: true, DatesHref: "/m/discovery/sets/s1/deadlines?context=x"}
	open := barSet{ID: "s2", Title: "Requests for production", Href: "/m/discovery/sets/s2?context=x", Status: stProgress, Word: "With the client",
		Due: newDeadline("2027-01-04", today), Strip: questionStrip("Requests", qs, nil, false, false)}
	bar := infoBar{MatterID: m.ID, Sets: []barSet{late, open}, Next: &barNext{SetID: "s1", Title: late.Title, Href: late.Href, Due: late.Due},
		Flags: []string{"Client completed: review", "Firm reviewed: attorney review"}, Picks: []barSet{late}, Menu: menu, Open: "/m/discovery/matter?context=x"}
	files := []startFile{
		{ID: "f1", Name: "Served interrogatories.pdf", Added: "2026-12-18", AddedText: "Dec 18, 2026", Size: "24 KB", Discovery: true, Checked: true},
		{ID: "f2", Name: "Letter.docx", Added: "2026-12-01", AddedText: "Dec 1, 2026", Size: "9 KB",
			Sets: []startFileSet{{ID: "s9", Title: "Answers received", Direction: "answers_received", Href: "/m/discovery/sets/s9?context=x"}}},
	}
	head := pageHead{Title: "Start a set: Interrogatories", Subtitle: "2026-0001 Sample v. Placeholder", Nav: "sets"}
	nav := s.nav(staff, "ctx-token", m.ID, "sets")
	sides := []deadlinesPageSide{
		{Key: "firm", Title: "Firm deadline: response due", Due: newDeadline("2026-12-10", today), Calculated: "Dec 10, 2026", Value: "2026-12-10",
			LateWhen: "before", LateThreshold: "2026-12-05", LateHelp: "A firm deadline before the client deadline is a late override.",
			LateAck: "I acknowledge the firm deadline is before the client deadline."},
		{Key: "client", Title: "Client deadline: answers due to the firm", Due: newDeadline("2026-12-05", today), Calculated: "Dec 5, 2026",
			Overridden: true, ChangedBy: "Jordan Testwell", ChangedAt: "Dec 18, 2026 at 3:04 PM", Reason: "The client asked for a week.", Value: "2026-12-05",
			LateWhen: "after", LateThreshold: "2026-12-10", LateHelp: "A client deadline past the firm deadline is a late override.",
			LateAck: "I acknowledge the client deadline is past the firm deadline."},
	}
	opts := []deadlinesPageOption{
		{deadlineOption: deadlineOption{Basis: basisReceived, Label: "Received date (the day the document was uploaded)", Date: "2026-11-10", FirmDue: "2026-12-10", Client: "2026-12-05"},
			DateText: "Nov 10, 2026", FirmText: "Dec 10, 2026", ClientText: "Dec 5, 2026"},
		{deadlineOption: deadlineOption{Basis: basisServed, Label: "Certificate of service date", Date: "2026-11-06", FirmDue: "2026-12-09", Client: "2026-12-04", Current: true},
			DateText: "Nov 6, 2026", FirmText: "Dec 9, 2026", ClientText: "Dec 4, 2026"},
	}
	dl := map[string]any{"SetID": "s1", "NeedsPick": true, "Options": opts, "Method": "by mail", "Mail": true, "MailDays": 3, "ResponseDays": 30,
		"LeadDays": 5, "Sides": sides, "Return": "/sets/s1/deadlines", "Back": "/m/discovery/sets/s1?context=x",
		"BothDates": "Before you save: firm deadline Dec 10, 2026; client deadline Dec 5, 2026."}
	return map[string]pageData{
		"matterbar-bar":   {Title: "Discovery", Context: "ctx-token", Viewer: staff, Matter: m, Data: bar},
		"matterbar-bar/0": {Title: "Discovery", Context: "ctx-token", Viewer: staff, Matter: m, Data: infoBar{MatterID: m.ID, Menu: menu}},
		"matter/bar": {Title: "Discovery", Context: "ctx-token", Viewer: staff, Matter: m, Head: pageHead{Title: "Discovery", Nav: "sets"}, Nav: nav,
			Data: map[string]any{"MatterID": m.ID, "Sets": []setSummary{{ID: "s1", Title: late.Title, Status: stOverdue, Word: "Overdue", Due: late.Due, Strip: late.Strip}},
				"Flags": bar.Flags, "Bar": bar, "Start": action{Label: "Start a set from a document", Kind: "primary", Href: "/m/discovery/matter/start?context=x"}}},
		"start/picker": {Title: "Start", Context: "ctx-token", CSRF: "csrf", Viewer: staff, Matter: m, Head: head, Nav: nav,
			Data: map[string]any{"MatterID": m.ID, "Files": files, "Listed": true, "Types": typeChoices("interrogatories"), "Return": "/matter?matter_id=m1", "Back": "/m/discovery/matter"}},
		"start/file": {Title: "Start", Context: "ctx-token", CSRF: "csrf", Viewer: staff, Matter: m, Head: head, Nav: nav,
			Data: map[string]any{"MatterID": m.ID, "Files": files, "Listed": true, "Picked": &files[1], "Types": typeChoices(""), "Return": "/matter?matter_id=m1", "Back": "/m/discovery/matter"}},
		"matterbar-deadlines": {Title: "Deadlines", Context: "ctx-token", CSRF: "csrf", Viewer: staff, Matter: m,
			Head: pageHead{Title: "Deadlines: First interrogatories", Nav: "sets"}, Nav: nav, Data: dl},
		"matterbar-deadlines/0": {Title: "Deadlines", Context: "ctx-token", CSRF: "csrf", Viewer: staff, Matter: m,
			Head: pageHead{Title: "Deadlines: First interrogatories", Nav: "sets"}, Nav: nav,
			Data: map[string]any{"SetID": "s1", "Options": []deadlinesPageOption(nil), "ResponseDays": 30, "LeadDays": 5, "Sides": sides[:1], "Return": "/sets/s1/deadlines", "Back": "x"}},
	}
}

// Every slice A page draws into balanced markup with one h1, working references and the
// writing rules kept.
func TestMatterbarPagesDraw(t *testing.T) {
	for key, data := range matterbarPages(t) {
		page := drawPage(t, key, data)
		checkMarkup(t, key, page)
		for _, m := range textRE.FindAllStringSubmatch(page, -1) {
			checkCopy(t, key, m[1])
		}
		if strings.Contains(page, "<no value>") {
			t.Errorf("%s: a template printed <no value>", key)
		}
		if strings.Contains(page, " style=") || strings.Contains(page, "<script>") {
			t.Errorf("%s: inline style or script; the page CSP refuses them", key)
		}
	}
}

// C02: the deadlines page shows both dates before saving, and offers the
// acknowledgement and reason a late override needs, on each side's change form.
func TestDeadlinesPageLateOverrideFields(t *testing.T) {
	sp := matterbarPages(t)
	page := drawPage(t, "matterbar-deadlines", sp["matterbar-deadlines"])
	for _, want := range []string{
		"Before you save: firm deadline Dec 10, 2026; client deadline Dec 5, 2026.",
		`data-late-when="before" data-late-threshold="2026-12-05"`,
		`data-late-when="after" data-late-threshold="2026-12-10"`,
		`name="acknowledge"`, `name="reason"`,
		"A client deadline past the firm deadline is a late override.",
		"A firm deadline before the client deadline is a late override.",
		"I acknowledge the client deadline is past the firm deadline.",
		"Reason: The client asked for a week.",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the deadlines page lacks %q", want)
		}
	}
	// The panel without the date card still draws (the firm side only, no BothDates).
	one := drawPage(t, "matterbar-deadlines/0", sp["matterbar-deadlines/0"])
	if !strings.Contains(one, `data-late-when="before"`) || strings.Contains(one, "Before you save:") {
		t.Error("the firm-only panel lost its late fields or grew a dates line from nowhere")
	}
}

// MOD-DSC-22 on the page: each open set shows its progress, the next deadline reads
// Overdue in red when past, the flags show, and the ROGs / RFP menu lists every type and
// Open discovery.
func TestInfoBarDraws(t *testing.T) {
	// Draw the bar as it is before slice K2's /checklists page is registered.
	saved := routeGroups
	defer func() { routeGroups = saved }()
	routeGroups = nil
	for _, g := range saved {
		if g.Name != "checklists" {
			routeGroups = append(routeGroups, g)
		}
	}
	sp := matterbarPages(t)
	routeGroups = saved
	page := drawPage(t, "matterbar-bar", sp["matterbar-bar"])
	for _, want := range []string{
		`<progress max="3" value="1"`, "1 of 3",
		`class="due due-overdue"`, "<strong>Overdue</strong> by 9 days",
		"Client completed: review", "Firm reviewed: attorney review",
		`<details class="matterbar-menu"`, "<summary class=\"btn btn-primary btn-small\">ROGs / RFP</summary>",
		">Interrogatories<", ">Requests for production<", ">Requests for admission<", ">Mixed<", ">Answers received<", ">Open discovery<",
		"type=interrogatories", "Pick the service date",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the info bar lacks %q", want)
		}
	}
	if strings.Contains(page, "Firm checklists") {
		t.Error("Firm checklists shows before its page is registered")
	}
	empty := drawPage(t, "matterbar-bar/0", sp["matterbar-bar/0"])
	if !strings.Contains(empty, "No open sets") || !strings.Contains(empty, "ROGs / RFP") {
		t.Error("an empty info bar should say so and still offer the menu")
	}
	// The menu shows Firm checklists once slice K2 registers /checklists.
	if _, ok := (&Server{}).pageRoute("/checklists"); !ok {
		t.Fatal("slice K2 should register /checklists")
	}
	menu := (&Server{}).barMenu(viewer{Roles: []string{"staff"}}, "x", "m1")
	if menu[len(menu)-2].Label != "Firm checklists" || !strings.Contains(menu[len(menu)-2].Href, "/checklists?") || !strings.Contains(menu[len(menu)-2].Href, "matter_id=m1") {
		t.Errorf("menu with checklists: %+v", menu)
	}
}

// The picker draws discovery-tagged files with a tag, sizes and dates, and no typed id;
// a file sent from the Documents view shows alone with the type choice.
func TestStartPageDraws(t *testing.T) {
	sp := matterbarPages(t)
	picker := drawPage(t, "start/picker", sp["start/picker"])
	for _, want := range []string{"Served interrogatories.pdf", "matterbar-tag", "24 KB", "Dec 18, 2026", `name="type" value="interrogatories" checked`, "Already started: Answers received"} {
		if !strings.Contains(picker, want) {
			t.Errorf("the picker lacks %q", want)
		}
	}
	if strings.Contains(picker, `id="file-id"`) {
		t.Error("the picker asks for a typed id")
	}
	one := drawPage(t, "start/file", sp["start/file"])
	if !strings.Contains(one, `<input type="hidden" name="file_id" value="f2">`) || strings.Contains(one, `type="radio" name="file_id"`) {
		t.Error("a file from the Documents view should show alone")
	}
	if !strings.Contains(one, `name="type" value="answers_received"`) {
		t.Error("the type choice is missing")
	}
}
