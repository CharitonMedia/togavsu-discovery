package acceptance

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu-discovery/internal/pdfstamp"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// MOD-DSC-13 Exhibits for respondent are letters; petitioner numerals; unknown asks; un-marking leaves gap.
func TestMODDSC13ExhibitNumbers(t *testing.T) {
	k := installed(t)
	w := k.world()
	f1 := k.file(coretest.Attorney, w.Matter, "a.pdf", minimalPDF(), nil)
	f2 := k.file(coretest.Attorney, w.Matter, "b.pdf", minimalPDF(), nil)
	r := k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/exhibits", w.Matter, map[string]any{
		"file_id": f1,
	}), http.StatusCreated)
	var a map[string]any
	k.decode(r, &a)
	if str(a["exhibit_number"]) != "1" {
		t.Fatalf("petitioner want 1 got %#v", a)
	}
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/exhibits", w.Matter, map[string]any{
		"file_id": f2,
	}), http.StatusCreated), &a)
	if str(a["exhibit_number"]) != "2" {
		t.Fatalf("want 2 got %#v", a)
	}
	aid := str(a["id"])
	k.want(k.do(coretest.Attorney, "DELETE", "/api/matters/"+w.Matter+"/exhibits/"+aid, w.Matter, nil), http.StatusOK)
	f3 := k.file(coretest.Attorney, w.Matter, "c.pdf", minimalPDF(), nil)
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/exhibits", w.Matter, map[string]any{
		"file_id": f3,
	}), http.StatusCreated), &a)
	if str(a["exhibit_number"]) != "3" {
		t.Fatalf("gap must not reuse 2: %#v", a)
	}

	respMatter := k.id(k.Admin.Must(http.StatusCreated, "POST", "/api/v1/matters", map[string]any{
		"name": "Placeholder v. Sample", "practice_area_id": k.PracticeArea, "billing_type": "hourly",
		"opened_on": "2026-01-15", "client_position": "Respondent", "responsible_attorney_user_id": k.Attorney.ID,
	}))
	rf := k.file(coretest.Attorney, respMatter, "r.pdf", minimalPDF(), nil)
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+respMatter+"/exhibits", respMatter, map[string]any{
		"file_id": rf,
	}), http.StatusCreated), &a)
	if str(a["exhibit_number"]) != "A" {
		t.Fatalf("respondent want A got %#v", a)
	}

	unk := k.id(k.Admin.Must(http.StatusCreated, "POST", "/api/v1/matters", map[string]any{
		"name": "Unknown Side", "practice_area_id": k.PracticeArea, "billing_type": "hourly",
		"opened_on": "2026-01-15", "responsible_attorney_user_id": k.Attorney.ID,
	}))
	uf := k.file(coretest.Attorney, unk, "u.pdf", minimalPDF(), nil)
	r = k.do(coretest.Attorney, "POST", "/api/matters/"+unk+"/exhibits", unk, map[string]any{"file_id": uf})
	if r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown side: %d %s", r.Code, r.Body)
	}
}

