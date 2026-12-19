package acceptance

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// MOD-DSC-26 An objected request is locked on the client side and shows the reason in
// plain words, never the firm's legal objection text.
func TestMODDSC26ObjectedRequestLocked(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	legal := "Defendant objects to this interrogatory as overbroad and unduly burdensome."
	k.want(k.do(coretest.Staff, "PATCH", "/api/sets/"+setID+"/questions/"+qid+"/review", matter, map[string]any{"objection_text": legal}), http.StatusOK)
	k.shareWithClient(matter, setID)
	tok := k.ctx(coretest.ClientRole, matter)
	page := k.want(k.Client.Do("GET", at("/client/sets/"+setID, tok), nil), http.StatusOK).Body
	if strings.Contains(page, legal) || strings.Contains(page, "Defendant objects") {
		t.Fatal("the client sees the legal objection text")
	}
	for _, want := range []string{"Your lawyer&#39;s office will handle this one.", "It asks for more than the case needs.", "more work than the case calls for"} {
		if !strings.Contains(page, want) {
			t.Errorf("the client page lacks %q", want)
		}
	}
	if strings.Contains(page, "/questions/"+qid+"/autosave") {
		t.Fatal("the objected request still has an answer box")
	}
	for _, r := range []coretest.Resp{
		k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/questions/"+qid+"/autosave", matter, map[string]any{"answer": "Trying anyway"}),
		k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{"answer": "Trying anyway"}),
		k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/not-applicable", matter, map[string]any{"not_applicable": true, "reason": "x"}),
		k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/questions/"+qid+"/files", matter, &form{fileName: "x.pdf", data: []byte("%PDF-1.4 x")}),
	} {
		if r.Code != http.StatusConflict || !strings.Contains(r.Body, "Your lawyer's office will handle this question.") {
			t.Fatalf("a client change on an objected request: %d %s", r.Code, r.Body)
		}
	}
	var view struct {
		Questions []map[string]any `json:"questions"`
	}
	r := k.want(k.do(coretest.ClientRole, "GET", "/api/sets/"+setID+"/client", matter, nil), http.StatusOK)
	k.decode(r, &view)
	if view.Questions[0]["objected"] != true || !strings.Contains(str(view.Questions[0]["objected_reason"]), "more than the case needs") || strings.Contains(r.Body, legal) {
		t.Fatalf("client JSON for an objected request: %#v", view.Questions[0])
	}
	// Staff still work on it: the lock is the client's.
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/questions/"+qid+"/autosave", matter, map[string]any{"answer": "Firm note for the record"}), http.StatusOK)

	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/no-objections", matter, map[string]any{"no_objections": true}), http.StatusOK)
	page = k.want(k.Client.Do("GET", at("/client/sets/"+setID, tok), nil), http.StatusOK).Body
	if !strings.Contains(page, "/questions/"+qid+"/autosave") || strings.Contains(page, legal) {
		t.Fatal("the switch should open the answer box while keeping the prior objection private")
	}
	r = k.want(k.do(coretest.ClientRole, "GET", "/api/sets/"+setID+"/client", matter, nil), http.StatusOK)
	k.decode(r, &view)
	if view.Questions[0]["objected"] == true || strings.Contains(r.Body, legal) {
		t.Fatal("the client API still reports an objection with the switch enabled")
	}
	k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/questions/"+qid+"/autosave", matter,
		map[string]any{"answer": "Avery Sample, 1 Test Lane, Testcounty"}), http.StatusOK)
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter,
		map[string]any{"answer": "Avery Sample, 2 Test Lane, Testcounty"}), http.StatusOK)

	k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/submit", matter, nil), http.StatusOK)
	k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/serve", matter, nil), http.StatusOK)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/no-objections", matter, map[string]any{"no_objections": false}), http.StatusOK)
	supplement := map[string]any{"question_id": qid, "answer_text": "I also lived on Example Street."}
	r = k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/supplements", matter, supplement), http.StatusConflict)
	if !strings.Contains(r.Body, "Your lawyer's office will handle this question.") {
		t.Fatalf("supplement should be blocked by the objection: %s", r.Body)
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/no-objections", matter, map[string]any{"no_objections": true}), http.StatusOK)
	k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/supplements", matter, supplement), http.StatusCreated)
}

