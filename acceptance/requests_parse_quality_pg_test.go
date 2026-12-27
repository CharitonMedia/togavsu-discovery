package acceptance

import (
	"net/http"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// C01: a set whose requests did not parse completely is flagged for correction before
// it goes to the client or is finalized. An empty parse is never assigned to the client
// and never finalized; a partial parse is blocked until the firm marks the requests
// reviewed and a reprocess starts the review over; a corrected set reaches the final
// PDF with every request, every answer and the valid objection intact.

const (
	c01Caption = "IN THE CIRCUIT COURT OF TESTCOUNTY, MISSOURI\n\n" +
		"EXAMPLE LAW LLC,\nPlaintiff,\nv. Case No. 2026-0001\nRILEY PLACEHOLDER,\nDefendant.\n\n" +
		"PLAINTIFF'S FIRST SET OF INTERROGATORIES DIRECTED TO DEFENDANT\n\n"

	// c01PartialMD reads two of its three requests: request 2 carries the "NUMBER"
	// shape the labelled split does not take, so the set is flagged partial.
	c01PartialMD = c01Caption +
		"INTERROGATORY NO. 1: Identify each person with knowledge of the facts.\n\n" +
		"INTERROGATORY NUMBER 2: State each document you will rely on.\n\n" +
		"INTERROGATORY NO. 3: Describe each defense you intend to raise.\n"

	// c01PartialRevisedMD is the partial document after a small edit: the split still
	// misses request 2, so a reprocess reads the same flag and the review starts over.
	c01PartialRevisedMD = c01Caption +
		"INTERROGATORY NO. 1: Identify each person with knowledge of the facts, again.\n\n" +
		"INTERROGATORY NUMBER 2: State each document you will rely on.\n\n" +
		"INTERROGATORY NO. 3: Describe each defense you intend to raise.\n"

	// c01CorrectedMD is the correction: request 2 carries the shape the split takes.
	c01CorrectedMD = c01Caption +
		"INTERROGATORY NO. 1: Identify each person with knowledge of the facts.\n\n" +
		"INTERROGATORY NO. 2: State each document you will rely on.\n\n" +
		"INTERROGATORY NO. 3: Describe each defense you intend to raise.\n"

	// c01EmptyMD carries no numbered requests at all.
	c01EmptyMD = "Dear Counsel,\n\n" +
		"Please find the letter for the sample matter attached. It carries no numbered requests.\n\n" +
		"Respectfully submitted,\n\nJordan Testwell\nExample Law LLC\n"
)

// c01Start publishes md on the matter and starts a requests-received set from it.
func (k *kit) c01Start(matter, name, md string) (fileID, setID string) {
	k.t.Helper()
	fileID, _ = k.publishMD(coretest.Attorney, matter, name, md)
	set := k.startSet(coretest.Attorney, matter, fileID, "requests_received")
	return fileID, str(set["id"])
}

// c01Reprocess seeds a new Markdown copy of the set's source file and lets the file
// event reprocess the set. shared toggles the file's share flag so every seed raises a
// file.updated event.
func (k *kit) c01Reprocess(fileID, md string, shared *bool) {
	k.t.Helper()
	var vs struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	k.want(k.coreJSON(coretest.Attorney, "/api/v1/files/"+fileID+"/versions", &vs), http.StatusOK)
	if len(vs.Data) == 0 {
		k.t.Fatal("no versions")
	}
	k.SeedMarkdownRendition(k.As(coretest.Attorney), fileID, vs.Data[0].ID, md)
	*shared = !*shared
	k.As(coretest.Attorney).Must(http.StatusOK, "PATCH", "/api/v1/files/"+fileID, map[string]any{"shared_with_client": *shared})
	k.DeliverEvents()
}

// c01Request is one request as the response document states it.
type c01Request struct{ number, exact, answer string }

// c01WantText checks a response document carries every request, every answer and the
// preserved objection, and no placeholder.
func c01WantText(t *testing.T, what, text string, reqs []c01Request) {
	t.Helper()
	for _, r := range reqs {
		if !strings.Contains(text, r.exact) {
			t.Errorf("%s lacks request %s %q", what, r.number, r.exact)
		}
		if !strings.Contains(text, r.answer) {
			t.Errorf("%s lacks the answer to request %s", what, r.number)
		}
	}
	if !strings.Contains(text, "This Interrogatory is overbroad.") || !strings.Contains(text, "Subject to and without waiving") {
		t.Errorf("%s lacks the preserved objection", what)
	}
	if strings.Contains(text, "[No answer provided.]") {
		t.Errorf("%s carries the no-answer placeholder", what)
	}
}

// C01: an empty parse produces no client assignment and no final file.
func TestEmptyParseAssignsNothing(t *testing.T) {
	k := installed(t)
	matter := k.Open
	k.Admin.Must(http.StatusOK, "PATCH", "/api/v1/matters/"+matter, map[string]any{"client_position": "Petitioner"})
	_, setID := k.c01Start(matter, "letter.pdf", c01EmptyMD)

	got := k.getSet(coretest.Attorney, matter, setID)
	if flag := str(got["parse_flag"]); flag != "empty" {
		t.Fatalf("parse flag %q, want empty", flag)
	}
	qs, _ := got["questions"].([]any)
	if len(qs) != 0 {
		t.Fatalf("empty parse read %d questions", len(qs))
	}
	if reviewed, _ := got["requests_reviewed"].(bool); reviewed {
		t.Fatal("an empty parse reports itself reviewed")
	}

	// The page offers the correction step, not the send.
	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID, matter, nil), http.StatusOK).Body
	for _, want := range []string{"No requests read", "Fix the requests"} {
		if !strings.Contains(page, want) {
			t.Errorf("the set page lacks %q", want)
		}
	}
	if strings.Contains(page, ">Send to client<") {
		t.Error("an empty set still offers Send to client")
	}
	var next struct {
		Next map[string]any `json:"next"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID+"/next-action", matter, nil), http.StatusOK), &next)
	if label := str(next.Next["label"]); label != "Fix the requests" {
		t.Fatalf("next action %v", next.Next)
	}

	// Every door out is refused: share, client-form, export, final PDF, and even review.
	r := k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/share", matter, nil)
	if r.Code != http.StatusConflict {
		t.Fatalf("share: %d %s", r.Code, r.Body)
	}
	var errBody map[string]any
	k.decode(r, &errBody)
	if str(errBody["code"]) != "empty_requests" {
		t.Fatalf("share refusal: %#v", errBody)
	}
	if r := k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/client-form", matter, nil); r.Code != http.StatusConflict {
		t.Fatalf("client-form: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/export", matter, nil); r.Code != http.StatusConflict {
		t.Fatalf("export: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/final-pdf", matter, map[string]any{"file_id": "unused"}); r.Code != http.StatusConflict {
		t.Fatalf("final pdf: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/requests-reviewed", matter, nil); r.Code != http.StatusConflict {
		t.Fatalf("review of an empty parse: %d %s", r.Code, r.Body)
	}

	// The response page flags the empty parse and hides the export and final-PDF actions.
	respPage := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"/response", matter, nil), http.StatusOK).Body
	if !strings.Contains(respPage, "No requests read") {
		t.Error("response page lacks empty-parse notice")
	}
	for _, forbidden := range []string{"/api/sets/" + setID + "/export", "/api/sets/" + setID + "/final-pdf", ">Make final PDF<"} {
		if strings.Contains(respPage, forbidden) {
			t.Errorf("empty set response page still offers %s", forbidden)
		}
	}

	// The set was never assigned: it holds no share and the client sees nothing.
	if n := k.moduleCount(`SELECT COUNT(*) FROM sets WHERE id = $1 AND shared_at IS NULL`, setID); n != 1 {
		t.Fatal("an empty set was shared with the client")
	}
	if r := k.do(coretest.ClientRole, "GET", "/api/sets/"+setID+"/client", matter, nil); r.Code != http.StatusNotFound {
		t.Fatalf("client saw the empty set: %d", r.Code)
	}
}

// C01: a partial parse blocks the set until the firm marks the requests reviewed; a
// reprocess reads the document again and the review starts over.
func TestPartialParseBlocksUntilReviewed(t *testing.T) {
	k := installed(t)
	matter := k.Open
	k.Admin.Must(http.StatusOK, "PATCH", "/api/v1/matters/"+matter, map[string]any{"client_position": "Petitioner"})
	fileID, setID := k.c01Start(matter, "rogs-partial.pdf", c01PartialMD)

	got := k.getSet(coretest.Attorney, matter, setID)
	if flag := str(got["parse_flag"]); flag != "partial" {
		t.Fatalf("parse flag %q, want partial", flag)
	}
	missed, _ := got["parse_missed"].([]any)
	if len(missed) != 1 || str(missed[0]) != "2" {
		t.Fatalf("missed %v, want [2]", got["parse_missed"])
	}

	// The page names the missed request and offers review in place of the send.
	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID, matter, nil), http.StatusOK).Body
	for _, want := range []string{"Some requests were missed", "Mark requests reviewed", "The split left 2 untaken."} {
		if !strings.Contains(page, want) {
			t.Errorf("the set page lacks %q", want)
		}
	}
	var next struct {
		Next map[string]any `json:"next"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID+"/next-action", matter, nil), http.StatusOK), &next)
	if label := str(next.Next["label"]); label != "Mark requests reviewed" {
		t.Fatalf("next action %v", next.Next)
	}
	if path := str(next.Next["path"]); !strings.HasSuffix(path, "/api/sets/"+setID+"/requests-reviewed") {
		t.Fatalf("next action path %q", path)
	}
	// The response view carries the flag and the missed numbers.
	var resp map[string]any
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID+"/response", matter, nil), http.StatusOK), &resp)
	if str(resp["parse_blocked"]) != "partial" {
		t.Fatalf("response parse_blocked %v", resp["parse_blocked"])
	}
	if m, _ := resp["parse_missed"].([]any); len(m) != 1 || str(m[0]) != "2" {
		t.Fatalf("response parse_missed %v", resp["parse_missed"])
	}

	// Share, export and final PDF are refused until review.
	r := k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/share", matter, nil)
	if r.Code != http.StatusConflict {
		t.Fatalf("share: %d %s", r.Code, r.Body)
	}
	var errBody map[string]any
	k.decode(r, &errBody)
	if str(errBody["code"]) != "requests_need_review" || str(errBody["parse_flag"]) != "partial" {
		t.Fatalf("share refusal: %#v", errBody)
	}
	if m, _ := errBody["parse_missed"].([]any); len(m) != 1 || str(m[0]) != "2" {
		t.Fatalf("share refusal missed %v", errBody["parse_missed"])
	}
	if r := k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/export", matter, nil); r.Code != http.StatusConflict {
		t.Fatalf("export: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/final-pdf", matter, map[string]any{"file_id": "unused"}); r.Code != http.StatusConflict {
		t.Fatalf("final pdf: %d %s", r.Code, r.Body)
	}

	// The firm marks the requests reviewed and the set goes out.
	k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/requests-reviewed", matter, nil), http.StatusOK)
	got = k.getSet(coretest.Attorney, matter, setID)
	if reviewed, _ := got["requests_reviewed"].(bool); !reviewed {
		t.Fatal("the reviewed stamp did not stick")
	}
	k.shareWithClient(matter, setID)
	if r := k.do(coretest.ClientRole, "GET", "/api/sets/"+setID+"/client", matter, nil); r.Code != http.StatusOK {
		t.Fatalf("client view after review: %d", r.Code)
	}

	// A reprocess reads the document again: the same flag stands and the review
	// starts over, so the set is blocked again.
	shared := false
	k.c01Reprocess(fileID, c01PartialRevisedMD, &shared)
	got = k.getSet(coretest.Attorney, matter, setID)
	if flag := str(got["parse_flag"]); flag != "partial" {
		t.Fatalf("flag after reprocess %q", flag)
	}
	if reviewed, _ := got["requests_reviewed"].(bool); reviewed {
		t.Fatal("a reprocess kept the old review")
	}
	if r := k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/share", matter, nil); r.Code != http.StatusConflict {
		t.Fatalf("share after reprocess: %d %s", r.Code, r.Body)
	}

	// Correcting the document clears the flag and the missed request joins the split.
	k.c01Reprocess(fileID, c01CorrectedMD, &shared)
	got = k.getSet(coretest.Attorney, matter, setID)
	if flag := str(got["parse_flag"]); flag != "" {
		t.Fatalf("flag after correction %q", flag)
	}
	var nums []string
	cqs, _ := got["questions"].([]any)
	for _, raw := range cqs {
		nums = append(nums, str(raw.(map[string]any)["number"]))
	}
	if strings.Join(nums, ",") != "1,2,3" {
		t.Fatalf("corrected set numbers %v", nums)
	}
	k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/export", matter, nil), http.StatusCreated)
}

