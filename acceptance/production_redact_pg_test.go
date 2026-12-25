package acceptance

import (
	"net/http"
	"strings"
	"testing"

	discovery "github.com/CharitonMedia/togavsu-discovery"
	"github.com/CharitonMedia/togavsu-discovery/internal/pdffixture"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// Redaction before production on the real core: a file marked Needs redaction never goes
// out without a chosen copy, in a production or as an exhibit.

const (
	originalText = "Original Unredacted Text"
	copyText     = "Redacted Copy Text"
)

func textPDF(text string) []byte { return pdffixture.Build(pdffixture.Embedded(text)) }

func (k *kit) markDiscoverable(matter string, files ...string) {
	k.t.Helper()
	k.want(k.do(coretest.Admin, "POST", "/api/matters/"+matter+"/producibility/bulk", matter, map[string]any{"file_ids": files, "status": "discoverable"}), http.StatusOK)
}

func (k *kit) needsRedaction(matter, file string) {
	k.t.Helper()
	k.want(k.do(coretest.Staff, "POST", "/api/matters/"+matter+"/files/"+file+"/needs-redaction", matter, nil), http.StatusOK)
}

func (k *kit) chooseCopy(who, matter, file, redacted string) coretest.Resp {
	k.t.Helper()
	return k.do(who, "POST", "/api/matters/"+matter+"/files/"+file+"/redacted-copy", matter, map[string]any{"redacted_file_id": redacted})
}

func (k *kit) produce(matter string, files ...string) coretest.Resp {
	k.t.Helper()
	return k.do(coretest.Staff, "POST", "/api/matters/"+matter+"/productions", matter, map[string]any{"name": "Redaction test", "bates_prefix": "RD", "file_ids": files})
}

// matterFiles is how many live files the matter has in the core.
func (k *kit) matterFiles(matter string) int {
	k.t.Helper()
	var out struct {
		Data []map[string]any `json:"data"`
	}
	k.want(k.coreJSON(coretest.Attorney, "/api/v1/files?matter_id="+matter, &out), http.StatusOK)
	return len(out.Data)
}

func (k *kit) trash(file string) {
	k.t.Helper()
	k.As(coretest.Attorney).Must(http.StatusOK, "POST", "/api/v1/files/"+file+"/trash", map[string]any{})
}

// refused fails the test unless r is a 422 that says want.
func (k *kit) refused(r coretest.Resp, want ...string) {
	k.t.Helper()
	k.want(r, http.StatusUnprocessableEntity)
	for _, w := range want {
		if !strings.Contains(r.Body, w) {
			k.t.Fatalf("the refusal lacks %q: %s", w, r.Body)
		}
	}
}

// goesOut is what the file lists say a production would send for file.
func (k *kit) goesOut(matter, file string) map[string]any {
	k.t.Helper()
	var out struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/matters/"+matter+"/production-files?show=all", matter, nil), http.StatusOK), &out)
	for _, f := range out.Data {
		if str(f["file_id"]) == file {
			return f
		}
	}
	k.t.Fatalf("file %s is not listed: %#v", file, out)
	return nil
}

// copyAttorneyOnly fails the test unless the stamped copy carries the attorney-only setting
// as want. Attorney-only means firm only in the core: attorneys and staff open the copy
// either way and read the flag on it, and the module reading as itself, with no person
// behind the call, opens the copy only when the flag is off.
func (k *kit) copyAttorneyOnly(file string, want bool) {
	k.t.Helper()
	for _, who := range []string{coretest.Attorney, coretest.Staff} {
		r := k.As(who).Do("GET", "/api/v1/files/"+file, nil)
		if r.Code != http.StatusOK {
			k.t.Fatalf("%s can't open the stamped copy: %d %s", who, r.Code, r.Body)
		}
		if got := r.JSON["attorney_only"] == true; got != want {
			k.t.Fatalf("the stamped copy has attorney_only %v, want %v: %s", got, want, r.Body)
		}
	}
	r := k.ModuleClient(discovery.ID).Do("GET", "/api/v1/files/"+file, nil)
	if want && r.Code != http.StatusNotFound && r.Code != http.StatusForbidden {
		k.t.Fatalf("the module reading as itself opened an attorney-only stamped copy: %d %s", r.Code, r.Body)
	}
	if !want && r.Code != http.StatusOK {
		k.t.Fatalf("the module reading as itself can't open an unrestricted stamped copy: %d %s", r.Code, r.Body)
	}
}

func (k *kit) nothingProduced(matter string, filesBefore int) {
	k.t.Helper()
	if n := k.moduleCount(`SELECT COUNT(*) FROM productions`) + k.moduleCount(`SELECT COUNT(*) FROM production_items`); n != 0 {
		k.t.Fatalf("a refused production left %d rows", n)
	}
	if n := k.matterFiles(matter); n != filesBefore {
		k.t.Fatalf("a refused production changed the matter's files from %d to %d", filesBefore, n)
	}
}

// A marked file with no copy stops the whole production and is named, whether it is
// alone or beside a file that could go out, and nothing is made.
func TestProductionRefusesFileThatNeedsRedaction(t *testing.T) {
	k := installed(t)
	w := k.world()
	marked := k.file(coretest.Attorney, w.Matter, "statement.pdf", textPDF(originalText), nil)
	also := k.file(coretest.Attorney, w.Matter, "tax-return.pdf", textPDF(originalText), nil)
	open := k.file(coretest.Attorney, w.Matter, "lease.pdf", minimalPDF(), nil)
	k.markDiscoverable(w.Matter, marked, also, open)
	k.needsRedaction(w.Matter, marked)
	k.needsRedaction(w.Matter, marked) // marking twice keeps one mark
	k.needsRedaction(w.Matter, also)
	if n := k.moduleCount(`SELECT COUNT(*) FROM redaction_marks WHERE file_id = $1 AND marked_by = $2 AND marked_at IS NOT NULL`, marked, k.Staff.ID); n != 1 {
		t.Fatalf("%d marks record who set it and when, want 1", n)
	}
	before := k.matterFiles(w.Matter)
	k.refused(k.produce(w.Matter, marked), "statement.pdf")
	k.nothingProduced(w.Matter, before)
	k.refused(k.produce(w.Matter, open, marked, also), "statement.pdf", "tax-return.pdf")
	k.nothingProduced(w.Matter, before)

	page := k.want(k.do(coretest.Staff, "GET", "/productions?matter_id="+w.Matter, w.Matter, nil), http.StatusOK).Body
	if !strings.Contains(page, "Needs redaction: choose the redacted copy") || !strings.Contains(page, "Original goes out") {
		t.Error("the productions page doesn't show what goes out for each file")
	}
	// Taking the mark off, through the page's form, lets the original go out.
	action, fields := k.pageForm(page, "/files/"+marked+"/needs-redaction/remove")
	k.want(k.submit(k.As(coretest.Staff), fields.Get("context"), action, fields), http.StatusSeeOther)
	var prod map[string]any
	k.decode(k.want(k.produce(w.Matter, marked), http.StatusCreated), &prod)
	item := prod["items"].([]any)[0].(map[string]any)
	if text := pdfTextBytes(t, []byte(k.downloadFile(coretest.Staff, str(item["stamped_file_id"])))); !strings.Contains(text, originalText) {
		t.Fatalf("the original did not go out: %q", text)
	}
}

// Once a copy is chosen the production stamps the copy, not the original, and the mark
// stays. The newest choice wins. A copy that went to the trash stops the production
// instead of sending the original.
func TestProductionStampsChosenRedactedCopy(t *testing.T) {
	k := installed(t)
	w := k.world()
	original := textPDF(originalText)
	fid := k.file(coretest.Attorney, w.Matter, "statement.pdf", original, nil)
	first := k.file(coretest.Attorney, w.Matter, "first try.pdf", textPDF("First Try Text"), nil)
	copyID := k.file(coretest.Attorney, w.Matter, "statement (redacted).pdf", textPDF(copyText), nil)
	k.markDiscoverable(w.Matter, fid)
	k.needsRedaction(w.Matter, fid)
	k.want(k.chooseCopy(coretest.Staff, w.Matter, fid, first), http.StatusCreated)

	// The second choice goes through the page: the copy button's page, then its form.
	page := k.want(k.do(coretest.Staff, "GET", "/productions?matter_id="+w.Matter+"&copy_for="+fid, w.Matter, nil), http.StatusOK).Body
	if !strings.Contains(page, `<option value="`+copyID+`">`) || strings.Contains(page, `<option value="`+fid+`">`) {
		t.Fatal("the copy form should offer the other PDFs and not the original")
	}
	action, fields := k.pageForm(page, "/files/"+fid+"/redacted-copy")
	fields.Set("redacted_file_id", copyID)
	k.want(k.submit(k.As(coretest.Staff), fields.Get("context"), action, fields), http.StatusSeeOther)
	if n := k.moduleCount(`SELECT COUNT(DISTINCT request_id) FROM redacted_copies WHERE file_id = $1 AND created_by = $2`, fid, k.Staff.ID); n != 2 {
		t.Fatalf("%d recorded choices, want 2", n)
	}
	f := k.goesOut(w.Matter, fid)
	if f["needs_redaction"] != true || str(f["goes_out"]) != "redacted_copy" || str(f["redacted_file_name"]) != "statement (redacted).pdf" {
		t.Fatalf("what goes out %#v", f)
	}

	var prod map[string]any
	k.decode(k.want(k.produce(w.Matter, fid), http.StatusCreated), &prod)
	item := prod["items"].([]any)[0].(map[string]any)
	if str(item["file_id"]) != fid || str(item["redacted_file_id"]) != copyID {
		t.Fatalf("production item %#v", item)
	}
	text := pdfTextBytes(t, []byte(k.downloadFile(coretest.Staff, str(item["stamped_file_id"]))))
	if !strings.Contains(text, copyText) || strings.Contains(text, originalText) || !strings.Contains(text, "RD0001") {
		t.Fatalf("the production did not stamp the redacted copy: %q", text)
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM production_items WHERE file_id = $1 AND source_file_id = $2`, fid, copyID); n != 1 {
		t.Fatal("the production item doesn't record the copy it stamped")
	}
	if k.downloadFile(coretest.Attorney, fid) != string(original) {
		t.Fatal("the original file changed")
	}
	page = k.want(k.do(coretest.Staff, "GET", "/productions?matter_id="+w.Matter+"&show=all", w.Matter, nil), http.StatusOK).Body
	if !strings.Contains(page, "Redacted copy goes out: statement (redacted).pdf") {
		t.Error("the productions page doesn't say the redacted copy goes out")
	}

	k.trash(copyID)
	before := k.moduleCount(`SELECT COUNT(*) FROM productions`)
	k.refused(k.produce(w.Matter, fid), "statement.pdf", "Choose its redacted copy again")
	// Taking the mark off doesn't bring the original back while a chosen copy is gone.
	k.want(k.do(coretest.Staff, "POST", "/api/matters/"+w.Matter+"/files/"+fid+"/needs-redaction/remove", w.Matter, nil), http.StatusOK)
	k.refused(k.produce(w.Matter, fid), "Choose its redacted copy again")
	if n := k.moduleCount(`SELECT COUNT(*) FROM productions`); n != before {
		t.Fatalf("a trashed copy left %d productions, want %d", n, before)
	}
	if got := str(k.goesOut(w.Matter, fid)["goes_out"]); got != "needs_redaction" {
		t.Fatalf("a trashed copy reads as %q", got)
	}
}

// An exhibit stamp follows the same rule, and keeps the attorney-only setting when the
// original or the copy has it.
func TestExhibitStampFollowsRedaction(t *testing.T) {
	k := installed(t)
	w := k.world()
	fid := k.file(coretest.Attorney, w.Matter, "photo-log.pdf", textPDF(originalText), nil)
	copyID := k.file(coretest.Attorney, w.Matter, "photo-log (redacted).pdf", textPDF(copyText), nil)
	hidden := k.file(coretest.Attorney, w.Matter, "photo-log (attorney).pdf", textPDF(copyText), map[string]any{"attorney_only": true})
	var asg map[string]any
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/exhibits", w.Matter, map[string]any{"file_id": fid}), http.StatusCreated), &asg)
	stamp := "/api/matters/" + w.Matter + "/exhibits/" + str(asg["id"]) + "/stamp"
	k.needsRedaction(w.Matter, fid)
	before := k.matterFiles(w.Matter)
	k.refused(k.do(coretest.Staff, "POST", stamp, w.Matter, nil), "photo-log.pdf")
	if n := k.matterFiles(w.Matter); n != before {
		t.Fatalf("a refused stamp left %d files, want %d", n, before)
	}

	k.want(k.chooseCopy(coretest.Staff, w.Matter, fid, copyID), http.StatusCreated)
	var out map[string]any
	k.decode(k.want(k.do(coretest.Staff, "POST", stamp, w.Matter, nil), http.StatusOK), &out)
	text := pdfTextBytes(t, []byte(k.downloadFile(coretest.Staff, str(out["stamped_file_id"]))))
	if !strings.Contains(text, copyText) || strings.Contains(text, originalText) || !strings.Contains(text, "EXHIBIT") {
		t.Fatalf("the exhibit did not stamp the redacted copy: %q", text)
	}
	if str(out["redacted_file_id"]) != copyID || str(out["original_file_id"]) != fid {
		t.Fatalf("stamp answer %#v", out)
	}
	k.copyAttorneyOnly(str(out["stamped_file_id"]), false)

	// Staff read attorney-only files as attorneys do, so staff choose and stamp this copy.
	k.want(k.chooseCopy(coretest.Staff, w.Matter, fid, hidden), http.StatusCreated)
	k.decode(k.want(k.do(coretest.Staff, "POST", stamp, w.Matter, nil), http.StatusOK), &out)
	if str(out["redacted_file_id"]) != hidden {
		t.Fatalf("stamp answer %#v", out)
	}
	k.copyAttorneyOnly(str(out["stamped_file_id"]), true)
}

// Every file that can't be a redacted copy is refused and nothing is recorded.
func TestChooseRedactedCopyRefusals(t *testing.T) {
	k := installed(t)
	w := k.world()
	fid := k.file(coretest.Attorney, w.Matter, "statement.pdf", minimalPDF(), nil)
	other := k.id(k.Admin.Must(http.StatusCreated, "POST", "/api/v1/matters", map[string]any{
		"name": "Other Matter", "practice_area_id": k.PracticeArea, "billing_type": "hourly",
		"opened_on": "2026-01-15", "client_position": "Petitioner", "responsible_attorney_user_id": k.Attorney.ID,
	}))
	elsewhere := k.file(coretest.Attorney, other, "elsewhere.pdf", minimalPDF(), nil)
	// Every firm user opens every file on the matter, attorney-only files included, and
	// only firm users reach this endpoint, so no file here is hidden from the caller. The
	// core answers not_found for an id that is no file's, as it does for a hidden file.
	missing := w.Avery
	trashed := k.file(coretest.Attorney, w.Matter, "trashed.pdf", minimalPDF(), nil)
	k.trash(trashed)
	text := k.file(coretest.Attorney, w.Matter, "notes.txt", []byte("Synthetic notes, not a PDF."), nil)
	withheld := k.file(coretest.Attorney, w.Matter, "memo.pdf", minimalPDF(), nil)
	k.want(k.do(coretest.Admin, "PUT", "/api/matters/"+w.Matter+"/producibility/"+withheld, w.Matter, map[string]any{"status": "privileged"}), http.StatusOK)
	good := k.file(coretest.Attorney, w.Matter, "statement (redacted).pdf", minimalPDF(), nil)

	for name, c := range map[string]struct{ file, copy, want string }{
		"nothing chosen":      {fid, "", "choose the redacted copy"},
		"the original":        {fid, fid, "different file"},
		"another matter":      {fid, elsewhere, "on this matter that you can open"},
		"no such file":        {fid, missing, "on this matter that you can open"},
		"in the trash":        {fid, trashed, "in the trash"},
		"not a PDF":           {fid, text, "must be a PDF"},
		"privileged copy":     {fid, withheld, "marked Privileged"},
		"privileged original": {withheld, good, "marked Privileged"},
	} {
		t.Run(name, func(t *testing.T) {
			r := k.chooseCopy(coretest.Staff, w.Matter, c.file, c.copy)
			if r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body, c.want) {
				t.Fatalf("%d %s, want a refusal that says %q", r.Code, r.Body, c.want)
			}
		})
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM redacted_copies`); n != 0 {
		t.Fatalf("refused choices left %d rows", n)
	}

	// A copy marked Privileged after it was chosen doesn't go out either.
	k.markDiscoverable(w.Matter, fid)
	k.want(k.chooseCopy(coretest.Staff, w.Matter, fid, good), http.StatusCreated)
	k.want(k.do(coretest.Admin, "PUT", "/api/matters/"+w.Matter+"/producibility/"+good, w.Matter, map[string]any{"status": "privileged"}), http.StatusOK)
	k.refused(k.produce(w.Matter, fid), "statement.pdf", "marked Privileged")
}

// A file marked Needs redaction after its original was stamped stops Serve: every such
// file is named, on the page first, and nothing is published or marked served. A file
// that was stamped from its redacted copy doesn't stop it.
func TestServeRefusesOriginalMarkedAfterProduction(t *testing.T) {
	k := installed(t)
	w := k.world()
	statement := k.file(coretest.Attorney, w.Matter, "statement.pdf", textPDF(originalText), nil)
	taxes := k.file(coretest.Attorney, w.Matter, "tax-return.pdf", textPDF(originalText), nil)
	letter := k.file(coretest.Attorney, w.Matter, "letter.pdf", textPDF(originalText), nil)
	letterCopy := k.file(coretest.Attorney, w.Matter, "letter (redacted).pdf", textPDF(copyText), nil)
	k.markDiscoverable(w.Matter, statement, taxes, letter)
	k.want(k.chooseCopy(coretest.Staff, w.Matter, letter, letterCopy), http.StatusCreated)
	made := func(files ...string) string {
		t.Helper()
		var prod map[string]any
		k.decode(k.want(k.produce(w.Matter, files...), http.StatusCreated), &prod)
		return str(prod["id"])
	}
	serve := func(id string) coretest.Resp {
		t.Helper()
		return k.do(coretest.Staff, "POST", "/api/matters/"+w.Matter+"/productions/"+id+"/serve", w.Matter, nil)
	}
	fromOriginals, fromCopy, older := made(statement, taxes, letter), made(letter), made(statement)
	// An item from before source files were recorded was stamped from its original.
	if _, err := k.ModuleDB("discovery").Exec(`UPDATE production_items SET source_file_id = NULL WHERE production_id = $1`, older); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{statement, taxes, letter} {
		k.needsRedaction(w.Matter, f)
	}
	// Choosing the copy now doesn't change what was already stamped.
	k.want(k.chooseCopy(coretest.Staff, w.Matter, statement, letterCopy), http.StatusCreated)

	const warning = "Stamped from the original and now marked Needs redaction: "
	page := k.want(k.do(coretest.Staff, "GET", "/productions?matter_id="+w.Matter, w.Matter, nil), http.StatusOK).Body
	if !strings.Contains(page, warning+"statement.pdf, tax-return.pdf.") || strings.Count(page, warning) != 2 {
		t.Error("the productions page doesn't warn on the two productions stamped from marked originals")
	}
	before := k.matterFiles(w.Matter)
	events := k.Count(`SELECT COUNT(*) FROM core.events WHERE action = 'discovery.production_served'`)
	for id, names := range map[string][]string{fromOriginals: {"statement.pdf", "tax-return.pdf"}, older: {"statement.pdf"}} {
		r := k.want(serve(id), http.StatusConflict)
		for _, want := range append(names, "Choose the redacted copy of each file and make a new production.") {
			if !strings.Contains(r.Body, want) {
				t.Errorf("the refusal lacks %q: %s", want, r.Body)
			}
		}
		if strings.Contains(r.Body, "letter.pdf") {
			t.Errorf("the refusal names a file that went out as its redacted copy: %s", r.Body)
		}
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM productions WHERE served_at IS NOT NULL OR privilege_log_file_id IS NOT NULL`); n != 0 {
		t.Fatalf("a refused serve marked %d productions served", n)
	}
	if n := k.matterFiles(w.Matter); n != before {
		t.Fatalf("a refused serve changed the matter's files from %d to %d", before, n)
	}
	if n := k.Count(`SELECT COUNT(*) FROM core.events WHERE action = 'discovery.production_served'`); n != events {
		t.Fatal("a refused serve wrote a served event")
	}

	k.want(serve(fromCopy), http.StatusOK)
	if n := k.moduleCount(`SELECT COUNT(*) FROM productions WHERE id = $1 AND served_at IS NOT NULL AND privilege_log_file_id IS NOT NULL`, fromCopy); n != 1 {
		t.Fatal("the production stamped from the redacted copy was not served")
	}
}
