package discovery

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

var importSet = setRow{ID: "s1", Title: "First Interrogatories", Questions: []questionRow{
	{ID: "q1", Number: "1", ExactText: "State your full name.", ClientAnswer: "Avery Sample"},
	{ID: "q2", Number: "2", ExactText: "List every address where you lived since 2020.", ObjectionText: "This Interrogatory is overly broad.", ClientAnswer: "1 Test Way"},
	{ID: "q3", Number: "3", ExactText: "Name your employer.", ClientAnswer: "Example Co"},
	{ID: "q4", Number: "3 to 5", ExactText: "Describe the events.", ClientAnswer: "They happened."},
}}

func onFileClient(q questionRow) string { return q.ClientAnswer }

// A response in the usual layout: item headings, objections and ANSWER: labels, and an
// answer numbered outside the set.
func TestImportMatchesByNumberAndHighlights(t *testing.T) {
	doc := strings.Join([]string{
		"PETITIONER'S ANSWERS TO FIRST INTERROGATORIES",
		"INTERROGATORY NO. 1: State your full name.",
		"ANSWER: Avery Sample",
		"",
		"**INTERROGATORY NO. 2:** List every address where you lived since 2020.",
		"OBJECTION: Overly broad as to time.",
		"ANSWER: Subject to and without waiving the foregoing objection, Petitioner states:",
		"1 Test Way, Testville, MO",
		"22 Old Road, Testville, MO",
		"INTERROGATORIES NOS. 3 - 5: Describe the events.",
		"RESPONSE: They happened in May.",
		"INTERROGATORY NO. 9: State your favorite color.",
		"ANSWER: Blue.",
		"Respectfully submitted,",
		"Jordan Testwell",
	}, "\n")
	matches, extra := matchImport(importSet, doc, nil, onFileClient)
	by := map[string]importMatch{}
	for _, m := range matches {
		by[m.Number] = m
	}
	if m := by["1"]; m.Imported != "Avery Sample" || m.Differs {
		t.Errorf("1: %+v", m)
	}
	m2 := by["2"]
	if m2.Imported != "1 Test Way, Testville, MO\n22 Old Road, Testville, MO" || !m2.Differs {
		t.Fatalf("2: %+v", m2)
	}
	var added, removed string
	for _, p := range m2.Diff {
		switch p.Op {
		case "add":
			added += p.Text
		case "del":
			removed += p.Text
		}
	}
	if !strings.Contains(added, "Testville") || !strings.Contains(added, "Old Road") {
		t.Errorf("2's added words %q", added)
	}
	if strings.Contains(removed, "Test") {
		t.Errorf("2 removed words that stayed: %q", removed)
	}
	if m := by["3 to 5"]; m.Imported != "They happened in May." || !m.Differs {
		t.Errorf("3 to 5: %+v", m)
	}
	if _, ok := by["3"]; ok {
		t.Error("3 matched though the document only answers 3 to 5")
	}
	if strings.Join(extra.NotInDocument, ",") != "3" || strings.Join(extra.NotInSet, ",") != "9" {
		t.Errorf("extra %+v", extra)
	}

	// An inline subject-to clause strips only the introductory clause and keeps the answer.
	inlineDoc := strings.Join([]string{
		"INTERROGATORY NO. 1: State your full name.",
		"ANSWER: Subject to and without waiving the foregoing objection, Petitioner states: Avery Q. Sample.",
		"QUESTION 2:",
		"List every address where you lived since 2020.",
		"Subject to and without waiving the foregoing objection, Petitioner states: 99 Main St.",
		"Second line.",
	}, "\n")
	inlineMatches, _ := matchImport(importSet, inlineDoc, nil, onFileClient)
	inlineBy := map[string]importMatch{}
	for _, m := range inlineMatches {
		inlineBy[m.Number] = m
	}
	if got := inlineBy["1"].Imported; got != "Avery Q. Sample." {
		t.Errorf("inline marked subject-to = %q, want %q", got, "Avery Q. Sample.")
	}
	if got := inlineBy["2"].Imported; got != "99 Main St.\nSecond line." {
		t.Errorf("inline unmarked subject-to = %q, want %q", got, "99 Main St.\nSecond line.")
	}

	// OBJECTION: followed by an unlabelled subject-to clause ends objection mode.
	objDoc := strings.Join([]string{
		"INTERROGATORY NO. 1: State your full name.",
		"OBJECTION: Overly broad.",
		"Subject to and without waiving the foregoing objection, Petitioner states:",
		"Avery Sample.",
		"Information responsive to this interrogatory is withheld under a claim of privilege; see Exhibit 1, Privilege Log.",
	}, "\n")
	objMatches, _ := matchImport(importSet, objDoc, nil, onFileClient)
	if len(objMatches) != 1 || objMatches[0].Imported != "Avery Sample." {
		t.Errorf("unlabelled subject-to after OBJECTION: = %+v", objMatches)
	}
}

