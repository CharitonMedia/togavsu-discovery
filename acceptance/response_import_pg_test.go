package acceptance

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"net/http"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// plainDOCX is a Word document with one paragraph per line, as another firm's word
// processor would write a prior response (no Discovery bookmarks).
func plainDOCX(t *testing.T, lines []string) []byte {
	t.Helper()
	var body strings.Builder
	body.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, l := range lines {
		var esc bytes.Buffer
		_ = xml.EscapeText(&esc, []byte(l))
		body.WriteString(`<w:p><w:r><w:t xml:space="preserve">` + esc.String() + `</w:t></w:r></w:p>`)
	}
	body.WriteString(`</w:body></w:document>`)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   body.String(),
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(data))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// importPreview is previewResponseImport's answer, decoded.
type importPreview struct {
	ID      string `json:"id"`
	Target  string `json:"target"`
	Status  string `json:"status"`
	Matches []struct {
		QuestionID string `json:"question_id"`
		Number     string `json:"number"`
		Imported   string `json:"imported"`
		OnFile     string `json:"on_file"`
		Differs    bool   `json:"differs"`
		Diff       []struct {
			Op   string `json:"op"`
			Text string `json:"text"`
		} `json:"diff"`
	} `json:"matches"`
	Extra struct {
		NotInSet      []string `json:"not_in_set"`
		NotInDocument []string `json:"not_in_document"`
	} `json:"extra"`
}