// MOD-DSC-14 Stamp lands on derivative PDF; original unchanged; stamped original content survives.
func TestMODDSC14StampDerivative(t *testing.T) {
	k := installed(t)
	w := k.world()
	cases := []struct {
		name string
		pdf  []byte
	}{
		{"embedded-font", multiPagePDF(t)},
		{"mixed-sizes", mixedPageSizePDF(t)},
		{"scan-image", scanImagePDF(t)},
		{"committed-objstm", mustTestdataPDF(t, "objstm_xrefstream.pdf")},
		{"committed-incremental", mustTestdataPDF(t, "incremental_update.pdf")},
		{"committed-scanner", mustTestdataPDF(t, "scanner_image_page.pdf")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			orig := tc.pdf
			beforePages := pdfPageCount(t, orig)
			fid := k.file(coretest.Attorney, w.Matter, tc.name+".pdf", orig, nil)
			var asg map[string]any
			k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/exhibits", w.Matter, map[string]any{
				"file_id": fid,
			}), http.StatusCreated), &asg)
			k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/exhibits/"+str(asg["id"])+"/stamp", w.Matter, nil), http.StatusOK), &asg)
			stampedID := str(asg["stamped_file_id"])
			if stampedID == "" || stampedID == fid {
				t.Fatalf("stamp must be a new file: %#v", asg)
			}
			stamped := []byte(k.downloadFile(coretest.Attorney, stampedID))
			if !bytes.HasPrefix(stamped, []byte("%PDF")) {
				t.Fatalf("stamped file is not a PDF")
			}
			num := str(asg["exhibit_number"])
			if num == "" {
				t.Fatalf("missing exhibit_number: %#v", asg)
			}
			text := pdfTextBytes(t, stamped)
			if !strings.Contains(text, "EXHIBIT "+num) {
				t.Fatalf("stamp missing from PDF text: %q", text)
			}
			switch tc.name {
			case "scan-image", "committed-scanner":
				// Image-only pages have no extractable text besides the stamp.
			case "committed-objstm":
				if !strings.Contains(text, "Object Stream Fixture Page") {
					t.Fatalf("original page text missing: %q", text)
				}
			case "committed-incremental":
				if !strings.Contains(text, "Incremental") {
					t.Fatalf("original page text missing: %q", text)
				}
			default:
				if !strings.Contains(text, "Page One Evidence") && !strings.Contains(text, "Letter Page") {
					t.Fatalf("original page text missing: %q", text)
				}
			}
			if tc.name == "embedded-font" {
				if n, err := pdfstamp.EmbeddedFonts(context.Background(), stamped); err != nil || n != 1 {
					t.Fatalf("embedded font lost: %d, %v", n, err)
				}
			}
			if pdfPageCount(t, stamped) != beforePages {
				t.Fatalf("page count changed %d→%d", beforePages, pdfPageCount(t, stamped))
			}
			again := k.downloadFile(coretest.Attorney, fid)
			if again != string(orig) {
				t.Fatalf("original changed")
			}
		})
	}
}

// MOD-DSC-15 Privilege log takes next exhibit on respondent matter with A–C used.
func TestMODDSC15PrivilegeLogExhibit(t *testing.T) {
	k := installed(t)
	matter := k.id(k.Admin.Must(http.StatusCreated, "POST", "/api/v1/matters", map[string]any{
		"name": "Resp Privilege", "practice_area_id": k.PracticeArea, "billing_type": "hourly",
		"opened_on": "2026-01-15", "client_position": "Respondent", "responsible_attorney_user_id": k.Attorney.ID,
	}))
	for _, name := range []string{"a.pdf", "b.pdf", "c.pdf"} {
		fid := k.file(coretest.Attorney, matter, name, minimalPDF(), nil)
		k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+matter+"/exhibits", matter, map[string]any{"file_id": fid}), http.StatusCreated)
	}
	var out map[string]any
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+matter+"/privilege-log", matter, map[string]any{
		"description": "Counsel email", "basis": "attorney-client",
	}), http.StatusCreated), &out)
	if str(out["exhibit_number"]) != "D" {
		t.Fatalf("want D got %#v", out)
	}
	// One privilege log, one exhibit: a second entry, a question claim and a file marked
	// privileged all land on log D, and nothing takes E.
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+matter+"/privilege-log", matter, map[string]any{
		"description": "Second email", "basis": "work product",
	}), http.StatusCreated), &out)
	if str(out["exhibit_number"]) != "D" {
		t.Fatalf("second entry: %#v", out)
	}
	fid, _ := k.publishMD(coretest.Attorney, matter, "rogs-priv.pdf", k.fixture("served-1-rogs-only.md"))
	set := k.startSet(coretest.Attorney, matter, fid, "requests_received")
	setID := str(set["id"])
	q := k.getSet(coretest.Attorney, matter, setID)["questions"].([]any)[0].(map[string]any)
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/questions/"+str(q["id"])+"/privilege", matter, map[string]any{
		"description": "Notes of a call with counsel", "basis": "attorney-client",
	}), http.StatusCreated), &out)
	if str(out["exhibit_number"]) != "D" {
		t.Fatalf("question claim: %#v", out)
	}
	priv := k.file(coretest.Attorney, matter, "memo.pdf", minimalPDF(), nil)
	k.want(k.do(coretest.Admin, "PUT", "/api/matters/"+matter+"/producibility/"+priv, matter, map[string]any{"status": "privileged", "basis": "work product"}), http.StatusOK)
	if k.moduleCount(`SELECT COUNT(*) FROM privilege_entries WHERE file_id = $1 AND exhibit_number = 'D' AND basis = 'work product'`, priv) != 1 {
		t.Fatal("privileged file is not on the privilege log")
	}
	k.want(k.do(coretest.Admin, "PUT", "/api/matters/"+matter+"/producibility/"+priv, matter, map[string]any{"status": "discoverable"}), http.StatusOK)
	if k.moduleCount(`SELECT COUNT(*) FROM privilege_entries WHERE file_id = $1`, priv) != 0 {
		t.Fatal("un-privileged file is still on the privilege log")
	}
	// The response export cites the log by its number and prints it after the signature.
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/export", matter, nil), http.StatusCreated), &out)
	text := docxText(k.downloadFile(coretest.Attorney, str(out["file_id"])))
	if !strings.Contains(text, "see Exhibit D, Privilege Log.") || !strings.Contains(text, "EXHIBIT D: PRIVILEGE LOG") ||
		!strings.Contains(text, "Notes of a call with counsel Basis: attorney-client.") || strings.Contains(text, "Exhibit A") {
		t.Fatalf("response export privilege log:\n%s", text)
	}
	if strings.Index(text, "EXHIBIT D: PRIVILEGE LOG") < strings.Index(text, "CERTIFICATE OF SERVICE") {
		t.Fatalf("privilege log comes before the signature:\n%s", text)
	}
}

