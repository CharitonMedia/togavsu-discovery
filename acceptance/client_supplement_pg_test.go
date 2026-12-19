package acceptance

import (
	"html"
	"net/http"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// A client reaches only the requests-received sets the firm shared with them.
func TestClientOnlySharedSets(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	ans := "/api/sets/" + setID + "/questions/" + qid + "/answer"
	if r := k.do(coretest.ClientRole, "PUT", ans, matter, map[string]any{"answer": "before share"}); r.Code != http.StatusNotFound {
		t.Fatalf("unshared answer: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/submit", matter, nil); r.Code != http.StatusNotFound {
		t.Fatalf("unshared submit: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.ClientRole, "GET", "/client/sets/"+setID, matter, nil); r.Code != http.StatusNotFound {
		t.Fatalf("unshared client page: %d", r.Code)
	}
	// Answers received are the firm's work and never the client's.
	fid, _ := k.publishMD(coretest.Attorney, matter, "answers-x.pdf", k.fixture("answers-1.md"))
	recv := k.startSet(coretest.Attorney, matter, fid, "answers_received")
	if r := k.do(coretest.ClientRole, "GET", "/client/sets/"+str(recv["id"]), matter, nil); r.Code != http.StatusNotFound {
		t.Fatalf("answers received client page: %d", r.Code)
	}
	k.shareWithClient(matter, setID)
	k.want(k.do(coretest.ClientRole, "PUT", ans, matter, map[string]any{"answer": "after share"}), http.StatusOK)
	k.want(k.do(coretest.ClientRole, "GET", "/client/sets/"+setID, matter, nil), http.StatusOK)
}

// A client's upload joins the answer, comes in unreviewed for producibility, and an
// upload-only answer lists the documents produced in the export.
func TestClientUploadUnreviewedAndListed(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	k.shareWithClient(matter, setID)
	r := k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/questions/"+qid+"/files", matter,
		&form{fileName: "delivery-tickets.pdf", data: []byte("%PDF-1.4 synthetic ticket")}), http.StatusCreated)
	var up map[string]any
	k.decode(r, &up)
	fileID := str(up["file_id"])
	if fileID == "" {
		t.Fatalf("upload: %s", r.Body)
	}
	if k.moduleCount(`SELECT COUNT(*) FROM file_producibility WHERE file_id = $1 AND status = 'unreviewed'`, fileID) != 1 {
		t.Fatal("client upload not listed as unreviewed")
	}
	got := k.getSet(coretest.Attorney, matter, setID)
	q := got["questions"].([]any)[0].(map[string]any)
	if !strings.Contains(str(q["client_answer_files"]), fileID) && k.moduleCount(`SELECT COUNT(*) FROM questions WHERE id = $1 AND client_answer_files::text LIKE '%'||$2||'%'`, qid, fileID) != 1 {
		t.Fatalf("upload not on the answer: %#v", q)
	}
	// It can be marked producible like any file.
	k.want(k.do(coretest.Admin, "PUT", "/api/matters/"+matter+"/producibility/"+fileID, matter, map[string]any{"status": "discoverable"}), http.StatusOK)
	// A file on another matter cannot be attached.
	other := k.world()
	foreign := k.file(coretest.Attorney, other.Matter, "other.pdf", []byte("%PDF-1.4 other"), nil)
	if r := k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{
		"answer": "", "files": []string{foreign}}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("foreign file: %d %s", r.Code, r.Body)
	}
	r = k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/export", matter, nil), http.StatusCreated)
	var ex map[string]any
	k.decode(r, &ex)
	text := docxText(k.downloadFile(coretest.Attorney, str(ex["file_id"])))
	if !strings.Contains(text, "Documents produced: delivery-tickets.pdf.") {
		t.Fatalf("export does not list the upload:\n%s", text)
	}
}

