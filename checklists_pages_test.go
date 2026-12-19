package discovery

import (
	"strings"
	"testing"
	"time"
)

// checklistPages is every slice K2 page with data shaped like its handler's.
func checklistPages(t *testing.T) map[string]pageData {
	t.Helper()
	admin := viewer{UserID: "u1", Roles: []string{"admin"}, Token: "ctx-token"}
	staff := viewer{UserID: "u2", Roles: []string{"staff"}, Token: "ctx-token"}
	s := &Server{}
	m := &coreMatter{ID: "m1", Number: "2026-0001", Name: "Sample v. Placeholder", Court: "Circuit Court"}
	setupNav := s.nav(admin, "ctx-token", "", "setup")
	matterNav := s.nav(staff, "ctx-token", m.ID, "sets")
	saved := checklistRow{ID: "c1", Title: "Dissolution documents", SourceKind: "ts", SourceName: "dissolution.ts", State: "saved",
		Items: []checklistItem{{Text: "Tax returns for 2023 to 2025", Plain: "Your last three tax returns"}, {Text: "Bank statements:\nevery account"}}}
	draft := saved
	draft.ID, draft.State, draft.ReplacesID, draft.SourceName = "c2", "draft", "c1", "new.txt"
	today := time.Date(2026, time.December, 19, 9, 0, 0, 0, time.UTC)
	rows := []setSummary{{ID: "s1", Title: "Dissolution documents", Status: stNone, Word: "Ready to send", Due: newDeadline("", today),
		Strip: questionStrip("Requests", []questionRow{{Number: "1"}, {Number: "2"}}, nil, false, false)}}
	rules := []ruleView{{Number: "33.01", Heading: "Interrogatories", Text: "Answer within thirty days.", Topics: []string{"Discovery", "Deadlines"}, Anchor: "rule-33-01"}}
	other := []ruleView{{Number: "50", Heading: "Courtroom decorum", Text: "Phones are silenced.", Topics: []string{"Other"}, Anchor: "rule-50"}}
	panel := localRulesPanel{MatterID: m.ID, Court: "Circuit Court", County: "Testcounty", Place: "Circuit Court, Testcounty", Found: true,
		Note: localRulesNote, Related: rules, Other: other, Total: 2, Shown: 2}.forPage("/checklists", "ctx-token", false)
	searched := panel
	searched.Query, searched.Shown, searched.Other = "thirty", 1, nil
	missing := localRulesPanel{MatterID: m.ID, Court: "Circuit Court", Place: "Circuit Court", Note: localRulesNote}.forPage("/sets/s1/local-rules", "ctx-token", true)
	noCourt := localRulesPanel{MatterID: m.ID, NoCourt: true, Note: localRulesNote}
	waiting := localRulesPanel{MatterID: m.ID, Court: "Circuit Court", Place: "Circuit Court", Found: true, Status: "waiting",
		Message: "Doc Tender has not made the Markdown copy of this file yet.", Note: localRulesNote}.forPage("/checklists", "ctx-token", false)
	court := ruleCourt{ID: "r1", Court: "Circuit Court", CountyName: "Testcounty", SourceName: "rules.pdf", Status: "parsed", ParsedBy: "ai", RuleCount: 2}
	head := func(title, nav string) pageHead { return pageHead{Title: title, Subtitle: "Setup", Nav: nav} }
	matterData := func(list []checklistRow, sets []setSummary, p localRulesPanel, isAdmin bool) map[string]any {
		return map[string]any{"MatterID": m.ID, "Checklists": list, "Sets": sets, "Rules": p, "Admin": isAdmin, "Back": "/m/discovery/matter"}
	}
	return map[string]pageData{
		"checklists-admin": {Title: "Firm checklists", Context: "ctx-token", CSRF: "csrf", Viewer: admin, Head: head("Firm checklists", "setup"), Nav: setupNav,
			Data: map[string]any{"Saved": []checklistRow{saved}, "Drafts": []checklistRow{draft}, "Admin": true}},
		"checklists-admin/0": {Title: "Firm checklists", Context: "ctx-token", Viewer: staff, Head: head("Firm checklists", "setup"), Nav: matterNav,
			Data: map[string]any{"Saved": []checklistRow(nil), "Drafts": []checklistRow(nil), "Admin": false}},
		"checklists-item": {Title: "Dissolution documents", Context: "ctx-token", CSRF: "csrf", Viewer: admin, Head: head("Dissolution documents", "setup"), Nav: setupNav,
			Data: map[string]any{"C": saved, "Replaces": checklistRow{}, "Admin": true, "Back": "/m/discovery/admin/checklists"}},
		"checklists-item/draft": {Title: "Preview", Context: "ctx-token", CSRF: "csrf", Viewer: admin, Head: head("Dissolution documents", "setup"), Nav: setupNav,
			Data: map[string]any{"C": draft, "Replaces": saved, "Admin": true, "Back": "/m/discovery/admin/checklists"}},
		"checklists-item/staff": {Title: "Dissolution documents", Context: "ctx-token", Viewer: staff, Head: head("Dissolution documents", "setup"), Nav: matterNav,
			Data: map[string]any{"C": saved, "Replaces": checklistRow{}, "Admin": false, "Back": "/m/discovery/admin/checklists"}},
		"checklists-matter": {Title: "Firm checklists", Context: "ctx-token", CSRF: "csrf", Viewer: staff, Matter: m, Head: head("Firm checklists", "sets"), Nav: matterNav,
			Data: matterData([]checklistRow{saved}, rows, panel, false)},
		"checklists-matter/search": {Title: "Firm checklists", Context: "ctx-token", CSRF: "csrf", Viewer: staff, Matter: m, Head: head("Firm checklists", "sets"), Nav: matterNav,
			Data: matterData([]checklistRow{saved}, nil, searched, false)},
		"checklists-matter/0": {Title: "Firm checklists", Context: "ctx-token", Viewer: admin, Matter: m, Head: head("Firm checklists", "sets"), Nav: matterNav,
			Data: matterData(nil, nil, noCourt, true)},
		"checklists-matter/staff0": {Title: "Firm checklists", Context: "ctx-token", Viewer: staff, Matter: m, Head: head("Firm checklists", "sets"), Nav: matterNav,
			Data: matterData(nil, nil, waiting, false)},
		"checklists-rules-admin": {Title: "Local rules", Context: "ctx-token", CSRF: "csrf", Viewer: admin, Head: head("Local rules", "setup"), Nav: setupNav,
			Data: map[string]any{"Courts": []ruleCourt{court, {ID: "r2", Court: "Probate Court", Status: "waiting", SourceName: "probate.docx"}},
				"Counties": []countyOption{{ID: "k1", Name: "Testcounty"}}, "CountiesRead": true, "Admin": true}},
		"checklists-rules-admin/0": {Title: "Local rules", Context: "ctx-token", CSRF: "csrf", Viewer: admin, Head: head("Local rules", "setup"), Nav: setupNav,
			Data: map[string]any{"Courts": []ruleCourt(nil), "Counties": []countyOption(nil), "CountiesRead": false, "Admin": true}},
		"checklists-rules-court": {Title: "Circuit Court, Testcounty", Context: "ctx-token", CSRF: "csrf", Viewer: admin, Head: head("Circuit Court, Testcounty", "setup"), Nav: setupNav,
			Data: map[string]any{"Court": court, "Rules": append(rules, other...), "Admin": true, "Note": localRulesNote, "Back": "/m/discovery/admin/local-rules"}},
		"checklists-rules-court/0": {Title: "Probate Court", Context: "ctx-token", Viewer: staff, Head: head("Probate Court", "setup"), Nav: matterNav,
			Data: map[string]any{"Court": ruleCourt{ID: "r2", Court: "Probate Court", Status: "failed", Message: "No numbered rules were found in this file."},
				"Rules": []ruleView(nil), "Admin": false, "Note": localRulesNote, "Back": "/m/discovery/admin/local-rules"}},
		"checklists-set-rules": {Title: "Local rules", Context: "ctx-token", Viewer: staff, Matter: m, Head: head("Local rules", "sets"), Nav: matterNav,
			Data: map[string]any{"Rules": missing, "Back": "/m/discovery/sets/s1"}},
	}
}

