package acceptance

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// rewriteDOCX changes word/document.xml in a DOCX, as an editor save does.
func rewriteDOCX(t *testing.T, docx string, edit func(string) string) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader([]byte(docx)), int64(len(docx)))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		if f.Name == "word/document.xml" {
			b = []byte(edit(string(b)))
		}
		w, _ := zw.Create(f.Name)
		_, _ = w.Write(b)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// currentDOCX downloads a file's newest version.
func (k *kit) currentDOCX(who, fileID string) string {
	k.t.Helper()
	var vs struct {
		Data []struct {
			ID     string `json:"id"`
			Number int    `json:"number"`
		} `json:"data"`
	}
	k.want(k.coreJSON(who, "/api/v1/files/"+fileID+"/versions", &vs), http.StatusOK)
	best, num := "", -1
	for _, v := range vs.Data {
		if v.Number > num {
			best, num = v.ID, v.Number
		}
	}
	dl := k.As(who).Do("GET", "/api/v1/files/"+fileID+"/versions/"+best+"/download", nil)
	if dl.Code != http.StatusOK {
		k.t.Fatalf("download %s: %d %s", fileID, dl.Code, dl.Body)
	}
	return dl.Body
}

// responseState is getResponse, decoded.
type responseState struct {
	Status      string `json:"status"`
	WorkingCopy *struct {
		FileID string `json:"file_id"`
	} `json:"working_copy"`
	EditorPath string `json:"editor_path"`
	ReadBack   []struct {
		Number string `json:"number"`
		Result string `json:"result"`
	} `json:"read_back"`
	SupplementReadBack []struct {
		Number string `json:"number"`
		Result string `json:"result"`
	} `json:"supplemental_read_back"`
	SupplementUnread []string `json:"supplemental_couldnt_read_back"`
	Unread           []string `json:"couldnt_read_back"`
	Preview          []struct {
		Number string `json:"number"`
		Answer string `json:"answer"`
		Source string `json:"source"`
	} `json:"preview"`
}

func (k *kit) responseState(who, matter, setID string) responseState {
	k.t.Helper()
	var st responseState
	k.decode(k.want(k.do(who, "GET", "/api/sets/"+setID+"/response", matter, nil), http.StatusOK), &st)
	return st
}

