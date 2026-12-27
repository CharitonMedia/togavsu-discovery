package acceptance

import (
	"archive/zip"
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// MOD-DSC-09 Export is a real .docx with firm answer, objection subject-to line, party role, caption and signature.
func TestMODDSC09Export(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	k.want(k.do(coretest.Attorney, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{
		"answer": "Client says hello.",
	}), http.StatusOK)
	k.want(k.do(coretest.Attorney, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/firm-answer", matter, map[string]any{
		"answer": "Firm final answer.",
	}), http.StatusOK)
	k.want(k.do(coretest.Attorney, "PATCH", "/api/sets/"+setID+"/questions/"+qid+"/review", matter, map[string]any{
		"objection_key": "overbroad",
	}), http.StatusOK)
	r := k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/export", matter, nil), http.StatusCreated)
	var out map[string]any
	k.decode(r, &out)
	fid := str(out["file_id"])
	if fid == "" {
		t.Fatal(out)
	}
	body := k.downloadFile(coretest.Attorney, fid)
	if !strings.HasPrefix(body, "PK") {
		t.Fatalf("export is not a docx (zip): %q", body[:min(20, len(body))])
	}
	text := docxText(body)
	if !strings.Contains(text, "Firm final answer.") || strings.Contains(text, "Client says hello.") {
		t.Fatalf("firm answer should win:\n%s", text)
	}
	// The library text names the item's own kind, not a generic "request".
	if !strings.Contains(text, "This Interrogatory is overbroad.") {
		t.Fatalf("objection noun not filled:\n%s", text)
	}
	if !strings.Contains(text, "Subject to and without waiving") || !strings.Contains(text, "Petitioner") {
		t.Fatalf("objection/role missing:\n%s", text)
	}
	if !strings.Contains(text, "CERTIFICATE OF SERVICE") && !strings.Contains(strings.ToLower(text), "certificate of service") {
		t.Fatalf("signature/certificate missing:\n%s", text)
	}
	// Export must not mark the set served.
	got := k.getSet(coretest.Attorney, matter, setID)
	if str(got["status"]) == "served" {
		t.Fatal("export must not mark the set served")
	}
}

func docxText(body string) string {
	zr, err := zip.NewReader(bytes.NewReader([]byte(body)), int64(len(body)))
	if err != nil {
		return body
	}
	for _, f := range zr.File {
		if f.Name != "word/document.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return body
		}
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(rc)
		_ = rc.Close()
		raw := buf.String()
		var out strings.Builder
		for {
			i := strings.Index(raw, "<w:t")
			if i < 0 {
				break
			}
			raw = raw[i:]
			gt := strings.Index(raw, ">")
			if gt < 0 {
				break
			}
			raw = raw[gt+1:]
			end := strings.Index(raw, "</w:t>")
			if end < 0 {
				break
			}
			out.WriteString(raw[:end])
			out.WriteByte('\n')
			raw = raw[end+6:]
		}
		return out.String()
	}
	return body
}