// Every slice K2 page draws into balanced markup with working references, one h1, no
// inline style, and words that follow the writing rules.
func TestChecklistPagesDraw(t *testing.T) {
	for key, data := range checklistPages(t) {
		page := drawPage(t, key, data)
		checkMarkup(t, key, page)
		for _, m := range textRE.FindAllStringSubmatch(page, -one) {
			checkCopy(t, key, m[one])
		}
		if strings.Contains(page, "<no value>") || strings.Contains(page, " style=") {
			t.Errorf("%s: <no value> or an inline style", key)
		}
	}
	sp := checklistPages(t)
	if page := drawPage(t, "checklists-admin/0", sp["checklists-admin/0"]); strings.Contains(page, `action="/m/discovery/api/checklists"`) {
		t.Error("staff see the add form; adding a checklist is an admin change")
	}
	page := drawPage(t, "checklists-matter", sp["checklists-matter"])
	for _, want := range []string{"Put on this matter", `action="/m/discovery/api/checklists/c1/apply"`, `name="matter_id" value="m1"`,
		localRulesNote, "About discovery, deadlines and motions", "Other rules", `name="rules_q"`, `action="/m/discovery/checklists"`} {
		if !strings.Contains(page, want) {
			t.Errorf("matter page lacks %q", want)
		}
	}
	if strings.Index(page, "Rule 33.01") > strings.Index(page, "Rule 50") {
		t.Error("discovery rules don't come first")
	}
	draft := drawPage(t, "checklists-item/draft", sp["checklists-item/draft"])
	for _, want := range []string{"Save the checklist", "Discard the preview", "Saving replaces the items of Dissolution documents"} {
		if !strings.Contains(draft, want) {
			t.Errorf("draft preview lacks %q", want)
		}
	}
	missing := drawPage(t, "checklists-set-rules", sp["checklists-set-rules"])
	if !strings.Contains(missing, "No local rules are loaded for Circuit Court") || !strings.Contains(missing, "Add local rules") {
		t.Error("the set rules page doesn't say how to add rules")
	}
}

// Set types and request types read in words, the checklist type included.
func TestChecklistTypeWords(t *testing.T) {
	if typeWord("checklist") != "Checklist" || itemTypeWord("checklist_item") != "Checklist item" {
		t.Errorf("%q %q", typeWord("checklist"), itemTypeWord("checklist_item"))
	}
}