// Discovery's own export layout has no ANSWER: label: the answer is what follows the
// request text, the objection and the subject-to line, up to the privilege line.
func TestImportReadsDiscoveryExportLayout(t *testing.T) {
	doc := strings.Join([]string{
		"QUESTION 1:", "State your full name.", "Avery Q. Sample", "",
		"QUESTION 2:", "List every address where you lived", "since 2020.", "This Interrogatory is overly broad.",
		"Subject to and without waiving the foregoing objection, Petitioner states:", "1 Test Way",
		"Information responsive to this interrogatory is withheld under a claim of privilege; see Exhibit 1, Privilege Log.", "",
		"Respectfully submitted,",
	}, "\n")
	matches, _ := matchImport(importSet, doc, nil, onFileClient)
	if len(matches) != 2 {
		t.Fatalf("matches %+v", matches)
	}
	if matches[0].Imported != "Avery Q. Sample" || !matches[0].Differs {
		t.Errorf("1: %+v", matches[0])
	}
	if matches[1].Imported != "1 Test Way" || matches[1].Differs {
		t.Errorf("2: %+v", matches[1])
	}
}

// Bookmarked answers from a Discovery DOCX win over the text.
func TestImportBookmarksWin(t *testing.T) {
	matches, _ := matchImport(importSet, "QUESTION 1:\nState your full name.\nSomething else", map[string]string{"1": "From the bookmark"}, onFileClient)
	if len(matches) != 1 || matches[0].Imported != "From the bookmark" {
		t.Fatalf("%+v", matches)
	}
}