// MOD-DSC-10 Answers received runs every pass; failed pass shows Retry; others stand.
func TestMODDSC10Passes(t *testing.T) {
	k := installed(t)
	w := k.world()
	md := k.fixture("answers-1.md")
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "answers-1.pdf", md)
	set := k.startSet(coretest.Attorney, w.Matter, fid, "answers_received")
	id := str(set["id"])
	r := k.want(k.do(coretest.Attorney, "GET", "/api/sets/"+id+"/analyses", w.Matter, nil), http.StatusOK)
	var out struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(r, &out)
	passes := map[string]map[string]any{}
	for _, p := range out.Data {
		passes[str(p["pass"])] = p
	}
	for _, want := range []string{"inventory", "people", "sufficiency", "consistency", "candor", "admissions"} {
		if passes[want] == nil {
			t.Fatalf("missing pass %s: %#v", want, passes)
		}
		// Each pass was saved as it finished (done or failed), never left running.
		st := str(passes[want]["status"])
		if st != "done" && st != "failed" {
			t.Fatalf("pass %s status %s", want, st)
		}
	}
	// Without an AI provider, AI-required passes fail with Retry while local people/admissions stand.
	failed := 0
	stood := 0
	var failedName string
	for _, name := range []string{"sufficiency", "consistency", "candor", "inventory"} {
		p := passes[name]
		if str(p["status"]) == "failed" {
			failed++
			failedName = name
			retry, _ := p["retry"].(bool)
			if !retry {
				t.Fatalf("%s failed without retry: %#v", name, p)
			}
		}
	}
	for _, name := range []string{"people", "admissions"} {
		if str(passes[name]["status"]) == "done" {
			stood++
		}
	}
	if failed == 0 {
		t.Fatal("expected at least one AI pass to fail with Retry")
	}
	if stood == 0 {
		t.Fatal("expected people/admissions to stand")
	}
	// Retry runs the failed pass again (still may fail without a provider, but the endpoint works).
	k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+id+"/passes/"+failedName+"/retry", w.Matter, nil), http.StatusOK)
	// A pass that does not exist is not found, not a silent "ok": false.
	k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+id+"/passes/no-such-pass/retry", w.Matter, nil), http.StatusNotFound)
	after := k.want(k.do(coretest.Attorney, "GET", "/api/sets/"+id+"/analyses", w.Matter, nil), http.StatusOK)
	k.decode(after, &out)
	for _, p := range out.Data {
		if str(p["pass"]) == failedName {
			st := str(p["status"])
			if st != "done" && st != "failed" {
				t.Fatalf("retry left %s in %s", failedName, st)
			}
		}
		// Others still stand.
		if str(p["pass"]) == "people" && str(p["status"]) != "done" {
			t.Fatalf("people no longer stands after retry: %#v", p)
		}
	}
}

// MOD-DSC-11 Admissions lists planted admission; people lists organization.
func TestMODDSC11AdmissionsPeople(t *testing.T) {
	k := installed(t)
	w := k.world()
	md := k.fixture("answers-1.md")
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "answers-1b.pdf", md)
	set := k.startSet(coretest.Attorney, w.Matter, fid, "answers_received")
	id := str(set["id"])
	r := k.want(k.do(coretest.Attorney, "GET", "/api/sets/"+id+"/analyses", w.Matter, nil), http.StatusOK)
	var out struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(r, &out)
	var peopleOK, admOK bool
	for _, p := range out.Data {
		if str(p["pass"]) == "people" && str(p["status"]) == "done" {
			peopleOK = true
		}
		if str(p["pass"]) == "admissions" && str(p["status"]) == "done" {
			admOK = true
		}
	}
	if !peopleOK || !admOK {
		t.Fatalf("people/admissions not done: %#v", out.Data)
	}
	if k.moduleCount(`SELECT COUNT(*) FROM people_found WHERE set_id = $1 AND kind = 'organization'`, id) < 1 {
		t.Fatal("expected an organization in people_found")
	}
}