// C01: a corrected set reaches the final PDF with every request, every answer and the
// valid objection intact, and no placeholder stands in for an answer.
func TestCorrectedSetReachesFinalPDF(t *testing.T) {
	k := installed(t)
	matter := k.Open
	k.Admin.Must(http.StatusOK, "PATCH", "/api/v1/matters/"+matter, map[string]any{"client_position": "Petitioner"})
	fileID, setID := k.c01Start(matter, "rogs-partial.pdf", c01PartialMD)

	// Correct the set: the missed request joins the split and the flag clears.
	shared := false
	k.c01Reprocess(fileID, c01CorrectedMD, &shared)
	got := k.getSet(coretest.Attorney, matter, setID)
	if flag := str(got["parse_flag"]); flag != "" {
		t.Fatalf("parse flag after correction %q", flag)
	}
	qs, _ := got["questions"].([]any)
	if len(qs) != 3 {
		t.Fatalf("corrected set holds %d questions", len(qs))
	}
	reqs := make([]c01Request, 0, len(qs))
	qids := make([]string, 0, len(qs))
	for _, raw := range qs {
		q := raw.(map[string]any)
		qids = append(qids, str(q["id"]))
		reqs = append(reqs, c01Request{number: str(q["number"]), exact: str(q["exact_text"])})
	}

	// The client answers every request.
	k.shareWithClient(matter, setID)
	answers := []string{
		"Avery Sample, 1 Test Way, Testville MO 65001. The persons with knowledge are Jordan Testwell and Casey Sample.",
		"The documents relied on are the engagement letter and the invoice dated January 5, 2026.",
		"The defenses are that the claim is time barred and that Riley Placeholder failed to act.",
	}
	for i, qid := range qids {
		k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{
			"answer": answers[i],
		}), http.StatusOK)
		reqs[i].answer = answers[i]
	}

	// The firm keeps a valid objection on request 2.
	k.want(k.do(coretest.Attorney, "PATCH", "/api/sets/"+setID+"/questions/"+qids[1]+"/review", matter, map[string]any{
		"objection_key": "overbroad",
	}), http.StatusOK)

	// The working copy and the final PDF carry every request, every answer and the
	// objection, and no placeholder.
	exp := k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/export", matter, nil), http.StatusCreated)
	var out map[string]any
	k.decode(exp, &out)
	exportID := str(out["file_id"])
	c01WantText(t, "the working copy", docxText(k.downloadFile(coretest.Attorney, exportID)), reqs)

	before := len(k.Converter.Calls())
	pdf := k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/final-pdf", matter, map[string]any{"file_id": exportID}), http.StatusCreated)
	k.decode(pdf, &out)
	pdfID := str(out["file_id"])
	if str(out["source_file_id"]) != exportID {
		t.Fatalf("final pdf source: %#v", out)
	}
	calls := k.Converter.Calls()
	if len(calls) != before+1 || calls[len(calls)-1].To != "pdf" {
		t.Fatalf("conversion calls: %#v", calls)
	}
	// The final PDF is the working copy through the core's conversion: every request
	// and answer stands in the document that became it, and the file is a PDF.
	c01WantText(t, "the final PDF", docxText(string(calls[len(calls)-1].Input)), reqs)
	if body := k.downloadFile(coretest.Attorney, pdfID); !strings.Contains(body, "%PDF") {
		t.Fatal("the final PDF is not a PDF")
	}
}