func TestNumberKey(t *testing.T) {
	for in, want := range map[string]string{"3 to 5": "3to5", "3 - 5": "3to5", "3-5": "3to5", "5A": "5a", " 12 ": "12", "3 through 5": "3to5"} {
		if got := numberKey(in); got != want {
			t.Errorf("numberKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDiffWords(t *testing.T) {
	got := diffWords("a b c", "a x c")
	want := []diffPart{{"same", "a "}, {"del", "b "}, {"add", "x "}, {"same", "c"}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if d := diffWords("", "new text"); len(d) != 1 || d[0].Op != "add" {
		t.Errorf("from nothing: %+v", d)
	}
	if d := diffWords("same words", "same words"); len(d) != 1 || d[0].Op != "same" {
		t.Errorf("no change: %+v", d)
	}
}

// The response page and the import preview draw into balanced markup with working
// references, one h1, and words that follow the writing rules.
func TestResponsePagesDraw(t *testing.T) {
	admin := viewer{UserID: "u1", Roles: []string{"staff"}, Token: "ctx-token"}
	m := &coreMatter{ID: "m1", Number: "2026-0001", Name: "Sample v. Placeholder"}
	s := &Server{}
	nav := s.nav(admin, "ctx-token", m.ID, "sets")
	at := time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC)
	copy := &workingCopy{ID: "c1", FileID: "f1", VersionNumber: 2, VersionAt: &at, LastReadAt: &at, ReadStatus: "read"}
	items := []responseRow{
		{responseItem: responseItem{QuestionID: "q1", Number: "1", ItemType: "interrogatory", Exact: "State your full name.", Answer: "Avery Sample", Source: "firm"}, SourceWord: "Firm answer",
			Result: readSaved, ResultWord: resultWords[readSaved], ResultNote: "Saved as a new firm answer, edited in the document."},
		{responseItem: responseItem{QuestionID: "q2", Number: "3 to 5", ItemType: "interrogatory", Exact: "Describe.", Objection: "Overly broad.", SubjectTo: "Subject to and without waiving the foregoing objection, Petitioner states:",
			Answer: noAnswerText, Source: "none", Withheld: "Information responsive to this interrogatory is withheld under a claim of privilege; see the privilege log."}, SourceWord: "No answer yet",
			Result: readUnread, ResultWord: resultWords[readUnread]},
	}
	views := map[string]responseView{
		"none": {SetID: "s1", Title: "First Interrogatories", Status: respNone, StatusWord: respWords[respNone], Items: items[:1], Files: []matterFile{{ID: "f9", Name: "Prior answers.docx", Added: "2026-11-01"}}},
		"copy": {SetID: "s1", Title: "First Interrogatories", Status: respCopy, StatusWord: respWords[respCopy], Copy: copy, Items: items, Unread: []string{"3 to 5"}, CanServe: true,
			Imports: []responseImport{{ID: "i1", SetID: "s1", FileName: "Prior answers.docx", Status: "preview", Matches: []importMatch{{Differs: true}}}}},
		"served": {SetID: "s1", Title: "First Interrogatories", Status: respServed, StatusWord: respWords[respServed], Served: true, HasSupplements: true, Copy: copy},
		"empty":  {SetID: "s1", Status: respNone, StatusWord: respWords[respNone]},
	}
	for key, rv := range views {
		primary, _ := responseNextAction(rv)
		rv.Actions = responseActions(rv, primary)
		rv.Steps = responseSteps(rv)
		rv.Back, rv.Ret = "/m/discovery/sets/s1?context=x", "/sets/s1/response"
		var actions []action
		if primary.Label != "" {
			actions = append(actions, primary)
		}
		pd := pageData{Title: "Response", Context: "ctx-token", CSRF: "csrf", Viewer: admin, Matter: m, Nav: nav,
			Head: pageHead{Title: "Response", Subtitle: "First Interrogatories", Nav: "sets", Actions: actions}, Data: rv}
		checkResponsePage(t, "response/"+key, pd)
	}
	ri := responseImport{ID: "i1", SetID: "s1", FileName: "Prior answers.docx", Status: "preview",
		Matches: []importMatch{{QuestionID: "q1", Number: "1", Imported: "Avery Q. Sample", OnFile: "Avery Sample", Differs: true, Diff: diffWords("Avery Sample", "Avery Q. Sample")},
			{QuestionID: "q2", Number: "2", Imported: "1 Test Way", OnFile: "1 Test Way"}},
		Extra: importExtra{NotInSet: []string{"9"}, NotInDocument: []string{"3"}}}
	for _, status := range []string{"preview", "loaded"} {
		ri.Status = status
		var rows []importRow
		for _, mt := range ri.Matches {
			mt.Loaded = status == "loaded" && mt.Differs
			rows = append(rows, importRow{importMatch: mt, Check: mt.Differs})
		}
		pd := pageData{Title: "Check the import", Context: "ctx-token", CSRF: "csrf", Viewer: admin, Matter: m, Nav: nav,
			Head: pageHead{Title: "Check the import", Nav: "sets"},
			Data: map[string]any{"SetID": "s1", "Import": ri, "Rows": rows, "Where": "firm answers", "Back": "/m/discovery/sets/s1/response?context=x", "Ret": "/sets/s1/response"}}
		checkResponsePage(t, "response-import/"+status, pd)
	}
}

func checkResponsePage(t *testing.T, key string, pd pageData) {
	t.Helper()
	page := drawPage(t, key, pd)
	checkMarkup(t, key, page)
	for _, m := range textRE.FindAllStringSubmatch(page, -1) {
		checkCopy(t, key, m[1])
	}
	for _, bad := range []string{"<no value>", " style="} {
		if strings.Contains(page, bad) {
			t.Errorf("%s: page has %q", key, bad)
		}
	}
}

// The response files follow the writing rules, comments included.
func TestResponseCopyRules(t *testing.T) {
	for _, f := range []string{"pages/response_page.html", "pages/response.css", "pages/response.js", "response.go", "response_docx.go",
		"response_import.go", "response_readback.go", "response_diff.go", "routes_response.go",
		"package/migrations/0011_response_working_copy.sql"} {
		checkFileCopy(t, f)
	}
}

func checkFileCopy(t *testing.T, f string) {
	t.Helper()
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(string(b), "\n") {
		checkCopy(t, f+":"+strconv.Itoa(i+one), line)
	}
}
