package discovery

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// productionSamplePages is each production screen with data shaped like its handler's,
// one sample with content and one empty, so each draws in the tests.
func productionSamplePages(t *testing.T) map[string]pageData {
	t.Helper()
	admin := viewer{UserID: "u1", Roles: []string{"admin"}, Token: "ctx-token"}
	m := &coreMatter{ID: "m1", Number: "2026-0001", Name: "Sample v. Placeholder"}
	s := &Server{}
	links := productionLinks("ctx-token", m.ID)
	head := func(title, nav string, actions ...action) pageHead {
		return pageHead{Title: title, Subtitle: "2026-0001 Sample v. Placeholder", Nav: nav, Actions: actions}
	}
	files := []producedFile{
		{FileID: "f1", Name: "Bank statement March 2026.pdf", Source: srcClientUpload, UploadedAt: "2026-12-18T15:04:00Z", Uploaded: "Dec 18, 2026, 9:04 AM",
			Producibility: "discoverable", ExhibitNumber: "3", ExhibitID: "a3", ProductionID: "p1", ProductionName: "First production", Bates: "PROD0001 to PROD0004"},
		{FileID: "f2", Name: "Counsel letter.pdf", Source: srcFirmAttached, Producibility: "unreviewed", RecommendationID: "r1", Recommended: "privileged", RedactedFileID: "f2r"},
		{FileID: "f3", Name: "Memo.pdf", Source: srcClientSupplement, Producibility: "privileged", ExhibitCleared: true},
	}
	reqs := []producedRequest{
		{QuestionID: "q1", Number: "1", ItemType: "request_for_production", Text: "Send your bank statements.", Files: files},
		{QuestionID: "q2", Number: "5a", ItemType: "request_for_production", Text: "Send the lease.", Files: []producedFile{}},
	}
	choices := []fileChoice{{ID: "f9", Name: "Lease.pdf", Added: "2026-12-01"}}
	produced := func(mayMark, redact bool, reqs []producedRequest) map[string]any {
		return map[string]any{"SetID": "s1", "SetTitle": "First requests for production", "MatterID": m.ID, "Requests": reqs, "Total": len(files),
			"MayMark": mayMark, "Redact": redact, "RedactText": redactUnavailableText, "Files": choices, "Return": "/sets/s1/produced",
			"Marked": "/sets/s1/produced?message=Marks+saved.", "Recommended": "/sets/s1/produced?message=Recommendations+sent.",
			"Assigned": "/sets/s1/produced", "Redacted": "/sets/s1/produced", "Attached": "/sets/s1/produced", "Removed": "/sets/s1/produced",
			"SetLink": "/m/discovery/sets/s1?context=ctx-token", "Links": links}
	}
	prods := []productionView{
		{ID: "p1", Name: "First production", Prefix: "PROD", Status: "active", Range: "PROD0001 to PROD0006", First: 1, Last: 6,
			Items: []productionItemView{{FileID: "f1", Name: "Bank statement March 2026.pdf", Bates: "PROD0001 to PROD0004"}, {FileID: "f4", Name: "Photo.pdf", Bates: "PROD0005 to PROD0006", RedactedFileID: "f4r"}}},
		{ID: "p2", Name: "Second production", Prefix: "PROD", Status: "active", ServedAt: "2026-12-18T15:04:00Z", Served: "Dec 18, 2026, 9:04 AM", Items: []productionItemView{}},
		{ID: "p3", Name: "Broken production", Prefix: "PROD", Status: "failed", Items: []productionItemView{}},
	}
	productions := func(fs []producedFile, ps []productionView, show string) map[string]any {
		return map[string]any{"MatterID": m.ID, "Files": fs, "Show": show, "Query": "", "Tabs": []tab{{Label: "Not produced yet", Href: "#", Current: show == showUnproduced}, {Label: "All discoverable", Href: "#", Current: show == showAll}},
			"Redact": len(fs) > zero, "RedactText": redactUnavailableText, "Redacted": "/productions?matter_id=m1",
			"Prefix": "PROD", "Next": 7, "NextBates": "PROD0007", "Productions": ps, "Sets": []setListItem{{ID: "s1", Title: "First requests for production"}},
			"Return": "/productions?matter_id=m1", "Created": "/productions?matter_id=m1", "ServedMsg": "/productions?matter_id=m1",
			"Panel": []panelSection{{Heading: "Privilege log, Exhibit D", Text: "Counsel email (attorney-client)\n"}}, "Links": links, "Context": "ctx-token"}
	}
	exhibits := []exhibitView{
		{ID: "a1", FileID: "f1", Name: "Bank statement March 2026.pdf", Number: "1", Assigned: "Dec 18, 2026, 9:04 AM", StampedFileID: "f1s"},
		{ID: "a2", FileID: "f5", Name: "Old photo.pdf", Number: "2", Assigned: "Dec 18, 2026, 9:05 AM", Cleared: "Dec 18, 2026, 9:06 AM"},
	}
	exhibitData := func(known bool, ex []exhibitView, ch []fileChoice) map[string]any {
		return map[string]any{"MatterID": m.ID, "Exhibits": ex, "Known": known, "Next": "3", "SideWord": "Numbers (1, 2, 3), because the client is the petitioner or plaintiff.",
			"LogNumber": "D", "Choices": ch, "Return": "/exhibits?matter_id=m1", "Assigned": "/exhibits?matter_id=m1", "Cleared": "/exhibits?matter_id=m1", "Stamped": "/exhibits?matter_id=m1", "Links": links}
	}
	entries := []privilegeEntryView{
		{ID: "e1", Number: "D", Kind: "request", Source: "Request 4, First interrogatories", Description: "Notes of a call with counsel", Basis: "attorney-client"},
		{ID: "e2", Number: "D", Kind: "file", Source: "File: Memo.pdf", Description: "Memo.pdf", Basis: "work product", Date: "2026-11-02", Authors: "Jordan Testwell", Recipients: "Avery Sample"},
		{ID: "e3", Number: "", Kind: "entry", Source: "Added to the log", Description: "Counsel email"},
	}
	export := action{Label: "Export the log", API: "matters/m1/privilege-log/export", Return: "/privilege-log?matter_id=m1"}
	privilege := func(num string, known bool, es []privilegeEntryView) map[string]any {
		return map[string]any{"MatterID": m.ID, "Entries": es, "LogNumber": num, "Known": known, "Files": choices, "Added": "/privilege-log?matter_id=m1", "Links": links}
	}
	pd := func(name, nav string, data any, actions ...action) pageData {
		return pageData{Title: name, Context: "ctx-token", CSRF: "csrf", Viewer: admin, Matter: m, Head: head(name, nav, actions...), Nav: s.nav(admin, "ctx-token", m.ID, nav), Data: data}
	}
	return map[string]pageData{
		"production-produced":            pd("Produced list", "productions", produced(true, true, reqs)),
		"production-produced/recommend":  pd("Produced list", "productions", produced(false, false, reqs)),
		"production-produced/0":          pd("Produced list", "productions", produced(true, false, nil)),
		"production-productions":         pd("Productions", "productions", productions(files[:1], prods, showUnproduced)),
		"production-productions/0":       pd("Productions", "productions", productions(nil, nil, showUnproduced)),
		"production-productions/all":     pd("Productions", "productions", productions(nil, nil, showAll)),
		"production-exhibits":            pd("Exhibits", "exhibits", exhibitData(true, exhibits, choices)),
		"production-exhibits/unknown":    pd("Exhibits", "exhibits", exhibitData(false, nil, choices)),
		"production-exhibits/allnumbers": pd("Exhibits", "exhibits", exhibitData(true, exhibits, nil)),
		"production-privilege":           pd("Privilege log", "privilege", privilege("D", true, entries), export),
		"production-privilege/new":       pd("Privilege log", "privilege", privilege("", true, nil), export),
		"production-privilege/unknown":   pd("Privilege log", "privilege", privilege("", false, nil), export),
	}
}