// Supplement after service: the client adds one, the flag goes up, staff review it and
// the flag clears, and the Supplemental Answers export carries the firm's version.
func TestSupplementFlow(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	k.shareWithClient(matter, setID)
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{"answer": "Avery Sample."}), http.StatusOK)
	k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/submit", matter, nil), http.StatusOK)
	sup := map[string]any{"question_id": qid, "answer_text": "Also Riley Placeholder, 2 Example Street."}
	if r := k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/supplements", matter, sup); r.Code != http.StatusConflict {
		t.Fatalf("supplement before service: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/export-supplemental", matter, nil); r.Code != http.StatusConflict {
		t.Fatalf("supplemental export with none: %d %s", r.Code, r.Body)
	}
	k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/serve", matter, nil), http.StatusOK)
	r := k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/supplements", matter, sup), http.StatusCreated)
	var created map[string]any
	k.decode(r, &created)
	supID := str(created["id"])
	flags := func() []string {
		var fl struct {
			Flags []string `json:"flags"`
		}
		k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/matters/"+matter+"/flags", matter, nil), http.StatusOK), &fl)
		return fl.Flags
	}
	hasSupFlag := func() bool {
		for _, f := range flags() {
			if strings.Contains(f, "supplement: review") {
				return true
			}
		}
		return false
	}
	if !hasSupFlag() {
		t.Fatalf("no supplement flag: %v", flags())
	}
	// The client sees their own supplement but not the firm's notes.
	var list struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(k.want(k.do(coretest.ClientRole, "GET", "/api/sets/"+setID+"/supplements", matter, nil), http.StatusOK), &list)
	if len(list.Data) != 1 || str(list.Data[0]["answer_text"]) != str(sup["answer_text"]) {
		t.Fatalf("client list: %#v", list.Data)
	}
	if r := k.do(coretest.ClientRole, "PATCH", "/api/sets/"+setID+"/supplements/"+supID, matter, map[string]any{"reviewed": true}); r.Code == http.StatusOK {
		t.Fatal("a client marked a supplement reviewed")
	}
	k.want(k.do(coretest.Attorney, "PATCH", "/api/sets/"+setID+"/supplements/"+supID, matter, map[string]any{
		"firm_text": "Riley Placeholder, 2 Example Street, Testcounty.", "firm_notes": "checked", "reviewed": true}), http.StatusOK)
	if hasSupFlag() {
		t.Fatalf("supplement flag still up: %v", flags())
	}
	r = k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/export-supplemental", matter, nil), http.StatusCreated)
	var ex map[string]any
	k.decode(r, &ex)
	text := docxText(k.downloadFile(coretest.Attorney, str(ex["file_id"])))
	if !strings.Contains(text, "Supplemental Answers and Responses") || !strings.Contains(text, "SUPPLEMENTAL ANSWER:") ||
		!strings.Contains(text, "Riley Placeholder, 2 Example Street, Testcounty.") || strings.Contains(text, "Avery Sample.") {
		t.Fatalf("supplemental export:\n%s", text)
	}
	// The original answer is untouched.
	if k.moduleCount(`SELECT COUNT(*) FROM questions WHERE id = $1 AND client_answer = 'Avery Sample.'`, qid) != 1 {
		t.Fatal("supplement changed the original answer")
	}
}

