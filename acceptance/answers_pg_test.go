package acceptance

import (
	"net/http"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

func (k *kit) readyRogSet() (matter, setID, qid string) {
	k.t.Helper()
	// Use the harness Open matter, where coretest.Client is the client, so the client can answer.
	matter = k.Open
	k.Admin.Must(http.StatusOK, "PATCH", "/api/v1/matters/"+matter, map[string]any{"client_position": "Petitioner"})
	md := k.fixture("served-1-rogs-only.md")
	fid, _ := k.publishMD(coretest.Attorney, matter, "rogs.pdf", md)
	set := k.startSet(coretest.Attorney, matter, fid, "requests_received")
	got := k.getSet(coretest.Attorney, matter, str(set["id"]))
	qs := got["questions"].([]any)
	q := qs[0].(map[string]any)
	return matter, str(set["id"]), str(q["id"])
}

// MOD-DSC-06 Short client answer gets needs attention with Missing:; checker failure shows unchecked.
func TestMODDSC06Validation(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	// Client role saves (not attorney).
	k.shareWithClient(matter, setID)
	r := k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{
		"answer": "Dale",
	}), http.StatusOK)
	var out map[string]any
	k.decode(r, &out)
	if str(out["validation_status"]) != "needs_attention" {
		t.Fatalf("status %#v", out)
	}
	if str(out["validation_missing"]) == "" && !containsFold(str(out["validation_message"]), "missing") {
		t.Fatalf("expected Missing line: %#v", out)
	}
	// Client can still go on.
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{
		"answer": "Dale Sample, 1 Test Way, Testville MO 65001, 555-0100, President",
	}), http.StatusOK)

	// Checker failure → unchecked (unit-covered path also exercised when AI returns junk).
	// Force via a question with empty exact_text is hard; call the package helper through a
	// dedicated status check: save on a synthetic path using local failure is covered in
	// discovery.TestCheckAnswerUnchecked. Here assert the API never returns pass on empty.
	r = k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{
		"answer": " ",
	}), http.StatusOK)
	k.decode(r, &out)
	if str(out["validation_status"]) == "pass" {
		t.Fatalf("empty-ish answer must not pass: %#v", out)
	}
}

// MOD-DSC-07 Every client save that changes text writes one history row; unchanged writes none.
func TestMODDSC07History(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	k.shareWithClient(matter, setID)
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{
		"answer": "first",
	}), http.StatusOK)
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{
		"answer": "first",
	}), http.StatusOK)
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{
		"answer": "second",
	}), http.StatusOK)
	r := k.want(k.do(coretest.Attorney, "GET", "/api/sets/"+setID+"/questions/"+qid+"/history", matter, nil), http.StatusOK)
	var hist struct {
		Data []any `json:"data"`
	}
	k.decode(r, &hist)
	if len(hist.Data) != 2 {
		t.Fatalf("history rows %d, want 2", len(hist.Data))
	}
}

// MOD-DSC-08 Submit locks, notifies, refuses further edits; firm review and attorney approved move/clear flags.
func TestMODDSC08SubmitFlags(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	k.shareWithClient(matter, setID)
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{
		"answer": "A complete enough answer for the record.",
	}), http.StatusOK)
	// Client submits.
	k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/submit", matter, nil), http.StatusOK)
	flags := k.want(k.do(coretest.Attorney, "GET", "/api/matters/"+matter+"/flags", matter, nil), http.StatusOK)
	var fl struct {
		Flags []string `json:"flags"`
	}
	k.decode(flags, &fl)
	if len(fl.Flags) == 0 {
		t.Fatal("expected client completed flag")
	}
	got := k.getSet(coretest.Attorney, matter, setID)
	qs := got["questions"].([]any)
	if str(qs[0].(map[string]any)["answer_state"]) != "locked" {
		t.Fatalf("not locked: %#v", qs[0])
	}
	// Refused edit after lock.
	r := k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{
		"answer": "try to change after lock",
	})
	if r.Code != http.StatusConflict {
		t.Fatalf("locked edit: %d %s", r.Code, r.Body)
	}
	// DSC-08: notification must actually be sent.
	var notes struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(k.want(k.As(coretest.Attorney).Do("GET", "/api/v1/notifications", nil), http.StatusOK), &notes)
	foundNotify := false
	for _, n := range notes.Data {
		title := str(n["title"])
		body := str(n["body"])
		kind := str(n["kind"])
		if containsFold(title, "submitted") || containsFold(body, "submitted") || containsFold(kind, "client_submitted") {
			foundNotify = true
			break
		}
	}
	if !foundNotify {
		t.Fatalf("expected a client-submitted notification, got %#v", notes.Data)
	}
	// Firm review + attorney approve.
	k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/review-done", matter, nil), http.StatusOK)
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/matters/"+matter+"/flags", matter, nil), http.StatusOK), &fl)
	joined := ""
	for _, f := range fl.Flags {
		joined += f + "|"
	}
	if !containsFold(joined, "reviewed") {
		t.Fatalf("expected firm reviewed flag: %v", fl.Flags)
	}
	// The client can't approve; staff approve like an attorney.
	if r := k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/attorney-approve", matter, nil); r.Code == http.StatusOK {
		t.Fatalf("client approve: %d %s", r.Code, r.Body)
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/attorney-approve", matter, nil), http.StatusOK)
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/matters/"+matter+"/flags", matter, nil), http.StatusOK), &fl)
	if len(fl.Flags) != 0 {
		t.Fatalf("flags should clear after attorney approve: %v", fl.Flags)
	}
}

// Submit refuses a set that was never shared with the client. The client cannot even
// see it (not found, as Unified answers for a set not yet released); the firm is told
// it was never shared.
func TestSubmitRefusesNeverShared(t *testing.T) {
	k := installed(t)
	matter, setID, _ := k.readyRogSet()
	r := k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/submit", matter, nil)
	if r.Code != http.StatusNotFound {
		t.Fatalf("unshared client submit: %d %s", r.Code, r.Body)
	}
	r = k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/submit", matter, nil)
	if r.Code != http.StatusConflict {
		t.Fatalf("unshared firm submit: %d %s", r.Code, r.Body)
	}
	if got := str(k.getSet(coretest.Attorney, matter, setID)["status"]); got == "submitted" {
		t.Fatal("an unshared set was submitted")
	}
}
