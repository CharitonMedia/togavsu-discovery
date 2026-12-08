package acceptance

import (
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
