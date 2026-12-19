package acceptance

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	discovery "github.com/CharitonMedia/togavsu-discovery"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// submittedRogSet is a set of interrogatories the client answered (the first request
// twice, so it has history) and submitted.
func (k *kit) submittedRogSet() (matter, setID, qid string) {
	k.t.Helper()
	matter, setID, qid = k.readyRogSet()
	k.shareWithClient(matter, setID)
	for _, a := range []string{"Avery Sample", "Avery Sample, 1 Test Way, Testville MO 65001"} {
		k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{"answer": a}), http.StatusOK)
	}
	k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/submit", matter, nil), http.StatusOK)
	return matter, setID, qid
}

type reviewQueue struct {
	Counts map[string]int `json:"counts"`
	Data   []struct {
		ID         string   `json:"id"`
		Number     string   `json:"number"`
		Status     string   `json:"status"`
		ComeBack   bool     `json:"come_back"`
		Objected   bool     `json:"objected"`
		Privileged bool     `json:"privileged"`
		Flags      []string `json:"flags"`
	} `json:"data"`
	Flags          []string `json:"flags"`
	CanReviewDone  bool     `json:"can_mark_review_done"`
	CanApprove     bool     `json:"can_mark_attorney_approved"`
	NoObjections   bool     `json:"no_objections"`
	FirmReviewDone string   `json:"firm_review_done_at"`
}

func (k *kit) reviewQueue(who, matter, setID, filter string) reviewQueue {
	k.t.Helper()
	var q reviewQueue
	path := "/api/sets/" + setID + "/review"
	if filter != "" {
		path += "?filter=" + filter
	}
	k.decode(k.want(k.do(who, "GET", path, matter, nil), http.StatusOK), &q)
	return q
}

func joinedFlags(flags []string) string { return strings.ToLower(strings.Join(flags, "|")) }