// Every production screen draws into balanced markup with working labels, one h1, no
// inline style and words that follow the writing rules.
func TestProductionPagesDraw(t *testing.T) {
	for key, data := range productionSamplePages(t) {
		page := drawPage(t, key, data)
		checkMarkup(t, key, page)
		for _, m := range textRE.FindAllStringSubmatch(page, -1) {
			checkCopy(t, key, m[1])
		}
		if strings.Contains(page, "<no value>") {
			t.Errorf("%s: a template printed <no value>", key)
		}
		if strings.Contains(page, " style=") || strings.Contains(page, "<script>") {
			t.Errorf("%s: an inline style or script; the page CSP refuses them", key)
		}
	}
}

// The produced list shows Mark to people who may mark and Recommend to everyone else,
// one bulk form the row checkboxes point at, and the plain-words redaction note when no
// PDF module is linked.
func TestProducedPageMarkOrRecommend(t *testing.T) {
	sp := productionSamplePages(t)
	marker := drawPage(t, "production-produced", sp["production-produced"])
	for _, want := range []string{
		`id="production-bulk"`, `action="/m/discovery/api/matters/m1/producibility/bulk"`, `form="production-bulk"`,
		">Mark discoverable<", ">Mark privileged<", ">Accept: Privileged<", "/api/matters/m1/files/f1/redact", ">Redact again<",
		"/api/sets/s1/questions/q1/attached-files/f2/remove", "/api/sets/s1/questions/q1/attached-files", "PROD0001 to PROD0004", "Exhibit 3",
	} {
		if !strings.Contains(marker, want) {
			t.Errorf("marker page lacks %q", want)
		}
	}
	if strings.Contains(marker, ">Recommend discoverable<") || strings.Contains(marker, "/api/matters/m1/files/f3/redact") {
		t.Error("a marker sees Recommend, or a privileged file offers Redact")
	}
	if !strings.Contains(marker, ">Cleared<") || strings.Contains(marker, `Assign exhibit number<span class="sr">: Memo.pdf`) || strings.Count(marker, "Assign exhibit number<span") != 1 {
		t.Error("a cleared exhibit assignment should read Cleared and hide Assign exhibit number")
	}
	rec := drawPage(t, "production-produced/recommend", sp["production-produced/recommend"])
	for _, want := range []string{`action="/m/discovery/api/matters/m1/recommendations/bulk"`, ">Recommend discoverable<", ">Recommend privileged<", redactUnavailableText, "Redact: needs the PDF module"} {
		if !strings.Contains(rec, want) {
			t.Errorf("recommender page lacks %q", want)
		}
	}
	if strings.Contains(rec, ">Mark discoverable<") || strings.Contains(rec, "/redact\"") {
		t.Error("a recommender sees Mark, or a Redact button without a PDF module")
	}
}