// MOD-DSC-29 Importing a prior response loads answers by number and highlights the ones
// that differ. The import is a preview first; Load saves the checked answers as firm
// answers marked imported, with history. Once the set is served, an import loads into
// the supplements instead.
func TestMODDSC29ImportPriorResponse(t *testing.T) {
	k := installed(t)
	matter, setID, q1 := k.readyRogSet()
	set := k.getSet(coretest.Staff, matter, setID)
	qs := set["questions"].([]any)
	q2 := str(qs[1].(map[string]any)["id"])
	q3 := str(qs[2].(map[string]any)["id"])
	k.want(k.do(coretest.Staff, "PUT", "/api/sets/"+setID+"/questions/"+q1+"/firm-answer", matter, map[string]any{
		"answer": "Dale Sample, President.",
	}), http.StatusOK)

	prior := plainDOCX(t, []string{
		"DEFENDANT'S ANSWERS TO PLAINTIFF'S FIRST SET OF INTERROGATORIES",
		"INTERROGATORY NO. 1: Identify each person answering or assisting in answering these Interrogatories.",
		"ANSWER: Dale Sample, President.",
		"INTERROGATORY NO. 2: State whether You contend that Plaintiff breached the Supply Agreement.",
		"OBJECTION: Calls for a legal conclusion.",
		"ANSWER: Subject to and without waiving the foregoing objection, Defendant states:",
		"Defendant does not contend Plaintiff breached the Supply Agreement.",
		"INTERROGATORY NO. 3: Identify every business entity.",
		"ANSWER: Sample Holdings LLC.",
		"INTERROGATORY NO. 99: State your favorite color.",
		"ANSWER: Blue.",
		"Respectfully submitted,",
	})
	// Staff upload the prior response; it goes into the matter and comes back as a preview.
	r := k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/response/imports/upload", matter,
		&form{fileName: "prior-answers.docx", data: prior}), http.StatusCreated)
	var pv importPreview
	k.decode(r, &pv)
	if pv.Status != "preview" || pv.Target != "answers" || len(pv.Matches) != 3 {
		t.Fatalf("preview %+v", pv)
	}
	by := map[string]int{}
	for i, m := range pv.Matches {
		by[m.Number] = i
	}
	m1, m2 := pv.Matches[by["1"]], pv.Matches[by["2"]]
	if m1.Differs || m1.Imported != "Dale Sample, President." {
		t.Fatalf("1 should match what's on file: %+v", m1)
	}
	if !m2.Differs || m2.Imported != "Defendant does not contend Plaintiff breached the Supply Agreement." {
		t.Fatalf("2 should differ: %+v", m2)
	}
	added := ""
	for _, p := range m2.Diff {
		if p.Op == "add" {
			added += p.Text
		}
	}
	if !strings.Contains(added, "does not contend") {
		t.Fatalf("2's difference is not highlighted: %+v", m2.Diff)
	}
	if len(pv.Extra.NotInSet) != 1 || pv.Extra.NotInSet[0] != "99" {
		t.Fatalf("not in set %v", pv.Extra.NotInSet)
	}
	// Nothing changed yet.
	if n := k.moduleCount(`SELECT COUNT(*) FROM firm_answers WHERE question_id = ANY($1::text[])`, "{"+q2+","+q3+"}"); n != 0 {
		t.Fatal("the preview changed firm answers")
	}
	// The preview page draws for staff with the highlights.
	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"/response/imports/"+pv.ID, matter, nil), http.StatusOK).Body
	if !strings.Contains(page, "<ins>") || !strings.Contains(page, "Load the checked answers") {
		t.Fatal("the import page lacks the highlights or the Load button")
	}

	// Load only request 2.
	r = k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/response/imports/"+pv.ID+"/load", matter,
		map[string]any{"question_ids": []string{q2}}), http.StatusOK)
	var loaded struct {
		Loaded int `json:"loaded"`
	}
	k.decode(r, &loaded)
	if loaded.Loaded != 1 {
		t.Fatalf("loaded %d", loaded.Loaded)
	}
	if n := k.moduleCount(`
SELECT COUNT(*) FROM firm_answers fa JOIN response_answer_sources src ON src.firm_answer_id = fa.id
 WHERE fa.question_id = $1 AND fa.answer_text = 'Defendant does not contend Plaintiff breached the Supply Agreement.'
   AND src.source = 'imported' AND fa.authored_by = $2`, q2, k.Staff.ID); n != 1 {
		t.Fatal("request 2 was not loaded as an imported firm answer")
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM firm_answers WHERE question_id = $1`, q3); n != 0 {
		t.Fatal("an unchecked answer loaded")
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM firm_answers WHERE question_id = $1`, q1); n != 1 {
		t.Fatal("an answer the same as on file was loaded again")
	}
	if r := k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/response/imports/"+pv.ID+"/load", matter, map[string]any{"all": true}); r.Code != http.StatusConflict {
		t.Fatalf("a second load: %d %s", r.Code, r.Body)
	}
	st := k.responseState(coretest.Staff, matter, setID)
	if st.Preview[1].Answer != "Defendant does not contend Plaintiff breached the Supply Agreement." || st.Preview[1].Source != "firm" {
		t.Fatalf("the response doesn't use the imported answer: %+v", st.Preview[1])
	}

	// A preview made before service cannot be loaded once the set is served, and a preview
	// whose baseline answer changed on file is refused with 409 so newer edits stand.
	r = k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/response/imports/upload", matter,
		&form{fileName: "prior-before-serve.docx", data: prior}), http.StatusCreated)
	var stale importPreview
	k.decode(r, &stale)
	if stale.Target != "answers" {
		t.Fatalf("pre-serve preview target %q", stale.Target)
	}
	r = k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/response/imports/upload", matter,
		&form{fileName: "prior-stale-baseline.docx", data: prior}), http.StatusCreated)
	var staleBaseline importPreview
	k.decode(r, &staleBaseline)
	k.want(k.do(coretest.Staff, "PUT", "/api/sets/"+setID+"/questions/"+q3+"/firm-answer", matter, map[string]any{
		"answer": "Newer manual correction for Q3.",
	}), http.StatusOK)
	if r := k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/response/imports/"+staleBaseline.ID+"/load", matter, map[string]any{"question_ids": []string{q3}}); r.Code != http.StatusConflict {
		t.Fatalf("loading stale baseline preview: %d %s", r.Code, r.Body)
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM firm_answers WHERE question_id = $1 AND answer_text = 'Sample Holdings LLC.'`, q3); n != 0 {
		t.Fatal("stale preview overwrote newer manual firm answer")
	}

	// After service, a supplement imported from a PDF (Doc Tender's Markdown copy) goes
	// into the supplements in the firm's words.
	k.shareWithClient(matter, setID)
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+q1+"/answer", matter, map[string]any{"answer": "Dale Sample."}), http.StatusOK)
	k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/submit", matter, nil), http.StatusOK)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/serve", matter, nil), http.StatusOK)
	if r := k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/response/imports/"+stale.ID+"/load", matter, map[string]any{"all": true}); r.Code != http.StatusConflict {
		t.Fatalf("loading a pre-serve preview after serve: %d %s", r.Code, r.Body)
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM firm_answers WHERE question_id = $1 AND answer_text = 'Sample Holdings LLC.'`, q3); n != 0 {
		t.Fatal("a stale pre-serve preview wrote an original firm answer after service")
	}
	pdf, _ := k.publishMD(coretest.Staff, matter, "supplemental-answers.pdf", strings.Join([]string{
		"# DEFENDANT'S SUPPLEMENTAL ANSWERS",
		"**INTERROGATORY NO. 3:** Identify every business entity.",
		"**SUPPLEMENTAL ANSWER:** Sample Holdings LLC and Sample Freight LLC.",
	}, "\n"))
	r = k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/response/imports", matter, map[string]any{"file_id": pdf}), http.StatusCreated)
	var sv importPreview
	k.decode(r, &sv)
	if sv.Target != "supplements" || len(sv.Matches) != 1 || sv.Matches[0].Imported != "Sample Holdings LLC and Sample Freight LLC." {
		t.Fatalf("supplement preview %+v", sv)
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/response/imports/"+sv.ID+"/load", matter, map[string]any{"all": true}), http.StatusOK)
	if n := k.moduleCount(`SELECT COUNT(*) FROM supplements WHERE question_id = $1 AND firm_text = 'Sample Holdings LLC and Sample Freight LLC.' AND reviewed_at IS NOT NULL`, q3); n != 1 {
		t.Fatal("the imported supplement is not on the supplements list")
	}
	// The supplemental answers export carries it.
	r = k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/export-supplemental", matter, nil), http.StatusCreated)
	var ex map[string]any
	k.decode(r, &ex)
	if !strings.Contains(docxText(k.currentDOCX(coretest.Staff, str(ex["file_id"]))), "Sample Holdings LLC and Sample Freight LLC.") {
		t.Fatal("the supplemental export lacks the imported supplement")
	}
}