// MOD-DSC-34 (review) and MOD-DSC-08: staff do every review action an attorney does,
// through JSON and through the screen's forms, and the flags move with review done and
// attorney approved. Attorney approval by staff lands with the staff access change to
// attorneyApproveSet; here the attorney approves.
func TestReviewStaffEveryAction(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.submittedRogSet()
	const staff = coretest.Staff
	base := "/api/sets/" + setID + "/questions/" + qid

	q := k.reviewQueue(staff, matter, setID, "")
	if len(q.Data) == 0 || q.Counts["all"] != len(q.Data) || !q.CanReviewDone || q.CanApprove {
		t.Fatalf("queue after submit: %+v", q)
	}
	if !strings.Contains(joinedFlags(q.Flags), "completed") {
		t.Fatalf("the client completed flag is missing: %v", q.Flags)
	}
	if q.Counts["unanswered"] != len(q.Data)-1 {
		t.Errorf("unanswered count %d, want %d", q.Counts["unanswered"], len(q.Data)-1)
	}

	// One request in full: the answer history with a word diff.
	var one struct {
		History []struct {
			Version int `json:"version_number"`
			Diff    []struct {
				Op   string `json:"op"`
				Text string `json:"text"`
			} `json:"diff"`
			Added int `json:"words_added"`
		} `json:"history"`
		NextID  string `json:"next_id"`
		Library []struct {
			Key  string `json:"key"`
			Text string `json:"text"`
		} `json:"objection_library"`
	}
	k.decode(k.want(k.do(staff, "GET", base+"/review", matter, nil), http.StatusOK), &one)
	if len(one.History) != 2 || one.History[0].Version != 2 || one.History[0].Added == 0 || one.NextID == "" || len(one.Library) == 0 {
		t.Fatalf("question review: %+v", one)
	}
	var diff struct {
		Diff []struct {
			Op   string `json:"op"`
			Text string `json:"text"`
		} `json:"diff"`
		Added int `json:"words_added"`
	}
	k.decode(k.want(k.do(staff, "GET", base+"/diff?from=1&to=2", matter, nil), http.StatusOK), &diff)
	if diff.Added == 0 || len(diff.Diff) < 2 || diff.Diff[0].Op != "same" {
		t.Fatalf("diff: %+v", diff)
	}
	k.want(k.do(staff, "GET", base+"/diff?of=bogus", matter, nil), http.StatusUnprocessableEntity)

	// Notes and come back, by JSON on the new POST and the build 1 PATCH.
	k.want(k.do(staff, "POST", base+"/review", matter, map[string]any{"notes": "Ask about the 2025 address", "come_back": true}), http.StatusOK)
	k.want(k.do(staff, "PATCH", base+"/review", matter, map[string]any{"notes": "Ask about the 2025 address."}), http.StatusOK)
	q = k.reviewQueue(staff, matter, setID, "come_back")
	if len(q.Data) != 1 || q.Data[0].ID != qid || q.Counts["come_back"] != 1 {
		t.Fatalf("come back filter: %+v", q)
	}
	if n := k.moduleCount(`SELECT count(*) FROM questions WHERE id = $1 AND review_notes = 'Ask about the 2025 address.' AND come_back`, qid); n != 1 {
		t.Fatal("notes and come back weren't saved")
	}

	// The screen's forms: add a library objection, then clear come back, then a firm
	// answer, each coming back to the same request.
	form := func(path string, fields url.Values) coretest.Resp {
		fields.Set("_return", "/sets/"+setID+"/review?q="+qid+"&filter=come_back")
		r := k.want(k.do(staff, "POST", path, matter, fields), http.StatusSeeOther)
		if loc := r.Loc; !strings.Contains(loc, "/sets/"+setID+"/review") || !strings.Contains(loc, "q="+qid) || !strings.Contains(loc, "filter=come_back") {
			t.Fatalf("form came back to %q", loc)
		}
		return r
	}
	form(base+"/review", url.Values{"objection_text": {"Vague."}, "library_key": {one.Library[0].Key}, "add_objection": {"true"}})
	var obj string
	if err := k.ModuleDB(discovery.ID).QueryRow(`SELECT objection_text FROM questions WHERE id = $1`, qid).Scan(&obj); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(obj, "Vague.\n\n") || !strings.Contains(obj, one.Library[0].Text) {
		t.Fatalf("objection after add: %q", obj)
	}
	form(base+"/review", url.Values{"come_back": {"false"}})
	if n := k.moduleCount(`SELECT count(*) FROM questions WHERE id = $1 AND NOT come_back AND review_notes <> ''`, qid); n != 1 {
		t.Fatal("clearing come back by form touched the notes or didn't clear")
	}
	k.want(k.do(staff, "PATCH", base+"/review", matter, map[string]any{"objection_key": one.Library[0].Key}), http.StatusOK)
	q = k.reviewQueue(staff, matter, setID, "objected")
	if len(q.Data) != 1 || !q.Data[0].Objected {
		t.Fatalf("objected filter: %+v", q)
	}

	// Firm answer versions: a repeat save writes nothing, the build 1 PUT still works.
	form(base+"/firm-answer", url.Values{"answer": {"Respondent states: Avery Sample, 1 Test Way."}})
	form(base+"/firm-answer", url.Values{"answer": {"Respondent states: Avery Sample, 1 Test Way."}})
	k.want(k.do(staff, "PUT", base+"/firm-answer", matter, map[string]any{"answer": "Respondent states: Avery Sample, 1 Test Way, Testville."}), http.StatusOK)
	var saved struct {
		Changed bool `json:"changed"`
		Version int  `json:"version_number"`
	}
	k.decode(k.want(k.do(staff, "POST", base+"/firm-answer", matter, map[string]any{"answer": "Respondent states: Avery Sample."}), http.StatusOK), &saved)
	if !saved.Changed || saved.Version != 3 {
		t.Fatalf("firm answer save: %+v", saved)
	}
	if n := k.moduleCount(`SELECT count(*) FROM firm_answers WHERE question_id = $1`, qid); n != 3 {
		t.Fatalf("%d firm answer versions, want 3", n)
	}
	var fdiff struct {
		Removed int `json:"words_removed"`
	}
	k.decode(k.want(k.do(staff, "GET", base+"/diff?of=firm", matter, nil), http.StatusOK), &fdiff)
	if fdiff.Removed == 0 {
		t.Fatal("the firm answer diff shows nothing removed")
	}

	// Privilege claims: add, remove by form, add and remove by the build 1 DELETE.
	var claim struct {
		ID string `json:"id"`
	}
	k.decode(k.want(k.do(staff, "POST", base+"/privilege", matter, map[string]any{"description": "Letter to counsel", "basis": "Attorney-client privilege"}), http.StatusCreated), &claim)
	q = k.reviewQueue(staff, matter, setID, "")
	if !q.Data[0].Privileged {
		t.Fatalf("privileged flag: %+v", q.Data[0])
	}
	form(base+"/privilege/"+claim.ID+"/remove", url.Values{})
	k.decode(k.want(k.do(staff, "POST", base+"/privilege", matter, map[string]any{"description": "Notes from a call"}), http.StatusCreated), &claim)
	k.want(k.do(staff, "DELETE", base+"/privilege/"+claim.ID, matter, nil), http.StatusOK)
	if n := k.moduleCount(`SELECT count(*) FROM privilege_entries WHERE question_id = $1`, qid); n != 0 {
		t.Fatalf("%d claims left after removing both", n)
	}

	// Firm review done by staff moves the flag; the attorney approves and it clears.
	k.want(k.do(staff, "POST", "/api/sets/"+setID+"/review-done", matter, nil), http.StatusOK)
	q = k.reviewQueue(staff, matter, setID, "")
	if q.CanReviewDone || q.CanApprove || q.FirmReviewDone == "" || !strings.Contains(joinedFlags(q.Flags), "reviewed") || strings.Contains(joinedFlags(q.Flags), "completed") {
		t.Fatalf("after review done: %+v", q)
	}
	page := k.want(k.do(staff, "GET", "/sets/"+setID+"/review", matter, nil), http.StatusOK).Body
	if strings.Contains(page, "Mark attorney approved") || !strings.Contains(page, "Waiting for attorney approval") {
		t.Error("staff should see the pending approval status without an approval button")
	}
	k.want(k.do(staff, "POST", "/api/sets/"+setID+"/attorney-approve", matter, nil), http.StatusForbidden)
	if q := k.reviewQueue(coretest.Attorney, matter, setID, ""); !q.CanApprove {
		t.Fatal("attorney cannot see that the set is ready for approval")
	}
	attorneyPage := k.want(k.do(coretest.Attorney, "GET", "/sets/"+setID+"/review", matter, nil), http.StatusOK).Body
	if !strings.Contains(attorneyPage, "Mark attorney approved") {
		t.Error("attorney does not see the approval button")
	}
	k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/attorney-approve", matter, nil), http.StatusOK)
	q = k.reviewQueue(staff, matter, setID, "")
	if q.CanApprove || q.CanReviewDone || len(q.Flags) != 0 {
		t.Fatalf("after approval: %+v", q)
	}
}