// MOD-DSC-16 Production Bates-stamps PDFs in order with prefix and serves privilege log.
func TestMODDSC16Production(t *testing.T) {
	k := installed(t)
	w := k.world()
	var cur []map[string]any
	k.decode(k.Admin.Must(http.StatusOK, "GET", "/api/v1/modules/discovery/settings", nil), &cur)
	settings := map[string]string{}
	for _, row := range cur {
		settings[str(row["key"])] = str(row["value"])
	}
	settings["producibility_markers"] = k.Attorney.ID
	k.Admin.Must(http.StatusOK, "PUT", "/api/v1/modules/discovery/settings", settings)
	p1 := multiPagePDF(t)
	p2 := mixedPageSizePDF(t)
	p3scan := scanImagePDF(t)
	f1 := k.file(coretest.Attorney, w.Matter, "p1.pdf", p1, nil)
	f2 := k.file(coretest.Attorney, w.Matter, "p2.pdf", p2, nil)
	fScan := k.file(coretest.Attorney, w.Matter, "scan.pdf", p3scan, nil)
	for _, fid := range []string{f1, f2, fScan} {
		k.want(k.do(coretest.Attorney, "PUT", "/api/matters/"+w.Matter+"/producibility/"+fid, w.Matter, map[string]any{"status": "discoverable"}), http.StatusOK)
	}
	var prod map[string]any
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/productions", w.Matter, map[string]any{
		"name": "Set 1", "bates_prefix": "EX", "bates_start": 1, "file_ids": []string{f1, f2, fScan},
	}), http.StatusCreated), &prod)
	items, _ := prod["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("items %#v", prod)
	}
	b0 := items[0].(map[string]any)
	bates := str(b0["bates"])
	if bates == "" {
		bates = str(b0["Bates"])
	}
	if bates != "EX0001" {
		t.Fatalf("bates %#v", b0)
	}
	if intFrom(b0["bates_first"]) != 1 || intFrom(b0["bates_last"]) != 2 {
		t.Fatalf("range for file 0: %#v", b0)
	}
	b1 := items[1].(map[string]any)
	if intFrom(b1["bates_first"]) != 3 || intFrom(b1["bates_last"]) != 4 {
		t.Fatalf("range for file 1: %#v", b1)
	}
	b2 := items[2].(map[string]any)
	if intFrom(b2["bates_first"]) != 5 || intFrom(b2["bates_last"]) != 5 {
		t.Fatalf("range for file 2: %#v", b2)
	}
	stampedID := str(b0["stamped_file_id"])
	if stampedID == "" {
		t.Fatal(b0)
	}
	pdf := []byte(k.downloadFile(coretest.Attorney, stampedID))
	text := pdfTextBytes(t, pdf)
	if !strings.HasPrefix(string(pdf), "%PDF") || !strings.Contains(text, "EX0001") || !strings.Contains(text, "EX0002") {
		t.Fatalf("Bates stamps missing from PDF text: %q", text)
	}
	if pdfPageCount(t, pdf) != pdfPageCount(t, p1) {
		t.Fatal("page count changed for file 1")
	}
	if !strings.Contains(text, "Page One Evidence") {
		t.Fatalf("original text lost: %q", text)
	}
	text2 := pdfTextBytes(t, []byte(k.downloadFile(coretest.Attorney, str(b1["stamped_file_id"]))))
	if !strings.Contains(text2, "EX0003") || !strings.Contains(text2, "EX0004") {
		t.Fatalf("file 2 Bates missing: %q", text2)
	}
	text3 := pdfTextBytes(t, []byte(k.downloadFile(coretest.Attorney, str(b2["stamped_file_id"]))))
	if !strings.Contains(text3, "EX0005") {
		t.Fatalf("scan Bates missing: %q", text3)
	}
	f3 := k.file(coretest.Attorney, w.Matter, "p3.pdf", minimalPDF(), nil)
	if r := k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/productions", w.Matter, map[string]any{
		"name": "Bad", "file_ids": []string{f3},
	}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unreviewed produce: %d %s", r.Code, r.Body)
	}
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/productions/"+str(prod["id"])+"/serve", w.Matter, nil), http.StatusOK), &prod)
	if str(prod["privilege_log_file_id"]) == "" {
		t.Fatalf("privilege log missing: %#v", prod)
	}
}

