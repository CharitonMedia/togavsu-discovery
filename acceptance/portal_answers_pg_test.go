package acceptance

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// portalForm reads the hidden fields of one request's answer form on the client page,
// the way a browser posts it.
func portalForm(t *testing.T, page, qid string) url.Values {
	t.Helper()
	i := strings.Index(page, "/questions/"+qid+"/autosave")
	if i < 0 {
		t.Fatalf("no answer form for %s", qid)
	}
	form := page[i:]
	form = form[:strings.Index(form, "</form>")]
	fields := url.Values{}
	for _, m := range regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`).FindAllStringSubmatch(form, -1) {
		fields.Add(m[1], html.UnescapeString(m[2]))
	}
	if fields.Get("csrf") == "" || fields.Get("context") == "" {
		t.Fatalf("the answer form lacks its csrf or context: %v", fields)
	}
	return fields
}

func (k *kit) questionIDs(matter, setID string) []string {
	k.t.Helper()
	var ids []string
	for _, q := range k.getSet(coretest.Attorney, matter, setID)["questions"].([]any) {
		ids = append(ids, str(q.(map[string]any)["id"]))
	}
	return ids
}

func TestPortalListsSharedAttachmentOnEachRequest(t *testing.T) {
	k := installed(t)
	matter, setID, first := k.readyRogSet()
	ids := k.questionIDs(matter, setID)
	if len(ids) < 2 {
		t.Fatalf("need two questions, have %d", len(ids))
	}
	second := ids[1]
	k.shareWithClient(matter, setID)
	api := "/api/sets/" + setID
	var upload struct {
		FileID string `json:"file_id"`
	}
	k.decode(k.want(k.do(coretest.ClientRole, "POST", api+"/questions/"+first+"/files", matter,
		&form{fileName: "shared-statement.pdf", data: []byte("%PDF-1.4 synthetic statement")}), http.StatusCreated), &upload)
	if upload.FileID == "" {
		t.Fatal("upload returned no file ID")
	}
	k.want(k.do(coretest.ClientRole, "PUT", api+"/questions/"+second+"/answer", matter,
		map[string]any{"answer": "See the same statement.", "files": []string{upload.FileID}}), http.StatusOK)
	var view struct {
		Questions []struct {
			ID      string `json:"id"`
			Uploads []struct {
				FileID string `json:"file_id"`
			} `json:"uploads"`
		} `json:"questions"`
	}
	k.decode(k.want(k.do(coretest.ClientRole, "GET", api+"/client", matter, nil), http.StatusOK), &view)
	counts := map[string]int{}
	for _, q := range view.Questions {
		for _, file := range q.Uploads {
			if file.FileID == upload.FileID {
				counts[q.ID]++
			}
		}
	}
	if counts[first] != 1 || counts[second] != 1 {
		t.Fatalf("attachment counts by question: %v, want one each for %s and %s", counts, first, second)
	}
}

func TestMergeRequestsKeepsNotApplicableResponse(t *testing.T) {
	k := installed(t)
	matter, setID, first := k.readyRogSet()
	ids := k.questionIDs(matter, setID)
	if len(ids) < 2 {
		t.Fatalf("need two questions, have %d", len(ids))
	}
	second := ids[1]
	k.shareWithClient(matter, setID)
	api := "/api/sets/" + setID
	const (
		reason = "I never held that job."
		answer = "My records are at home."
	)
	k.want(k.do(coretest.ClientRole, "POST", api+"/questions/"+first+"/autosave", matter,
		map[string]any{"answer": "Superseded answer."}), http.StatusOK)
	k.want(k.do(coretest.ClientRole, "PUT", api+"/questions/"+first+"/not-applicable", matter,
		map[string]any{"not_applicable": true, "reason": reason}), http.StatusOK)
	k.want(k.do(coretest.ClientRole, "POST", api+"/questions/"+second+"/autosave", matter,
		map[string]any{"answer": answer}), http.StatusOK)
	var merged struct {
		ID string `json:"id"`
	}
	k.decode(k.want(k.do(coretest.Staff, "POST", api+"/questions/merge", matter,
		map[string]any{"question_ids": []string{first, second}}), http.StatusOK), &merged)
	var view struct {
		Questions []struct {
			ID            string `json:"id"`
			Answer        string `json:"answer"`
			NotApplicable bool   `json:"not_applicable"`
		} `json:"questions"`
	}
	k.decode(k.want(k.do(coretest.ClientRole, "GET", api+"/client", matter, nil), http.StatusOK), &view)
	for _, q := range view.Questions {
		if q.ID == merged.ID {
			want := "Not applicable: " + reason + "\n\n" + answer
			if q.Answer != want || q.NotApplicable {
				t.Fatalf("merged response = %q (not applicable: %t), want %q", q.Answer, q.NotApplicable, want)
			}
			return
		}
	}
	t.Fatalf("merged request %q is missing from the client view", merged.ID)
}

// MOD-DSC-25 A client answers Not applicable with a reason, uploads three files to one
// request, and the receipt lists them with times. The page's whole-form autosave is the
// kit's shape; an unchanged save writes no history row and a changed one writes one.
func TestMODDSC25NotApplicableUploadsReceipt(t *testing.T) {
	k := installed(t)
	matter, setID, first := k.readyRogSet()
	ids := k.questionIDs(matter, setID)
	if len(ids) < 2 {
		t.Fatalf("need two questions, have %d", len(ids))
	}
	second := ids[1]
	k.shareWithClient(matter, setID)
	tok := k.ctx(coretest.ClientRole, matter)
	page := k.want(k.Client.Do("GET", at("/client/sets/"+setID, tok), nil), http.StatusOK).Body
	if !strings.Contains(page, "This does not apply to me") || !strings.Contains(page, `capture="environment"`) || !strings.Contains(page, "Ask your attorney") {
		t.Fatal("the client page lacks Not applicable, the camera upload or Ask your attorney")
	}
	fields := portalForm(t, page, first)
	post := func(f url.Values) coretest.Resp {
		return k.Client.Do("POST", at("/api/sets/"+setID+"/questions/"+first+"/autosave", tok), f, "X-CSRF-Token", "")
	}
	history := func(qid string) int {
		return k.moduleCount(`SELECT COUNT(*) FROM answer_history WHERE question_id = $1`, qid)
	}

	// Not applicable needs a reason.
	f := url.Values{}
	for key, v := range fields {
		f[key] = v
	}
	f.Del("_return")
	f.Set("answer", "")
	f.Set("not_applicable", "true")
	f.Set("not_applicable_reason", " ")
	if r := post(f); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("not applicable without a reason: %d %s", r.Code, r.Body)
	}
	if history(first) != 0 {
		t.Fatal("a refused save wrote history")
	}
	f.Set("not_applicable_reason", "Nobody helped me answer.")
	r := k.want(post(f), http.StatusOK)
	var out map[string]any
	k.decode(r, &out)
	if out["not_applicable"] != true || str(out["status"]) != "done" || str(out["validation_status"]) != "pass" || str(out["saved_at"]) == "" {
		t.Fatalf("not applicable save: %s", r.Body)
	}
	if history(first) != 1 {
		t.Fatalf("history rows %d, want 1", history(first))
	}
	// The same form again changes nothing and writes no row.
	k.want(post(f), http.StatusOK)
	if history(first) != 1 {
		t.Fatal("an unchanged autosave wrote history")
	}
	if k.moduleCount(`SELECT COUNT(*) FROM answer_history WHERE question_id = $1 AND not_applicable_reason = 'Nobody helped me answer.'`, first) != 1 {
		t.Fatal("the history row lacks the reason")
	}
	// Without JavaScript the form comes back to the request on the page.
	withReturn := url.Values{}
	for key, v := range f {
		withReturn[key] = v
	}
	withReturn.Set("_return", fields.Get("_return"))
	back := k.Client.Do("POST", at("/api/sets/"+setID+"/questions/"+first+"/autosave", tok), withReturn, "X-CSRF-Token", "")
	if back.Code != http.StatusSeeOther {
		t.Fatalf("form post: %d %s", back.Code, back.Body)
	}

	// Three statements for one request.
	names := []string{"statement-jan.pdf", "statement-feb.pdf", "statement-mar.pdf"}
	const answerWithFiles = "I kept these three statements."
	k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/questions/"+second+"/autosave", matter,
		map[string]any{"answer": answerWithFiles}), http.StatusOK)
	for _, n := range names {
		r := k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/questions/"+second+"/files", matter,
			&form{fileName: n, data: []byte("%PDF-1.4 synthetic " + n)}), http.StatusCreated)
		var up map[string]any
		k.decode(r, &up)
		if _, err := time.Parse(time.RFC3339, str(up["uploaded_at"])); err != nil {
			t.Fatalf("upload has no time: %s", r.Body)
		}
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM client_uploads WHERE question_id = $1 AND NOT supplement`, second); n != 3 {
		t.Fatalf("client_uploads lists %d files, want 3", n)
	}
	page = k.want(k.Client.Do("GET", at("/client/sets/"+setID, tok), nil), http.StatusOK).Body
	for _, n := range names {
		if !strings.Contains(page, n) {
			t.Errorf("the page doesn't list %s", n)
		}
	}
	if !strings.Contains(page, `data-portal-time="full"`) {
		t.Error("the page lists files without times")
	}

	// The firm sees the reason, and the answer check counts it as answered.
	var view struct {
		Questions []map[string]any `json:"questions"`
	}
	k.decode(k.want(k.do(coretest.ClientRole, "GET", "/api/sets/"+setID+"/client", matter, nil), http.StatusOK), &view)
	if view.Questions[0]["not_applicable"] != true || str(view.Questions[0]["not_applicable_reason"]) != "Nobody helped me answer." {
		t.Fatalf("client view: %#v", view.Questions[0])
	}
	if ups, _ := view.Questions[1]["uploads"].([]any); len(ups) != 3 {
		t.Fatalf("uploads on the second question: %#v", view.Questions[1]["uploads"])
	}
	if view.Questions[1]["answer"] != answerWithFiles {
		t.Fatalf("upload changed the saved answer: %#v", view.Questions[1])
	}

	// Send: the form comes back on the receipt.
	sendFields := url.Values{"context": {tok}, "csrf": {fields.Get("csrf")}, "_return": {"/client/sets/" + setID + "/receipt"}}
	sent := k.Client.Do("POST", at("/api/sets/"+setID+"/submit", tok), sendFields, "X-CSRF-Token", "")
	if sent.Code != http.StatusSeeOther {
		t.Fatalf("send: %d %s", sent.Code, sent.Body)
	}
	var rec struct {
		Submitted   bool   `json:"submitted"`
		SubmittedAt string `json:"submitted_at"`
		Requests    []struct {
			QuestionID          string `json:"question_id"`
			NotApplicable       bool   `json:"not_applicable"`
			NotApplicableReason string `json:"not_applicable_reason"`
			Files               []struct {
				Name       string `json:"name"`
				UploadedAt string `json:"uploaded_at"`
			} `json:"files"`
		} `json:"requests"`
	}
	k.decode(k.want(k.do(coretest.ClientRole, "GET", "/api/sets/"+setID+"/receipt", matter, nil), http.StatusOK), &rec)
	if !rec.Submitted || rec.SubmittedAt == "" || len(rec.Requests) < 2 {
		t.Fatalf("receipt: %+v", rec)
	}
	if !rec.Requests[0].NotApplicable || rec.Requests[0].NotApplicableReason != "Nobody helped me answer." {
		t.Fatalf("receipt first request: %+v", rec.Requests[0])
	}
	if len(rec.Requests[1].Files) != 3 {
		t.Fatalf("receipt files: %+v", rec.Requests[1].Files)
	}
	for i, f := range rec.Requests[1].Files {
		if f.Name != names[i] {
			t.Errorf("receipt file %d is %q, want %q", i, f.Name, names[i])
		}
		if _, err := time.Parse(time.RFC3339, f.UploadedAt); err != nil {
			t.Errorf("receipt file %s has no time: %q", f.Name, f.UploadedAt)
		}
	}
	receipt := k.want(k.Client.Do("GET", at("/client/sets/"+setID+"/receipt", tok), nil), http.StatusOK).Body
	for _, want := range append(names, "Nobody helped me answer.", "Print this receipt", `class="portal receipt`, "data-text-size-control") {
		if !strings.Contains(receipt, want) {
			t.Errorf("the receipt page lacks %q", want)
		}
	}
	var review struct {
		Question map[string]any   `json:"question"`
		Item     map[string]any   `json:"item"`
		History  []map[string]any `json:"history"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID+"/questions/"+first+"/review", matter, nil), http.StatusOK), &review)
	if str(review.Question["not_applicable_reason"]) != "Nobody helped me answer." || review.Item["answered"] != true ||
		len(review.History) == 0 || str(review.History[0]["not_applicable_reason"]) != "Nobody helped me answer." {
		t.Fatalf("firm review omitted the not-applicable answer or history: %+v", review)
	}
	firmPage := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"/review?q="+first, matter, nil), http.StatusOK).Body
	if !strings.Contains(firmPage, "Not applicable: Nobody helped me answer.") {
		t.Fatal("the firm review page omitted the not-applicable reason")
	}
	exported := k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/export", matter, nil), http.StatusCreated)
	var export map[string]any
	k.decode(exported, &export)
	if response := docxText(k.downloadFile(coretest.Attorney, str(export["file_id"]))); !strings.Contains(response, "Not applicable: Nobody helped me answer.") {
		t.Fatalf("the response omitted the not-applicable reason: %s", response)
	}
	// Sent answers are locked (MOD-DSC-08) for the new endpoints too.
	if r := post(f); r.Code != http.StatusConflict {
		t.Fatalf("autosave after send: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+first+"/not-applicable", matter, map[string]any{"not_applicable": false}); r.Code != http.StatusConflict {
		t.Fatalf("not applicable after send: %d %s", r.Code, r.Body)
	}

	// Supplement after service keeps working, and its upload lists as sent after the answers.
	k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/serve", matter, nil), http.StatusOK)
	uploaded := k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/questions/"+second+"/files?supplement=1", matter,
		&form{fileName: "statement-apr.pdf", data: []byte("%PDF-1.4 april")}), http.StatusCreated)
	if k.moduleCount(`SELECT COUNT(*) FROM client_uploads WHERE question_id = $1 AND supplement`, second) != 1 {
		t.Fatal("the supplement upload isn't listed")
	}
	page = k.want(k.Client.Do("GET", at("/client/sets/"+setID, tok), nil), http.StatusOK).Body
	if strings.Contains(page, "statement-apr.pdf") {
		t.Fatal("an unattached upload appeared as a sent supplement")
	}
	k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/supplements", matter,
		map[string]any{"question_id": second, "answer_text": "April too.", "files": []string{str(uploaded.JSON["file_id"])}}), http.StatusCreated)
	page = k.want(k.Client.Do("GET", at("/client/sets/"+setID, tok), nil), http.StatusOK).Body
	if strings.Count(page, `class="portal-file-name">statement-apr.pdf</span>`) != 1 ||
		!strings.Contains(page, "April too.") || !strings.Contains(page, "Add something new to this answer") {
		t.Fatal("the page after service must show the supplement and list its upload once")
	}
}

func TestPortalListsFileOnlySupplementFromMatter(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	k.shareWithClient(matter, setID)
	api := "/api/sets/" + setID
	k.want(k.do(coretest.ClientRole, "POST", api+"/submit", matter, nil), http.StatusOK)
	k.want(k.do(coretest.Attorney, "POST", api+"/serve", matter, nil), http.StatusOK)
	const name = "existing-statement.pdf"
	fileID := k.file(coretest.Attorney, matter, name, []byte("%PDF-1.4 synthetic statement"),
		map[string]any{"shared_with_client": true})
	k.want(k.do(coretest.ClientRole, "POST", api+"/supplements", matter,
		map[string]any{"question_id": qid, "files": []string{fileID}}), http.StatusCreated)
	if n := k.moduleCount(`SELECT COUNT(*) FROM client_uploads WHERE file_id = $1`, fileID); n != 0 {
		t.Fatalf("file-only supplement has %d upload rows, want zero", n)
	}
	var receipt struct {
		Requests []struct {
			QuestionID string `json:"question_id"`
			Files      []struct {
				FileID     string `json:"file_id"`
				Name       string `json:"name"`
				UploadedAt string `json:"uploaded_at"`
				Supplement bool   `json:"supplement"`
			} `json:"files"`
		} `json:"requests"`
	}
	k.decode(k.want(k.do(coretest.ClientRole, "GET", api+"/receipt", matter, nil), http.StatusOK), &receipt)
	found := false
	for _, q := range receipt.Requests {
		if q.QuestionID != qid {
			continue
		}
		if len(q.Files) != 1 || q.Files[0].FileID != fileID || q.Files[0].Name != name || !q.Files[0].Supplement {
			t.Fatalf("supplement files in receipt: %+v", q.Files)
		}
		if _, err := time.Parse(time.RFC3339, q.Files[0].UploadedAt); err != nil {
			t.Fatalf("supplement time: %v", err)
		}
		found = true
	}
	if !found {
		t.Fatal("receipt lacks the supplemented question")
	}
	page := k.want(k.do(coretest.ClientRole, "GET", "/client/sets/"+setID, matter, nil), http.StatusOK).Body
	if !strings.Contains(page, `class="portal-file-name">`+name+`</span>`) || strings.Contains(page, "What you added after sending") {
		t.Fatal("file-only supplement should appear as a document, without an empty text entry")
	}
}

// A client's agent marks a request not applicable and clears it with JSON; typing an
// answer through build 1's endpoint clears the mark.
func TestPortalNotApplicableJSON(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	k.shareWithClient(matter, setID)
	na := "/api/sets/" + setID + "/questions/" + qid + "/not-applicable"
	if r := k.do(coretest.ClientRole, "PUT", na, matter, map[string]any{"not_applicable": true}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("no reason: %d %s", r.Code, r.Body)
	}
	k.want(k.do(coretest.ClientRole, "PUT", na, matter, map[string]any{"not_applicable": true, "reason": "I never had one."}), http.StatusOK)
	if k.moduleCount(`SELECT COUNT(*) FROM questions WHERE id = $1 AND not_applicable_reason = 'I never had one.' AND validation_status = 'pass'`, qid) != 1 {
		t.Fatal("not applicable did not pass the answer check")
	}
	// The kit's JSON autosave shape works too.
	k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/questions/"+qid+"/autosave", matter, map[string]any{
		"answers": map[string]any{"not_applicable_reason": map[string]any{"value": "I never had one, ever."}}}), http.StatusOK)
	if k.moduleCount(`SELECT COUNT(*) FROM questions WHERE id = $1 AND not_applicable_reason = 'I never had one, ever.'`, qid) != 1 {
		t.Fatal("the kit autosave shape did not save the reason")
	}
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{"answer": "Avery Sample, 1 Test Way, Testville MO 65001, 555-0100, owner"}), http.StatusOK)
	if k.moduleCount(`SELECT COUNT(*) FROM questions WHERE id = $1 AND not_applicable_reason IS NULL`, qid) != 1 {
		t.Fatal("a typed answer kept the not applicable mark")
	}
	var list struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(k.want(k.do(coretest.ClientRole, "GET", "/api/client/sets", matter, nil), http.StatusOK), &list)
	if len(list.Data) != 1 || str(list.Data[0]["id"]) != setID {
		t.Fatalf("client sets: %#v", list.Data)
	}
	sets := k.want(k.do(coretest.ClientRole, "GET", "/client/sets", matter, nil), http.StatusOK).Body
	if !strings.Contains(sets, "/client/sets/"+setID) || !strings.Contains(sets, "data-text-size-control") {
		t.Fatal("the client's list doesn't link the shared set")
	}
	// Staff and attorneys reach the same endpoints (MOD-DSC-34).
	k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID+"/receipt", matter, nil), http.StatusOK)
}