// The review screen draws for a set with answers: the request list with flags, the
// current request with the client's answer and history, the review panel's forms, the
// filters, and an empty filter that offers all requests. The objection picker hides on
// a set marked no objections.
func TestReviewScreenDraws(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.submittedRogSet()
	base := "/api/sets/" + setID + "/questions/" + qid
	k.want(k.do(coretest.Staff, "POST", base+"/review", matter, map[string]any{"come_back": true, "notes": "Check the dates"}), http.StatusOK)

	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"/review?q="+qid, matter, nil), http.StatusOK).Body
	for _, want := range []string{
		`class="page-head"`, "Review: ", "Mark firm review done", `data-review`, `class="review-list`, `aria-current="true"`,
		"Avery Sample, 1 Test Way", "Answer history", "Version 2", "<ins>", "Come back to this", "Check the dates",
		`name="library_key"`, `name="objection_text"`, `name="answer"`, `name="description"`, "Needs attention", "Not answered",
		"Request 1 of", "data-review-next", "/static/review.js", "/static/review.css",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the review page lacks %q", want)
		}
	}
	if strings.Contains(page, "<no value>") || strings.Count(page, "<h1") != 1 {
		t.Error("the review page printed <no value> or has other than one h1")
	}
	// A filter with nothing in it offers all requests; one with the request keeps it.
	empty := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"/review?filter=objected", matter, nil), http.StatusOK).Body
	if !strings.Contains(empty, "Nothing in this filter") || !strings.Contains(empty, "Show all requests") {
		t.Error("an empty filter doesn't offer all requests")
	}
	cb := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"/review?filter=come_back", matter, nil), http.StatusOK).Body
	if !strings.Contains(cb, "1 of 1 in Come back") {
		t.Error("the come back filter doesn't hold the marked request")
	}
	// The no objections switch, once the set page's column is in the schema.
	if _, err := k.ModuleDB(discovery.ID).Exec(`ALTER TABLE sets ADD COLUMN IF NOT EXISTS no_objections BOOLEAN NOT NULL DEFAULT false`); err != nil {
		t.Fatal(err)
	}
	if _, err := k.ModuleDB(discovery.ID).Exec(`UPDATE sets SET no_objections = true WHERE id = $1`, setID); err != nil {
		t.Fatal(err)
	}
	off := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"/review?q="+qid, matter, nil), http.StatusOK).Body
	if strings.Contains(off, `name="library_key"`) || !strings.Contains(off, "marked no objections") {
		t.Error("the objection picker shows on a no objections set")
	}
	k.want(k.do(coretest.Staff, "POST", base+"/review", matter, map[string]any{"library_key": "overbroad", "add_objection": true}), http.StatusConflict)
	// A set that isn't there is not found.
	k.want(k.do(coretest.Staff, "GET", "/sets/nope/review", matter, nil), http.StatusNotFound)
}