func intFrom(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	default:
		return 0
	}
}

func mustTestdataPDF(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(b, []byte("%PDF")) {
		t.Fatalf("not a PDF: %s", name)
	}
	return b
}

// Second production continues Bates from the matter's highest stored number for the
// prefix; an overlapping requested range is refused.
func TestBatesContinuesAcrossProductions(t *testing.T) {
	k := installed(t)
	w := k.world()
	var cur []map[string]any
	k.decode(k.Admin.Must(http.StatusOK, "GET", "/api/v1/modules/discovery/settings", nil), &cur)
	settings := map[string]string{}
	for _, row := range cur {
		settings[str(row["key"])] = str(row["value"])
	}
	settings["producibility_markers"] = k.Attorney.ID
	settings["bates_prefix"] = "EX"
	settings["bates_start"] = "1"
	k.Admin.Must(http.StatusOK, "PUT", "/api/v1/modules/discovery/settings", settings)

	p1 := mustTestdataPDF(t, "objstm_xrefstream.pdf")
	p2 := mustTestdataPDF(t, "incremental_update.pdf")
	f1 := k.file(coretest.Attorney, w.Matter, "c1.pdf", p1, nil)
	f2 := k.file(coretest.Attorney, w.Matter, "c2.pdf", p2, nil)
	for _, fid := range []string{f1, f2} {
		k.want(k.do(coretest.Attorney, "PUT", "/api/matters/"+w.Matter+"/producibility/"+fid, w.Matter, map[string]any{"status": "discoverable"}), http.StatusOK)
	}
	var prod1 map[string]any
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/productions", w.Matter, map[string]any{
		"name": "First", "bates_prefix": "EX", "file_ids": []string{f1},
	}), http.StatusCreated), &prod1)
	items1, _ := prod1["items"].([]any)
	b0 := items1[0].(map[string]any)
	if intFrom(b0["bates_first"]) != 1 || intFrom(b0["bates_last"]) != 1 {
		t.Fatalf("first production range %#v", b0)
	}

	var prod2 map[string]any
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/productions", w.Matter, map[string]any{
		"name": "Second", "bates_prefix": "EX", "file_ids": []string{f2},
	}), http.StatusCreated), &prod2)
	items2, _ := prod2["items"].([]any)
	b1 := items2[0].(map[string]any)
	if intFrom(b1["bates_first"]) != 2 || intFrom(b1["bates_last"]) != 2 {
		t.Fatalf("second production must continue at 2: %#v", b1)
	}
	if str(b1["bates"]) != "EX0002" {
		t.Fatalf("bates %#v", b1)
	}

	f3 := k.file(coretest.Attorney, w.Matter, "c3.pdf", mustTestdataPDF(t, "scanner_image_page.pdf"), nil)
	k.want(k.do(coretest.Attorney, "PUT", "/api/matters/"+w.Matter+"/producibility/"+f3, w.Matter, map[string]any{"status": "discoverable"}), http.StatusOK)
	if r := k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/productions", w.Matter, map[string]any{
		"name": "Overlap", "bates_prefix": "EX", "bates_start": 1, "file_ids": []string{f3},
	}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("overlap must be refused: %d %s", r.Code, r.Body)
	}
}