// MOD-DSC-28 An edit to the response working copy flows back into the firm answer with a
// history row, through the core's file events (a saved version is file.version_created). A firm answer saved after the file
// version stands, and an answer whose place was removed is listed as couldn't read back.
// The working copy is a draft every firm user can open, never attorney-only.
func TestMODDSC28WorkingCopyEditFlowsBack(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	k.want(k.do(coretest.Staff, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/firm-answer", matter, map[string]any{
		"answer": "Firm final answer.",
	}), http.StatusOK)

	// Staff make the response: the export goes into the matter as the working copy.
	r := k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/export", matter, nil), http.StatusCreated)
	var out map[string]any
	k.decode(r, &out)
	fid := str(out["file_id"])
	if fid == "" || str(out["working_copy_id"]) == "" {
		t.Fatalf("export %v", out)
	}
	var f struct {
		AttorneyOnly bool    `json:"attorney_only"`
		Status       *string `json:"status"`
	}
	k.want(k.coreJSON(coretest.Staff, "/api/v1/files/"+fid, &f), http.StatusOK)
	if f.AttorneyOnly || f.Status == nil || *f.Status != "draft" {
		t.Fatalf("working copy should be a draft every firm user can open: %+v", f)
	}
	st := k.responseState(coretest.Staff, matter, setID)
	if st.Status != "working_copy" || st.WorkingCopy == nil || st.WorkingCopy.FileID != fid || st.EditorPath != "/files/"+fid+"/edit" {
		t.Fatalf("response state %+v", st)
	}
	k.DeliverEvents() // the export's own file events read nothing new

	// Edit the first answer in the editor and save a new version.
	body := k.currentDOCX(coretest.Staff, fid)
	edited := rewriteDOCX(t, body, func(doc string) string {
		if !strings.Contains(doc, ">Firm final answer.<") {
			t.Fatalf("exported answer not found:\n%s", doc)
		}
		return strings.Replace(doc, ">Firm final answer.<", ">Firm answer, edited in the document.<", 1)
	})
	k.version(coretest.Attorney, fid, "", "set-responses.docx", edited)
	k.DeliverEvents()

	if n := k.moduleCount(`SELECT COUNT(*) FROM received_events WHERE action = 'file.updated' AND record_id = $1 AND status = 'done'`, fid); n < 1 {
		t.Fatal("file.updated for the working copy was not handled")
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM firm_answers WHERE question_id = $1`, qid); n != 2 {
		t.Fatalf("firm answer versions = %d, want 2 (a history row for the edit)", n)
	}
	if n := k.moduleCount(`
SELECT COUNT(*) FROM firm_answers fa JOIN response_answer_sources src ON src.firm_answer_id = fa.id
 WHERE fa.question_id = $1 AND fa.version_number = 2 AND fa.answer_text = 'Firm answer, edited in the document.'
   AND src.source = 'document' AND src.file_id = $2 AND src.edited_by = $3`, qid, fid, k.Attorney.ID); n != 1 {
		t.Fatal("the edit was not saved as a firm answer marked edited in the document by its editor")
	}
	st = k.responseState(coretest.Staff, matter, setID)
	if st.Preview[0].Answer != "Firm answer, edited in the document." || st.Preview[0].Source != "firm" || st.ReadBack[0].Result != "saved" {
		t.Fatalf("after read back: %+v", st)
	}
	// The next export carries the edit.
	if !strings.Contains(docxText(k.currentDOCX(coretest.Staff, fid)), "Firm answer, edited in the document.") {
		t.Fatal("the saved version lost the edit")
	}

	// An earlier document read-back whose processing finished after a newer version's
	// timestamp must not block the newer document version from loading.
	if _, err := k.ModuleDB("discovery").Exec(`
UPDATE firm_answers SET created_at = now() + interval '1 hour'
 WHERE question_id = $1 AND version_number = 2`, qid); err != nil {
		t.Fatal(err)
	}
	body = k.currentDOCX(coretest.Staff, fid)
	v3 := rewriteDOCX(t, body, func(doc string) string {
		return strings.Replace(doc, ">Firm answer, edited in the document.<", ">Version three edit.<", 1)
	})
	k.version(coretest.Attorney, fid, "", "set-responses.docx", v3)
	k.DeliverEvents()
	if n := k.moduleCount(`SELECT COUNT(*) FROM firm_answers WHERE question_id = $1 AND version_number = 3 AND answer_text = 'Version three edit.'`, qid); n != 1 {
		t.Fatal("newer document version was blocked by an earlier document read-back's timestamp")
	}

	// A firm answer saved after a version stands: the version's edit is reported, not loaded.
	body = k.currentDOCX(coretest.Staff, fid)
	later := rewriteDOCX(t, body, func(doc string) string {
		return strings.Replace(doc, ">Version three edit.<", ">An older edit.<", 1)
	})
	k.version(coretest.Attorney, fid, "", "set-responses.docx", later)
	k.want(k.do(coretest.Staff, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/firm-answer", matter, map[string]any{
		"answer": "Newer firm answer from review.",
	}), http.StatusOK)
	k.DeliverEvents()
	if n := k.moduleCount(`SELECT COUNT(*) FROM firm_answers WHERE question_id = $1 AND answer_text = 'An older edit.'`, qid); n != 0 {
		t.Fatal("a document edit overwrote a newer firm answer")
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM response_copy_answers WHERE question_id = $1 AND result = 'kept_newer'`, qid); n != 1 {
		t.Fatal("the kept newer firm answer is not reported")
	}

	// An answer whose bookmark is removed is left alone and listed as couldn't read back.
	body = k.currentDOCX(coretest.Staff, fid)
	broken := rewriteDOCX(t, body, func(doc string) string {
		return regexp.MustCompile(`<w:bookmarkStart w:id="\d+" w:name="dsc_a_1"/>`).ReplaceAllString(doc, "")
	})
	k.version(coretest.Attorney, fid, "", "set-responses.docx", broken)
	k.DeliverEvents()
	st = k.responseState(coretest.Staff, matter, setID)
	if len(st.Unread) != 1 || st.Unread[0] != "1" {
		t.Fatalf("couldn't read back list %v", st.Unread)
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM firm_answers WHERE question_id = $1`, qid); n != 4 {
		t.Fatalf("an unreadable answer changed the firm answers: %d versions", n)
	}

	// The response page draws for staff, with the status and the Open in the editor button.
	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"/response", matter, nil), http.StatusOK).Body
	for _, want := range []string{"Working copy in the matter", `data-editor-file="` + fid + `"`, "Couldn&#39;t read back", "Make final PDF"} {
		if !strings.Contains(page, want) {
			t.Fatalf("response page lacks %q", want)
		}
	}
	// Read the document again on demand.
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/response/read-back", matter, map[string]any{}), http.StatusOK)

	// Editing the working copy after a final PDF was made invalidates the stale final PDF.
	pdfID := k.file(coretest.Staff, matter, "final-response.pdf", minimalPDF(), nil)
	if _, err := k.ModuleDB("discovery").Exec(`
UPDATE response_copies SET final_pdf_file_id = $2, final_pdf_at = now()
 WHERE file_id = $1`, fid, pdfID); err != nil {
		t.Fatal(err)
	}
	if st := k.responseState(coretest.Staff, matter, setID); st.Status != "final_pdf" {
		t.Fatalf("expected final_pdf before new edit, got %+v", st)
	}
	// Re-reading the same version keeps the final PDF intact.
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/response/read-back", matter, map[string]any{}), http.StatusOK)
	if st := k.responseState(coretest.Staff, matter, setID); st.Status != "final_pdf" {
		t.Fatalf("re-reading same version cleared final_pdf: %+v", st)
	}
	// Saving a new version of the working copy clears the stale final PDF.
	k.version(coretest.Attorney, fid, "", "set-responses.docx", v3)
	k.DeliverEvents()
	if st := k.responseState(coretest.Staff, matter, setID); st.Status != "working_copy" {
		t.Fatalf("new working copy version did not invalidate final_pdf: %+v", st)
	}

	// Supplemental working copy read-back preserves a newer manual supplement edit.
	k.shareWithClient(matter, setID)
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{"answer": "Client base."}), http.StatusOK)
	k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/submit", matter, nil), http.StatusOK)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/serve", matter, nil), http.StatusOK)
	var sup map[string]any
	k.decode(k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/supplements", matter, map[string]any{
		"question_id": qid, "answer_text": "Original supplement text.",
	}), http.StatusCreated), &sup)
	supID := str(sup["id"])
	var supExp map[string]any
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/export-supplemental", matter, nil), http.StatusCreated), &supExp)
	supFID := str(supExp["file_id"])
	k.DeliverEvents()
	supDoc := k.currentDOCX(coretest.Staff, supFID)
	supEdited := rewriteDOCX(t, supDoc, func(doc string) string {
		return strings.Replace(doc, ">Original supplement text.<", ">Older supplemental doc edit.<", 1)
	})
	k.version(coretest.Attorney, supFID, "", "supplemental-answers.docx", supEdited)
	k.want(k.do(coretest.Staff, "PATCH", "/api/sets/"+setID+"/supplements/"+supID, matter, map[string]any{
		"firm_text": "Newer manual supplement edit.",
	}), http.StatusOK)
	k.DeliverEvents()
	if n := k.moduleCount(`SELECT COUNT(*) FROM supplements WHERE id = $1 AND firm_text = 'Newer manual supplement edit.'`, supID); n != 1 {
		t.Fatal("older supplemental document edit overwrote newer manual supplement edit")
	}
	st = k.responseState(coretest.Staff, matter, setID)
	if len(st.SupplementReadBack) != 1 || st.SupplementReadBack[0].Result != "kept_newer" {
		t.Fatalf("supplemental read-back state missing conflict: %+v", st.SupplementReadBack)
	}
	supPage := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"/response", matter, nil), http.StatusOK).Body
	if !strings.Contains(supPage, "Supplemental answers working copy") || !strings.Contains(supPage, "Kept the newer firm answer") {
		t.Fatal("response page does not display supplemental read-back conflict")
	}
}