// C01: a clean numbered set with no answers or objections cannot finalize a placeholder
// into a final PDF; both the handler and the response UI block finalization until
// responses are populated.
func TestUnpopulatedResponseBlocksFinalPDF(t *testing.T) {
	k := installed(t)
	matter := k.Open
	k.Admin.Must(http.StatusOK, "PATCH", "/api/v1/matters/"+matter, map[string]any{"client_position": "Petitioner"})
	numberedMD := c01Caption +
		"1. Identify each person with knowledge of the facts.\n\n" +
		"2. State each document you will rely on.\n"
	_, setID := k.c01Start(matter, "rogs-numbered.pdf", numberedMD)

	got := k.getSet(coretest.Attorney, matter, setID)
	if flag := str(got["parse_flag"]); flag != "" {
		t.Fatalf("numbered parse flag %q, want empty", flag)
	}
	qs, _ := got["questions"].([]any)
	if len(qs) != 2 {
		t.Fatalf("numbered parse read %d questions, want 2", len(qs))
	}

	// Exporting a draft working copy works, but every answer is still a placeholder.
	exp := k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/export", matter, nil), http.StatusCreated)
	var out map[string]any
	k.decode(exp, &out)
	exportID := str(out["file_id"])

	// Response JSON and UI report empty responses and hide Make final PDF.
	var resp map[string]any
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID+"/response", matter, nil), http.StatusOK), &resp)
	if empty, _ := resp["responses_empty"].(bool); !empty {
		t.Fatalf("expected responses_empty=true, got %#v", resp["responses_empty"])
	}
	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"/response", matter, nil), http.StatusOK).Body
	if !strings.Contains(page, "No responses yet") {
		t.Error("response page lacks No responses yet notice")
	}
	if strings.Contains(page, ">Make final PDF<") {
		t.Error("unpopulated response page still offers Make final PDF")
	}

	// Handler refuses to finalize a placeholder.
	r := k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/final-pdf", matter, map[string]any{"file_id": exportID})
	if r.Code != http.StatusConflict {
		t.Fatalf("unpopulated final pdf: %d %s", r.Code, r.Body)
	}
	var errBody map[string]any
	k.decode(r, &errBody)
	if str(errBody["code"]) != "empty_responses" {
		t.Fatalf("unpopulated final pdf code: %#v", errBody)
	}

	// Populating the responses unblocks both the UI and final PDF generation.
	k.shareWithClient(matter, setID)
	answers := []string{
		"Avery Sample and Jordan Testwell have knowledge of the facts.",
		"The engagement letter dated January 5, 2026.",
	}
	for i, raw := range qs {
		qid := str(raw.(map[string]any)["id"])
		k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{
			"answer": answers[i],
		}), http.StatusOK)
	}
	exp = k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/export", matter, nil), http.StatusCreated)
	k.decode(exp, &out)
	exportID = str(out["file_id"])

	page = k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"/response", matter, nil), http.StatusOK).Body
	if !strings.Contains(page, ">Make final PDF<") {
		t.Error("populated response page lacks Make final PDF")
	}
	pdf := k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/final-pdf", matter, map[string]any{"file_id": exportID}), http.StatusCreated)
	k.decode(pdf, &out)
	if body := k.downloadFile(coretest.Attorney, str(out["file_id"])); !strings.Contains(body, "%PDF") {
		t.Fatal("final pdf is not a PDF")
	}
}