// MOD-DSC-27 Ask your attorney creates a Q&A item and notifies; Reply shows on the
// client's request; Mark done clears it from the inbox.
func TestMODDSC27AskReplyDone(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	k.shareWithClient(matter, setID)
	tok := k.ctx(coretest.ClientRole, matter)
	page := k.want(k.Client.Do("GET", at("/client/sets/"+setID, tok), nil), http.StatusOK).Body
	fields := portalForm(t, page, qid)

	// The page's Ask your attorney form posts and comes back to the request.
	ask := url.Values{"context": {tok}, "csrf": {fields.Get("csrf")}, "_return": {fields.Get("_return")}, "text": {"Does this include my old job?"}}
	r := k.Client.Do("POST", at("/api/sets/"+setID+"/questions/"+qid+"/ask", tok), ask, "X-CSRF-Token", "")
	if r.Code != http.StatusSeeOther {
		t.Fatalf("ask: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/questions/"+qid+"/ask", matter, map[string]any{"text": "  "}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty question: %d %s", r.Code, r.Body)
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM client_questions WHERE question_id = $1 AND done_at IS NULL`, qid); n != 1 {
		t.Fatalf("client_questions has %d open, want 1", n)
	}

	// It notifies the set's notify list (the matter team when the list is empty).
	var notes struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(k.want(k.As(coretest.Attorney).Do("GET", "/api/v1/notifications", nil), http.StatusOK), &notes)
	found := false
	for _, n := range notes.Data {
		if strings.Contains(str(n["kind"]), "client_question") || containsFold(str(n["title"]), "asked a question") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no notification for the client's question: %#v", notes.Data)
	}

	// Staff see it in the inbox, in the matter and across matters.
	var inbox struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/questions?matter_id="+matter, matter, nil), http.StatusOK), &inbox)
	if len(inbox.Data) != 1 || str(inbox.Data[0]["client_text"]) != "Does this include my old job?" {
		t.Fatalf("inbox: %#v", inbox.Data)
	}
	askID := str(inbox.Data[0]["id"])
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/questions", "", nil), http.StatusOK), &inbox)
	if len(inbox.Data) != 1 {
		t.Fatalf("inbox across matters: %#v", inbox.Data)
	}
	html := k.want(k.do(coretest.Staff, "GET", "/questions?matter_id="+matter, matter, nil), http.StatusOK).Body
	for _, want := range []string{"Does this include my old job?", "/api/questions/" + askID + "/reply", "/api/questions/" + askID + "/done", "Print this list", `aria-current="page">Questions from clients<`} {
		if !strings.Contains(html, want) {
			t.Errorf("the inbox page lacks %q", want)
		}
	}
	print := k.want(k.do(coretest.Staff, "GET", "/questions/print?matter_id="+matter, matter, nil), http.StatusOK).Body
	if !strings.Contains(print, "Does this include my old job?") || !strings.Contains(print, `class="receipt portal-print"`) {
		t.Error("the print view lacks the question")
	}
	// A client never reaches the inbox.
	if r := k.do(coretest.ClientRole, "GET", "/api/questions", matter, nil); r.Code != http.StatusNotFound {
		t.Fatalf("client inbox: %d", r.Code)
	}

	// Reply: the client sees it on the request.
	if r := k.do(coretest.Staff, "POST", "/api/questions/"+askID+"/reply", matter, map[string]any{"reply": ""}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty reply: %d %s", r.Code, r.Body)
	}
	k.want(k.do(coretest.Staff, "POST", "/api/questions/"+askID+"/reply", matter, map[string]any{"reply": "Yes, list every job since 2020."}), http.StatusOK)
	questions := k.questionIDs(matter, setID)
	if len(questions) < 2 {
		t.Fatalf("need two questions to merge, have %d", len(questions))
	}
	var merged struct {
		ID string `json:"id"`
	}
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/questions/merge", matter,
		map[string]any{"question_ids": []string{qid, questions[1]}}), http.StatusOK), &merged)
	page = k.want(k.Client.Do("GET", at("/client/sets/"+setID, tok), nil), http.StatusOK).Body
	if !strings.Contains(page, "Yes, list every job since 2020.") || !strings.Contains(page, "Your lawyer's office replied") {
		t.Fatal("the reply doesn't show on the client's request")
	}
	var mine struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(k.want(k.do(coretest.ClientRole, "GET", "/api/sets/"+setID+"/asks", matter, nil), http.StatusOK), &mine)
	if len(mine.Data) != 1 || str(mine.Data[0]["reply_text"]) != "Yes, list every job since 2020." || mine.Data[0]["replied_by"] != nil {
		t.Fatalf("client's questions: %#v", mine.Data)
	}
	if merged.ID == "" || str(mine.Data[0]["id"]) != askID || str(mine.Data[0]["question_id"]) != merged.ID {
		t.Fatalf("Q&A was not moved to merged request %q: %#v", merged.ID, mine.Data)
	}

	// Mark done clears it from the open inbox; the reply stays on the request.
	k.want(k.do(coretest.Staff, "POST", "/api/questions/"+askID+"/done", matter, nil), http.StatusOK)
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/questions?matter_id="+matter, matter, nil), http.StatusOK), &inbox)
	if len(inbox.Data) != 0 {
		t.Fatalf("done question still open: %#v", inbox.Data)
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/questions?matter_id="+matter+"&status=done", matter, nil), http.StatusOK), &inbox)
	if len(inbox.Data) != 1 || inbox.Data[0]["done_at"] == nil {
		t.Fatalf("done list: %#v", inbox.Data)
	}
	for _, who := range []string{coretest.ClientRole, coretest.Staff} {
		var embedded struct {
			Questions []struct {
				ID   string           `json:"id"`
				Asks []map[string]any `json:"asks"`
			} `json:"questions"`
		}
		k.decode(k.want(k.do(who, "GET", "/api/sets/"+setID+"/client", matter, nil), http.StatusOK), &embedded)
		var asks []map[string]any
		for _, q := range embedded.Questions {
			if q.ID == merged.ID {
				asks = q.Asks
				break
			}
		}
		if len(asks) != 1 || str(asks[0]["id"]) != askID || str(asks[0]["reply_text"]) != "Yes, list every job since 2020." ||
			asks[0]["replied_at"] == nil || asks[0]["done_at"] == nil {
			t.Fatalf("%s embedded Q&A: %#v", who, asks)
		}
		for _, key := range []string{"replied_by", "done_by"} {
			value, present := asks[0][key]
			if (who == coretest.ClientRole && present) || (who == coretest.Staff && str(value) == "") {
				t.Errorf("%s embedded Q&A has %s=%v (present=%t)", who, key, value, present)
			}
		}
	}
	html = k.want(k.do(coretest.Staff, "GET", "/questions?matter_id="+matter, matter, nil), http.StatusOK).Body
	if strings.Contains(html, "Does this include my old job?") {
		t.Error("a done question is still on the open inbox page")
	}
	if !strings.Contains(k.want(k.Client.Do("GET", at("/client/sets/"+setID, tok), nil), http.StatusOK).Body, "Yes, list every job since 2020.") {
		t.Error("the reply left the client's request after Mark done")
	}

	// A question on a walled matter stays behind the wall.
	walled := k.Walled
	k.Wall(walled, k.Attorney)
	wfid, _ := k.publishMD(coretest.Attorney, walled, "wall-ask.pdf", k.fixture("served-1-rogs-only.md"))
	wset := str(k.startSet(coretest.Attorney, walled, wfid, "requests_received")["id"])
	wq := k.questionIDs(walled, wset)[0]
	k.shareWithClient(walled, wset)
	r = k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+wset+"/questions/"+wq+"/ask", walled, map[string]any{"text": "Walled question"}), http.StatusCreated)
	var wa map[string]any
	k.decode(r, &wa)
	if r := k.do(coretest.Staff, "POST", "/api/questions/"+str(wa["id"])+"/reply", matter, map[string]any{"reply": "x"}); r.Code != http.StatusNotFound {
		t.Fatalf("staff off the wall replied: %d %s", r.Code, r.Body)
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/questions", "", nil), http.StatusOK), &inbox)
	for _, a := range inbox.Data {
		if str(a["client_text"]) == "Walled question" {
			t.Fatal("staff off the wall see a walled question")
		}
	}
}

// MOD-DSC-35 (client side): every client page comes through the core with the phone
// viewport, the client shell's text size control, slice D's stylesheet, and no element
// with a fixed width; the kit's offline queue is served for autosave.
func TestMODDSC35ClientPagesFitPhone(t *testing.T) {
	k := installed(t)
	matter, setID, _ := k.readyRogSet()
	k.shareWithClient(matter, setID)
	tok := k.ctx(coretest.ClientRole, matter)
	for _, p := range []string{"/client/sets", "/client/sets/" + setID, "/client/sets/" + setID + "/receipt"} {
		body := k.want(k.Client.Do("GET", at(p, tok), nil), http.StatusOK).Body
		for _, want := range []string{`name="viewport" content="width=device-width, initial-scale=1"`, "data-text-size-control", "/static/portal.css", `class="client-root"`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q", p, want)
			}
		}
		if strings.Contains(body, " width=\"") || strings.Contains(body, " style=") {
			t.Errorf("%s has a fixed width or an inline style", p)
		}
	}
	if css := k.want(k.do(coretest.ClientRole, "GET", "/static/portal.css", "", nil), http.StatusOK).Body; !strings.Contains(css, ".portal-drop") {
		t.Error("portal.css isn't served")
	}
	if js := k.want(k.do(coretest.ClientRole, "GET", "/static/forms-offline.js", "", nil), http.StatusOK).Body; !strings.Contains(js, "TogavsuFormsOffline") {
		t.Error("the kit's offline queue isn't served")
	}
}