// MOD-DSC-17 User without producibility permission recommends; accept applies in one write.
func TestMODDSC17Recommendation(t *testing.T) {
	k := installed(t)
	w := k.world()
	var cur []map[string]any
	k.decode(k.Admin.Must(http.StatusOK, "GET", "/api/v1/modules/discovery/settings", nil), &cur)
	settings := map[string]string{}
	for _, row := range cur {
		settings[str(row["key"])] = str(row["value"])
	}
	settings["producibility_markers"] = k.Admin.ID
	k.Admin.Must(http.StatusOK, "PUT", "/api/v1/modules/discovery/settings", settings)
	fid := k.file(coretest.Attorney, w.Matter, "rec.pdf", minimalPDF(), nil)
	var rec map[string]any
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/recommendations", w.Matter, map[string]any{
		"file_id": fid, "status": "discoverable", "note": "looks fine",
	}), http.StatusCreated), &rec)
	r := k.do(coretest.Attorney, "PUT", "/api/matters/"+w.Matter+"/producibility/"+fid, w.Matter, map[string]any{"status": "discoverable"})
	if r.Code != http.StatusForbidden {
		t.Fatalf("attorney mark: %d %s", r.Code, r.Body)
	}
	k.want(k.do(coretest.Admin, "POST", "/api/matters/"+w.Matter+"/recommendations/"+str(rec["id"])+"/accept", w.Matter, nil), http.StatusOK)
	if k.moduleCount(`SELECT COUNT(*) FROM file_producibility WHERE file_id = $1 AND status = 'discoverable'`, fid) != 1 {
		t.Fatal("mark not applied")
	}
}

// With producibility_markers empty, every attorney, staff member and admin marks
// producibility and accepts recommendations. Listing user ids narrows it to them.
func TestProducibilityMarkersDefaultToWholeFirm(t *testing.T) {
	k := installed(t)
	w := k.world()
	f1 := k.file(coretest.Attorney, w.Matter, "staff-mark.pdf", minimalPDF(), nil)
	f2 := k.file(coretest.Attorney, w.Matter, "staff-accept.pdf", minimalPDF(), nil)
	for _, who := range []string{coretest.Staff, coretest.Attorney} {
		k.want(k.do(who, "PUT", "/api/matters/"+w.Matter+"/producibility/"+f1, w.Matter, map[string]any{"status": "discoverable"}), http.StatusOK)
	}
	var rec map[string]any
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/recommendations", w.Matter, map[string]any{
		"file_id": f2, "status": "discoverable", "note": "looks fine",
	}), http.StatusCreated), &rec)
	k.want(k.do(coretest.Staff, "POST", "/api/matters/"+w.Matter+"/recommendations/"+str(rec["id"])+"/accept", w.Matter, nil), http.StatusOK)
	for _, fid := range []string{f1, f2} {
		if k.moduleCount(`SELECT COUNT(*) FROM file_producibility WHERE file_id = $1 AND status = 'discoverable'`, fid) != 1 {
			t.Fatalf("staff mark not applied on %s", fid)
		}
	}

	// Once the admin lists who may mark, staff not on the list recommend instead.
	var cur []map[string]any
	k.decode(k.Admin.Must(http.StatusOK, "GET", "/api/v1/modules/discovery/settings", nil), &cur)
	settings := map[string]string{}
	for _, row := range cur {
		settings[str(row["key"])] = str(row["value"])
	}
	settings["producibility_markers"] = k.Attorney.ID
	k.Admin.Must(http.StatusOK, "PUT", "/api/v1/modules/discovery/settings", settings)
	if r := k.do(coretest.Staff, "PUT", "/api/matters/"+w.Matter+"/producibility/"+f1, w.Matter, map[string]any{"status": "privileged", "basis": "work product"}); r.Code != http.StatusForbidden {
		t.Fatalf("unlisted staff mark: %d %s", r.Code, r.Body)
	}
	k.want(k.do(coretest.Attorney, "PUT", "/api/matters/"+w.Matter+"/producibility/"+f1, w.Matter, map[string]any{"status": "discoverable"}), http.StatusOK)
}