// The client form and the final PDF come from the core's conversion, so text wraps the
// way the document does; nothing is drawn by hand.
func TestPDFsThroughCoreConversion(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	before := len(k.Converter.Calls())
	r := k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/client-form", matter, nil), http.StatusCreated)
	var out map[string]any
	k.decode(r, &out)
	if str(out["file_id"]) == "" || str(out["source_file_id"]) == "" {
		t.Fatalf("client form: %s", r.Body)
	}
	calls := k.Converter.Calls()
	if len(calls) != before+1 || calls[len(calls)-1].To != "pdf" {
		t.Fatalf("conversion calls: %#v", calls)
	}
	// The form sent for conversion carries every question in full.
	got := k.getSet(coretest.Attorney, matter, setID)
	form := html.UnescapeString(docxText(string(calls[len(calls)-1].Input)))
	for _, q := range got["questions"].([]any) {
		text := str(q.(map[string]any)["exact_text"])
		if !strings.Contains(form, text) {
			t.Fatalf("client form missing question text %q:\n%s", text, form)
		}
	}
	if !strings.Contains(k.downloadFile(coretest.Attorney, str(out["file_id"])), "%PDF") {
		t.Fatal("client form is not a PDF")
	}
	// Staff make the client form too, and open both files: no attorney-only default.
	var staffOut map[string]any
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/client-form", matter, nil), http.StatusCreated), &staffOut)
	for _, id := range []string{str(out["source_file_id"]), str(staffOut["file_id"])} {
		if body := k.downloadFile(coretest.Staff, id); body == "" {
			t.Fatalf("staff can't open client form file %s", id)
		}
	}
	// Make final PDF of a response export.
	k.want(k.do(coretest.Attorney, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/firm-answer", matter, map[string]any{"answer": "Avery Sample."}), http.StatusOK)
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/export", matter, nil), http.StatusCreated), &out)
	exportID := str(out["file_id"])
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/final-pdf", matter, map[string]any{"file_id": exportID}), http.StatusCreated), &out)
	if str(out["source_file_id"]) != exportID || !strings.Contains(k.downloadFile(coretest.Attorney, str(out["file_id"])), "%PDF") {
		t.Fatalf("final pdf: %#v", out)
	}
	// A file on another matter cannot be converted from this set.
	other := k.world()
	foreign := k.file(coretest.Attorney, other.Matter, "x.docx", []byte("PK synthetic"), nil)
	if r := k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/final-pdf", matter, map[string]any{"file_id": foreign}); r.Code != http.StatusNotFound {
		t.Fatalf("foreign final pdf: %d %s", r.Code, r.Body)
	}
}

// A client's agent reads the answer flow as JSON: each question with the client's answer,
// files and answer check, and none of the firm's review notes or objection text. Before
// the set is shared, on answers received, on a walled matter, or without a valid context
// token, it gets nothing.
func TestClientSetJSON(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	path := "/api/sets/" + setID + "/client"
	if r := k.do(coretest.ClientRole, "GET", path, matter, nil); r.Code != http.StatusNotFound {
		t.Fatalf("unshared set: %d %s", r.Code, r.Body)
	}
	fid, _ := k.publishMD(coretest.Attorney, matter, "answers-json.pdf", k.fixture("answers-1.md"))
	recv := k.startSet(coretest.Attorney, matter, fid, "answers_received")
	if r := k.do(coretest.ClientRole, "GET", "/api/sets/"+str(recv["id"])+"/client", matter, nil); r.Code != http.StatusNotFound {
		t.Fatalf("answers received: %d %s", r.Code, r.Body)
	}

	k.shareWithClient(matter, setID)
	k.want(k.do(coretest.Attorney, "PATCH", "/api/sets/"+setID+"/questions/"+qid+"/review", matter, map[string]any{
		"notes": "Firm eyes only note", "objection_text": "Firm objection draft"}), http.StatusOK)
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{
		"answer": "Avery Sample, 1 Example Street."}), http.StatusOK)
	r := k.want(k.do(coretest.ClientRole, "GET", path, matter, nil), http.StatusOK)
	if strings.Contains(r.Body, "Firm eyes only note") || strings.Contains(r.Body, "Firm objection draft") || strings.Contains(r.Body, "review_notes") {
		t.Fatalf("firm review leaked to the client: %s", r.Body)
	}
	var got struct {
		ID        string           `json:"id"`
		Title     string           `json:"title"`
		Submitted bool             `json:"submitted"`
		Questions []map[string]any `json:"questions"`
	}
	k.decode(r, &got)
	if got.ID != setID || got.Title == "" || got.Submitted || len(got.Questions) == 0 {
		t.Fatalf("client set: %s", r.Body)
	}
	q := got.Questions[0]
	if str(q["id"]) != qid || str(q["answer"]) != "Avery Sample, 1 Example Street." || str(q["exact_text"]) == "" ||
		str(q["validation_status"]) == "" || q["answer_files"] == nil {
		t.Fatalf("first question: %#v", q)
	}
	// The firm reads the same view.
	k.want(k.do(coretest.Attorney, "GET", path, matter, nil), http.StatusOK)

	// No context token, or one the core does not know, reads nothing.
	client := k.As(coretest.ClientRole)
	for _, tok := range []string{"", "not-a-context-token"} {
		if r := k.doTok(client, tok, "GET", path, nil); r.Code == http.StatusOK {
			t.Fatalf("context token %q: %d %s", tok, r.Code, r.Body)
		}
	}

	// A shared set on a walled matter stays out of reach of anyone off the wall.
	walled := k.Walled
	k.Wall(walled, k.Attorney)
	wfid, _ := k.publishMD(coretest.Attorney, walled, "wall-client.pdf", k.fixture("served-1-rogs-only.md"))
	wset := str(k.startSet(coretest.Attorney, walled, wfid, "requests_received")["id"])
	k.shareWithClient(walled, wset)
	for _, who := range []string{coretest.ClientRole, coretest.Staff} {
		if r := k.do(who, "GET", "/api/sets/"+wset+"/client", matter, nil); r.Code != http.StatusNotFound {
			t.Fatalf("%s on a walled set: %d %s", who, r.Code, r.Body)
		}
	}
}