// MOD-DSC-12 Candor never appears in report/motion/letter.
func TestMODDSC12CandorExcluded(t *testing.T) {
	k := installed(t)
	w := k.world()
	md := k.fixture("answers-1.md")
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "answers-1c.pdf", md)
	set := k.startSet(coretest.Attorney, w.Matter, fid, "answers_received")
	id := str(set["id"])
	// No template ships (PRD-2 section 10): load the firm's motion and letter first.
	k.loadTemplate("motion", "motion.docx", testMotionTemplate(t))
	k.loadTemplate("letter", "letter.docx", testLetterTemplate(t))
	for _, path := range []string{"/api/sets/" + id + "/motion", "/api/sets/" + id + "/letter", "/api/sets/" + id + "/report"} {
		r := k.want(k.do(coretest.Attorney, "POST", path, w.Matter, nil), http.StatusCreated)
		var out map[string]any
		k.decode(r, &out)
		fid := str(out["file_id"])
		body := k.downloadFile(coretest.Attorney, fid)
		text := docxText(body)
		low := strings.ToLower(text)
		if strings.Contains(low, "internal candor") || strings.Contains(low, "[candor]") || strings.Contains(low, "candor") {
			t.Fatalf("candor leaked in %s:\n%s", path, text)
		}
		// Outputs are drafted from the passes, never a dump of their JSON.
		if strings.Contains(text, "[inventory]") || strings.Contains(text, `"items"`) || strings.Contains(text, "{{") {
			t.Fatalf("raw pass output in %s:\n%s", path, text)
		}
		switch {
		case strings.HasSuffix(path, "/motion"):
			// The fixture's item 5 objects and item 10 is blank.
			if !strings.Contains(text, "COUNT I") || !strings.Contains(text, "COUNT II") || !strings.Contains(text, "Interrogatory 5") || !strings.Contains(text, "Interrogatory 10") {
				t.Fatalf("motion counts:\n%s", text)
			}
		case strings.HasSuffix(path, "/letter"):
			if !strings.Contains(text, "Interrogatory 10") || !strings.Contains(text, "Not answered.") {
				t.Fatalf("letter items:\n%s", text)
			}
		case strings.HasSuffix(path, "/report"):
			if !strings.Contains(text, "INVENTORY") || !strings.Contains(text, "PEOPLE AND ORGANIZATIONS") || !strings.Contains(text, "ADMISSIONS") {
				t.Fatalf("report sections:\n%s", text)
			}
		}
	}
}

// MOD-DSC-18 Response deadline appears as a core deadline on the matter.
func TestMODDSC18Deadline(t *testing.T) {
	k := installed(t)
	w := k.world()
	md := k.fixture("served-1-rogs-only.md")
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "dead.pdf", md)
	set := k.startSet(coretest.Attorney, w.Matter, fid, "requests_received")
	got := k.getSet(coretest.Attorney, w.Matter, str(set["id"]))
	dl := str(got["deadline_id"])
	if dl == "" {
		t.Fatal("no deadline_id")
	}
	r := k.As(coretest.Attorney).Do("GET", "/api/v1/deadlines/"+dl, nil)
	if r.Code != http.StatusOK {
		t.Fatalf("deadline get: %d %s", r.Code, r.Body)
	}
	// The fixture's certificate of service says it was served October 1, 2026; the
	// deadline is served plus the response_days setting (30), not the day it was opened.
	if !strings.Contains(r.Body, `"due_on":"2026-10-31"`) || str(got["response_deadline"]) != "2026-10-31" || str(got["date_served"]) != "2026-10-01" {
		t.Fatalf("deadline not served + 30: %s %#v", r.Body, got)
	}
	// Answers received owe the firm no response, so they get no response deadline.
	afid, _ := k.publishMD(coretest.Attorney, w.Matter, "answers-dl.pdf", k.fixture("answers-1.md"))
	ans := k.startSet(coretest.Attorney, w.Matter, afid, "answers_received")
	if str(k.getSet(coretest.Attorney, w.Matter, str(ans["id"]))["deadline_id"]) != "" {
		t.Fatal("answers received got a response deadline")
	}
}

// MOD-DSC-19 Every screen action has an agent endpoint. The document lists
// module-relative paths: the core calls each tool as "/m/" + module id + the
// listed path (see openapi in routes.go).
func TestMODDSC19OpenAPI(t *testing.T) {
	k := installed(t)
	r := k.want(k.do(coretest.Attorney, "GET", "/api/openapi.json", "", nil), http.StatusOK)
	var doc struct {
		Paths map[string]any `json:"paths"`
	}
	k.decode(r, &doc)
	want := []string{
		"/api/sets",
		"/api/sets/{id}/submit",
		"/api/sets/{id}/export",
		"/api/matters/{matter_id}/exhibits",
		"/api/matters/{matter_id}/productions",
	}
	for _, p := range want {
		if doc.Paths[p] == nil {
			t.Errorf("missing path %s", p)
		}
	}
}
