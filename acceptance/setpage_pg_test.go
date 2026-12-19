package acceptance

import (
	"net/http"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

func TestSetPageRequestsTab(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID, matter, nil), http.StatusOK).Body
	for _, want := range []string{`class="page-head"`, ">Send to client<", `aria-label="Parts of this set"`, ">Requests", ">Client<",
		"strip strip-large", `<article class="request"`, "As served", "Instructions and definitions", ">Not answered", ">Split<", "Merge with", "No objections needed"} {
		if !strings.Contains(page, want) {
			t.Errorf("the set page lacks %q", want)
		}
	}
	if n := strings.Count(page, "btn btn-primary"); n < 1 {
		t.Error("the set page has no next step")
	}
	if strings.Contains(page, "<no value>") {
		t.Error("the set page printed <no value>")
	}
	// The next step for an agent.
	var next struct {
		Next map[string]any `json:"next"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID+"/next-action", matter, nil), http.StatusOK), &next)
	if next.Next["label"] != "Send to client" || !strings.HasSuffix(str(next.Next["path"]), "/api/sets/"+setID+"/share") {
		t.Fatalf("next action %v", next.Next)
	}

	// Filters: Done is empty before any answer; after the client answers, Not answered drops it.
	k.shareWithClient(matter, setID)
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID+"/next-action", matter, nil), http.StatusOK), &next)
	if got := str(next.Next["page"]); got != "/m/discovery/sets/"+setID+"?tab=client" {
		t.Fatalf("next action page %q", got)
	}
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{"answer": "Avery Sample, 1 Test Lane, Testcounty"}), http.StatusOK)
	openPage := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"?filter=open", matter, nil), http.StatusOK).Body
	all := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID, matter, nil), http.StatusOK).Body
	if strings.Count(openPage, `<article class="request"`) != strings.Count(all, `<article class="request"`)-1 {
		t.Error("Not answered still lists the answered request")
	}

	// No objections needed: staff turn it on; the page says so; off again.
	k.want(k.do(coretest.Staff, "PATCH", "/api/sets/"+setID+"/questions/"+qid+"/review", matter,
		map[string]any{"objection_text": "Previously saved objection."}), http.StatusOK)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/no-objections", matter, map[string]any{"no_objections": true}), http.StatusOK)
	if k.moduleCount(`SELECT count(*) FROM sets WHERE id = $1 AND no_objections AND no_objections_by IS NOT NULL`, setID) != 1 {
		t.Fatal("the switch didn't turn on")
	}
	if page := k.do(coretest.Staff, "GET", "/sets/"+setID, matter, nil).Body; !strings.Contains(page, "The firm agreed to answer this set without objections") {
		t.Error("the set page doesn't say No objections needed is on")
	}
	var result map[string]any
	export := k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/export", matter, nil), http.StatusCreated)
	k.decode(export, &result)
	text := docxText(k.downloadFile(coretest.Attorney, str(result["file_id"])))
	if strings.Contains(text, "Previously saved objection.") || strings.Contains(text, "Subject to and without waiving") ||
		!strings.Contains(text, "Avery Sample, 1 Test Lane, Testcounty") {
		t.Errorf("the export should include the answer and omit both objection lines: %s", text)
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/no-objections", matter, map[string]any{"no_objections": false}), http.StatusOK)
	if k.moduleCount(`SELECT count(*) FROM sets WHERE id = $1 AND NOT no_objections AND no_objections_by IS NULL`, setID) != 1 {
		t.Fatal("the switch didn't turn off")
	}
}
