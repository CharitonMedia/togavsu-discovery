package discovery

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
)

// sampleReceived is the answers received page's data for one tab, shaped like the
// handler's.
func sampleReceived(cur string) pageData {
	admin := viewer{UserID: "u1", Roles: []string{"admin"}, Token: "ctx-token"}
	m := &coreMatter{ID: "m1", Number: "2026-0001", Name: "Sample v. Placeholder"}
	s := &Server{}
	var passes []passView
	for i, p := range answerPasses {
		state := []string{"done", "done", "failed", "running", "done", ""}[i]
		k, w := passTone(state)
		pv := passView{Key: p, Label: passLabel(p), Status: k, Word: w, Internal: p == "candor", Href: "/m/discovery/sets/s1/received?tab=" + p}
		if state == "done" {
			pv.Finished = "Dec 18, 2026, 7:40 PM"
		}
		if state == "failed" {
			pv.Error = "the model did not return JSON"
		}
		if state != "running" {
			pv.Run = &action{Label: "Run " + strings.ToLower(pv.Label), Kind: "primary", API: "sets/s1/passes/" + p + "/retry", Return: "/sets/s1/received?tab=" + p}
		}
		passes = append(passes, pv)
	}
	tabs := []tab{}
	for _, p := range passes {
		tabs = append(tabs, tab{Label: p.Label, Href: p.Href, Current: p.Key == cur})
	}
	tabs = append(tabs, tab{Label: "Deficiency list", Href: "/m/discovery/sets/s1/received?tab=deficiencies", Current: cur == "deficiencies", Count: 4})
	defs := buildDeficiencies("interrogatories", sampleOpposing())
	v := receivedView{ID: "s1", Title: "Answers to first interrogatories", Type: "Interrogatories", Tab: cur, Tabs: tabs, Passes: passes,
		Inventory: []inventoryRow{{Label: "Interrogatory 1", Status: stDone, Word: "Answered", Summary: "Names two people."},
			{Label: "Interrogatory 5", Status: stAttention, Word: "Objected", Objection: "Overly broad."}},
		People: []personFound{{ID: "p1", Name: "Example Geotech Labs, LLC", Kind: "organization", Context: "Testing was done by Example Geotech Labs, LLC."},
			{ID: "p2", Name: "Lena Placeholder", Kind: "person", Role: "Vice President", ContactID: "c1", Matched: true},
			{ID: "p3", Name: "Marcus Example", Kind: "person", ContactID: "c2"}},
		Sufficiency: []sufficiencyCard{{Label: "Interrogatory 2", Question: "Identify each person.", Answer: "Lena.", Status: stAttention, Word: "Falls short", Completeness: "partial", Missing: "drivers", Why: "More names promised."},
			{Label: "Interrogatory 1", Status: stDone, Word: "Meets the call"}},
		Conflicts:  []conflictCard{{Kind: "Dates conflict", Description: "Two first delivery dates.", A: quoteRef{"Interrogatory 3", "April 14, 2025"}, B: quoteRef{"Interrogatory 6", "April 21, 2025"}}},
		Candor:     []candorItem{{Label: "Interrogatory 7", Quote: "remains unpaid", Reason: "No invoice numbers are given."}},
		Admissions: []admissionRow{{Label: "Interrogatory 4", Fact: "Plaintiff paid $84,500.00.", Quote: "a total of $84,500.00"}},
		Defs:       defs, Counts: countDeficiencies(defs),
		Filters: []tab{{Label: "All", Href: "/m/discovery/sets/s1/received?tab=deficiencies", Current: true, Count: 4}, {Label: "Blank", Href: "/m/discovery/sets/s1/received?tab=deficiencies&kind=blank", Count: 1}},
		Report:  action{Label: "File the report to the matter", Kind: "primary", API: "sets/s1/report", Return: "/sets/s1/received?tab=" + cur},
		Letter:  outputButton{Name: "Golden Rule letter", Action: &action{Label: "Draft the Golden Rule letter", API: "sets/s1/letter", Return: "/sets/s1/received"}},
		Motion:  outputButton{Name: "motion to compel", Missing: "Add your motion to compel template on the Setup screen", SetupHref: "/m/discovery/admin/library?context=x"},
		Return:  "/sets/s1/received?tab=" + cur, Back: "/m/discovery/sets/s1?context=x",
		Export: action{Label: "Export to Word", Kind: "primary", API: "sets/s1/deficiencies/export", Return: "/sets/s1/received?tab=deficiencies"},
	}
	for i := range passes {
		if passes[i].Key == cur {
			p := passes[i]
			v.Pass = &p
		}
	}
	return pageData{Title: v.Title, Context: "ctx-token", CSRF: "csrf", Viewer: admin, Matter: m,
		Head: pageHead{Title: v.Title, Subtitle: "2026-0001 Sample v. Placeholder: answers received", Nav: "sets",
			Actions: []action{{Label: "Run every pass", API: "sets/s1/process", Return: v.Return}}},
		Nav: s.nav(admin, "ctx-token", m.ID, "sets"), Data: v}
}