// The productions screen shows the Bates prefix and next number from settings, each
// production's range and files, and Serve only on one that is ready.
func TestProductionsPageShowsBatesAndServe(t *testing.T) {
	sp := productionSamplePages(t)
	page := drawPage(t, "production-productions", sp["production-productions"])
	for _, want := range []string{`name="bates_prefix" type="text" value="PROD"`, `name="bates_start" type="number" value="7"`, "PROD0007",
		"PROD0001 to PROD0006", "Redacted copy", "/api/matters/m1/productions/p1/serve", "Privilege log, Exhibit D", "/sets/s1/produced",
		`form="production-redact-f1"`, `id="production-redact-f1"`, "/api/matters/m1/files/f1/redact"} {
		if !strings.Contains(page, want) {
			t.Errorf("productions page lacks %q", want)
		}
	}
	if strings.Contains(page, "/productions/p2/serve") || strings.Contains(page, "/productions/p3/serve") {
		t.Error("a served or failed production offers Serve")
	}
}

// The exhibits screen says the original is never changed, asks for the client position
// when the side is unknown, and offers Clear and Stamp on active numbers only.
func TestExhibitsPage(t *testing.T) {
	sp := productionSamplePages(t)
	page := drawPage(t, "production-exhibits", sp["production-exhibits"])
	for _, want := range []string{"The original file is never changed", "Assign Exhibit 3", "/api/matters/m1/exhibits/a1/clear", ">Stamp again<", "Cleared: number not reused"} {
		if !strings.Contains(page, want) {
			t.Errorf("exhibits page lacks %q", want)
		}
	}
	if strings.Contains(page, "/exhibits/a2/clear") {
		t.Error("a cleared number offers Clear")
	}
	unknown := drawPage(t, "production-exhibits/unknown", sp["production-exhibits/unknown"])
	if !strings.Contains(unknown, "Set the client&#39;s position first") || strings.Contains(unknown, "production-assign-form") {
		t.Error("an unknown side doesn't ask for the client position")
	}
}

// The writing rules hold in this slice's Go files, pages and contract, comments included.
func TestProductionCopyRules(t *testing.T) {
	var files []string
	for _, g := range []string{"production*.go", "routes_production.go", "pages/production*", "docs/contracts/pdf.redact.v1.md", "package/migrations/0012_production_*.sql"} {
		m, err := filepath.Glob(g)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	if len(files) < one+one+one {
		t.Fatalf("found only %v", files)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			checkCopy(t, f+":"+strconv.Itoa(i+one), line)
		}
	}
}