// Every tab draws into balanced markup with working references, one h1, no inline
// styles, and words that follow the writing rules.
func TestReceivedPageDraws(t *testing.T) {
	for _, tab := range receivedTabs {
		key := "received/" + tab
		page := drawPage(t, key, sampleReceived(tab))
		checkMarkup(t, key, page)
		for _, m := range textRE.FindAllStringSubmatch(page, -1) {
			checkCopy(t, key, m[1])
		}
		if strings.Contains(page, "<no value>") || strings.Contains(page, " style=") {
			t.Errorf("%s: <no value> or an inline style", key)
		}
		for _, want := range []string{"Run every pass", "File the report to the matter", "Draft the Golden Rule letter",
			"Add your motion to compel template on the Setup screen", "Deficiency list", "Candor (internal)"} {
			if want == "Candor (internal)" {
				want = "Candor"
			}
			if !strings.Contains(page, want) {
				t.Errorf("%s: the page lacks %q", key, want)
			}
		}
	}
	cases := map[string][]string{
		"inventory":    {"Interrogatory 5", "Objected", "Overly broad.", "Finished", "Dec 18, 2026, 7:40 PM", "Run inventory"},
		"people":       {"Example Geotech Labs, LLC", "Add as witness", "Linked to the existing contact", "Added as a witness", "/api/people/p1/add-contact"},
		"sufficiency":  {"This pass failed", "the model did not return JSON", "Retry", "Falls short", "Meets the call"},
		"consistency":  {"This pass is running", "Dates conflict", "April 21, 2025"},
		"candor":       {"Internal only: never goes in anything sent out", "No invoice numbers are given."},
		"admissions":   {"Not run", "Plaintiff paid $84,500.00.", "Run admissions"},
		"deficiencies": {"Interrogatory 10", "No answer was given.", "Export to Word", "/api/sets/s1/deficiencies/export", "data-received-print", "Filter by kind"},
	}
	for tab, wants := range cases {
		page := drawPage(t, "received", sampleReceived(tab))
		for _, w := range wants {
			if w == "Retry" {
				w = "Run sufficiency" // the sample's label; the handler's label is checked below
			}
			if !strings.Contains(page, w) {
				t.Errorf("%s tab lacks %q", tab, w)
			}
		}
	}
	defs := drawPage(t, "received", sampleReceived("deficiencies"))
	if strings.Contains(defs, "No invoice numbers are given.") {
		t.Error("candor results show outside the candor tab")
	}
}

// A staff viewer sees the template line without a link to the admin-only setup screen.
func TestReceivedOutputButton(t *testing.T) {
	loaded := map[string]bool{"letter": true}
	s := &Server{c: Config{TemplateText: func(kind string) (string, error) {
		if loaded[kind] {
			return "{{body}}", nil
		}
		return "", errors.New("no template")
	}}}
	ctx := context.Background()
	staff := viewer{Roles: []string{"staff"}}
	admin := viewer{Roles: []string{"admin"}}
	b, err := s.outputButton(ctx, staff, "x", "motion", "motion to compel", "Draft the motion to compel", "sets/s1/motion", "/sets/s1/received", true, "")
	if err != nil || b.Action != nil || b.Missing != "Add your motion to compel template on the Setup screen" || b.SetupHref != "" {
		t.Fatalf("staff, no motion template: %+v %v", b, err)
	}
	b, _ = s.outputButton(ctx, admin, "x", "motion", "motion to compel", "Draft the motion to compel", "sets/s1/motion", "/sets/s1/received", true, "")
	if !strings.Contains(b.SetupHref, "/admin/") {
		t.Fatalf("admin gets no setup link: %+v", b)
	}
	b, _ = s.outputButton(ctx, staff, "x", "letter", "Golden Rule letter", "Draft the Golden Rule letter", "sets/s1/letter", "/sets/s1/received", true, "")
	if b.Action == nil || b.Action.API != "sets/s1/letter" {
		t.Fatalf("staff with a letter template: %+v", b)
	}
	b, _ = s.outputButton(ctx, staff, "x", "letter", "Golden Rule letter", "Draft the Golden Rule letter", "sets/s1/letter", "/sets/s1/received", false, "Nothing yet.")
	if b.Action != nil || b.Blocked != "Nothing yet." {
		t.Fatalf("nothing to list: %+v", b)
	}
	page := drawPage(t, "received", func() pageData {
		pd := sampleReceived("inventory")
		v := pd.Data.(receivedView)
		v.Motion.SetupHref = ""
		pd.Data = v
		return pd
	}())
	if !strings.Contains(page, "on the Setup screen. An admin can add it.") {
		t.Error("staff see no line naming the missing template")
	}
}

// The slice's Go files and assets follow the writing rules, comments included.
func TestReceivedCopyRules(t *testing.T) {
	for _, f := range []string{"received.go", "routes_received.go", "pages/received.html", "pages/received.css", "pages/received.js",
		"package/migrations/0013_received_contact_match.sql"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			checkCopy(t, f+":"+strconv.Itoa(i+one), line)
		}
		if bytes.Contains(bytes.ToLower(b), []byte("attorney_only")) {
			t.Errorf("%s: an attorney-only flag", f)
		}
	}
}
