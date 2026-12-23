package acceptance

import (
	"crypto/ed25519"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/CharitonMedia/togavsu-discovery/internal/pdffixture"
	matterclock "github.com/CharitonMedia/togavsu/examples/matter-clock"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// Slice H (production) on the real core: the produced list per request, bulk marks, the
// production screen flow through its forms, the redaction fallback and a redacted copy
// standing in for the original in a production.

// productionSetting saves one module setting, keeping the rest.
func (k *kit) productionSetting(key, value string) {
	k.t.Helper()
	var cur []map[string]any
	k.decode(k.Admin.Must(http.StatusOK, "GET", "/api/v1/modules/discovery/settings", nil), &cur)
	settings := map[string]string{}
	for _, row := range cur {
		settings[str(row["key"])] = str(row["value"])
	}
	settings[key] = value
	k.Admin.Must(http.StatusOK, "PUT", "/api/v1/modules/discovery/settings", settings)
}

var (
	formRE   = regexp.MustCompile(`(?s)<form\b[^>]*\baction="([^"]+)"[^>]*>(.*?)</form>`)
	hiddenRE = regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`)
)

// pageForm is the hidden fields of the first form on page whose action ends with
// suffix, and that action as a module path.
func (k *kit) pageForm(page, suffix string) (string, url.Values) {
	k.t.Helper()
	for _, m := range formRE.FindAllStringSubmatch(page, -1) {
		action := html.UnescapeString(m[1])
		if !strings.HasSuffix(action, suffix) {
			continue
		}
		fields := url.Values{}
		for _, h := range hiddenRE.FindAllStringSubmatch(m[2], -1) {
			fields.Set(h[1], html.UnescapeString(h[2]))
		}
		return strings.TrimPrefix(action, "/m/discovery"), fields
	}
	k.t.Fatalf("no form posts to %s", suffix)
	return "", nil
}

// submit posts a rendered form as a browser does: its fields, no client CSRF header.
func (k *kit) submit(u *coretest.User, tok, action string, fields url.Values) coretest.Resp {
	k.t.Helper()
	return u.Do("POST", at(action, tok), fields, "X-CSRF-Token", "")
}

// Bulk mark: many files in one step and one transaction; a file on another matter
// refuses the whole step. Without the mark permission the screen's bulk form
// recommends instead.
func TestProductionBulkMark(t *testing.T) {
	k := installed(t)
	w := k.world()
	k.productionSetting("producibility_markers", k.Attorney.ID)
	f1 := k.file(coretest.Attorney, w.Matter, "one.pdf", minimalPDF(), nil)
	f2 := k.file(coretest.Attorney, w.Matter, "two.pdf", minimalPDF(), nil)
	other := k.id(k.Admin.Must(http.StatusCreated, "POST", "/api/v1/matters", map[string]any{
		"name": "Other Matter", "practice_area_id": k.PracticeArea, "billing_type": "hourly",
		"opened_on": "2026-01-15", "client_position": "Petitioner", "responsible_attorney_user_id": k.Attorney.ID,
	}))
	elsewhere := k.file(coretest.Attorney, other, "elsewhere.pdf", minimalPDF(), nil)
	bulk := "/api/matters/" + w.Matter + "/producibility/bulk"

	k.want(k.do(coretest.Attorney, "POST", bulk, w.Matter, map[string]any{"file_ids": []string{f1, elsewhere}, "status": "discoverable"}), http.StatusNotFound)
	if n := k.moduleCount(`SELECT COUNT(*) FROM file_producibility WHERE file_id = $1`, f1); n != 0 {
		t.Fatalf("a refused bulk mark wrote %d marks", n)
	}
	var out map[string]any
	k.decode(k.want(k.do(coretest.Attorney, "POST", bulk, w.Matter, map[string]any{"file_ids": []string{f1, f2, f1}, "status": "privileged", "basis": "work product"}), http.StatusOK), &out)
	if intFrom(out["count"]) != 2 {
		t.Fatalf("bulk mark %#v", out)
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM file_producibility WHERE file_id = ANY($1) AND status = 'privileged'`, []string{f1, f2}); n != 2 {
		t.Fatalf("%d files marked privileged, want 2", n)
	}
	// Each file's privilege entry comes with its mark, as a single mark does.
	if n := k.moduleCount(`SELECT COUNT(*) FROM privilege_entries WHERE file_id = ANY($1) AND basis = 'work product'`, []string{f1, f2}); n != 2 {
		t.Fatalf("%d privilege entries, want 2", n)
	}
	k.want(k.do(coretest.Attorney, "POST", bulk, w.Matter, map[string]any{"file_ids": []string{f1, f2}, "status": "discoverable"}), http.StatusOK)
	if n := k.moduleCount(`SELECT COUNT(*) FROM privilege_entries WHERE file_id = ANY($1)`, []string{f1, f2}); n != 0 {
		t.Fatalf("%d privilege entries left after marking discoverable", n)
	}

	// Staff may not mark under this setting: the endpoint refuses, the bulk recommend works.
	k.want(k.do(coretest.Staff, "POST", bulk, w.Matter, map[string]any{"file_ids": []string{f1}, "status": "privileged"}), http.StatusForbidden)
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/matters/"+w.Matter+"/recommendations/bulk", w.Matter,
		map[string]any{"file_ids": []string{f1, f2}, "status": "privileged", "note": "Both are letters from counsel"}), http.StatusCreated), &out)
	if intFrom(out["count"]) != 2 {
		t.Fatalf("bulk recommend %#v", out)
	}
	var recs struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/matters/"+w.Matter+"/recommendations", w.Matter, nil), http.StatusOK), &recs)
	if len(recs.Data) != 2 {
		t.Fatalf("open recommendations %#v", recs)
	}
	k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/recommendations/"+str(recs.Data[0]["id"])+"/accept", w.Matter, nil), http.StatusOK)
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/matters/"+w.Matter+"/recommendations", w.Matter, nil), http.StatusOK), &recs)
	if len(recs.Data) != 1 {
		t.Fatalf("an accepted recommendation is still open: %#v", recs)
	}
}

// The produced list per request: the client's upload and a file the firm attached, each
// with its upload time, mark, exhibit number and the production it went out in.
func TestProductionProducedList(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	k.productionSetting("producibility_markers", k.Attorney.ID)
	k.shareWithClient(matter, setID)
	var up map[string]any
	k.decode(k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/questions/"+qid+"/files", matter,
		&form{fileName: "bank-statement.pdf", data: minimalPDF()}), http.StatusCreated), &up)
	clientFile := str(up["file_id"])
	firmFile := k.file(coretest.Attorney, matter, "firm-copy.pdf", multiPagePDF(t), nil)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/questions/"+qid+"/attached-files", matter, map[string]any{"file_id": firmFile}), http.StatusCreated)
	// Attaching twice keeps one row.
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/questions/"+qid+"/attached-files", matter, map[string]any{"file_id": firmFile}), http.StatusCreated)

	type produced struct {
		Requests []struct {
			QuestionID string           `json:"question_id"`
			Files      []map[string]any `json:"files"`
		} `json:"requests"`
	}
	list := func() map[string]map[string]any {
		var p produced
		k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID+"/produced", matter, nil), http.StatusOK), &p)
		for _, q := range p.Requests {
			if q.QuestionID == qid {
				out := map[string]map[string]any{}
				for _, f := range q.Files {
					out[str(f["file_id"])] = f
				}
				return out
			}
		}
		t.Fatalf("request %s missing from %#v", qid, p)
		return nil
	}
	files := list()
	if len(files) != 2 || str(files[clientFile]["source"]) != "client_upload" || str(files[firmFile]["source"]) != "firm_attached" {
		t.Fatalf("produced list %#v", files)
	}
	for id, f := range files {
		if str(f["uploaded_at"]) == "" || str(f["producibility"]) != "unreviewed" {
			t.Errorf("file %s: %#v", id, f)
		}
	}

	k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+matter+"/producibility/bulk", matter, map[string]any{"file_ids": []string{clientFile, firmFile}, "status": "discoverable"}), http.StatusOK)
	var asg map[string]any
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/matters/"+matter+"/exhibits", matter, map[string]any{"file_id": firmFile}), http.StatusCreated), &asg)
	var prod map[string]any
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/matters/"+matter+"/productions", matter, map[string]any{
		"name": "First production", "bates_prefix": "AS", "file_ids": []string{firmFile},
	}), http.StatusCreated), &prod)
	files = list()
	if str(files[firmFile]["producibility"]) != "discoverable" || str(files[firmFile]["exhibit_number"]) != str(asg["exhibit_number"]) ||
		str(files[firmFile]["production_id"]) != str(prod["id"]) || str(files[firmFile]["bates"]) != "AS0001 to AS0002" {
		t.Fatalf("firm file facts %#v", files[firmFile])
	}
	if str(files[clientFile]["production_id"]) != "" {
		t.Fatalf("the client file was not produced: %#v", files[clientFile])
	}

	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"/produced", matter, nil), http.StatusOK).Body
	for _, want := range []string{"bank-statement.pdf", "firm-copy.pdf", "First production", "AS0001 to AS0002", "Attached by the firm", "Client upload", `aria-current="page">Productions<`} {
		if !strings.Contains(page, want) {
			t.Errorf("the produced list page lacks %q", want)
		}
	}
	// The screen's Take off this request button posts through its form.
	action, fields := k.pageForm(page, "/attached-files/"+firmFile+"/remove")
	tok := fields.Get("context")
	k.want(k.submit(k.As(coretest.Staff), tok, action, fields), http.StatusSeeOther)
	if _, ok := list()[firmFile]; ok {
		t.Fatal("a removed file is still on the request")
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/questions/"+qid+"/attached-files/"+firmFile+"/remove", matter, nil), http.StatusNotFound)

	// Merging two requests keeps and deduplicates firm-attached files on the merged request.
	var qs struct {
		Questions []struct {
			ID string `json:"id"`
		} `json:"questions"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID, matter, nil), http.StatusOK), &qs)
	if len(qs.Questions) < 2 {
		t.Fatalf("need two questions to test merge: %d", len(qs.Questions))
	}
	q1, q2 := qs.Questions[0].ID, qs.Questions[1].ID
	sharedFile := k.file(coretest.Attorney, matter, "merge-shared.pdf", minimalPDF(), nil)
	onlySecond := k.file(coretest.Attorney, matter, "merge-second.pdf", minimalPDF(), nil)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/questions/"+q1+"/attached-files", matter, map[string]any{"file_id": sharedFile}), http.StatusCreated)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/questions/"+q2+"/attached-files", matter, map[string]any{"file_id": sharedFile}), http.StatusCreated)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/questions/"+q2+"/attached-files", matter, map[string]any{"file_id": onlySecond}), http.StatusCreated)
	var merged map[string]any
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/questions/merge", matter, map[string]any{"question_ids": []string{q1, q2}}), http.StatusOK), &merged)
	qid = str(merged["id"])
	afterMerge := list()
	if _, ok := afterMerge[sharedFile]; !ok {
		t.Fatalf("merged request lost shared firm-attached file: %#v", afterMerge)
	}
	if _, ok := afterMerge[onlySecond]; !ok {
		t.Fatalf("merged request lost second request's firm-attached file: %#v", afterMerge)
	}
}

// The production screen: tick discoverable files, keep the prefix and next number the
// settings give, make the production, then serve it with the privilege log, all through
// the page's forms.
func TestProductionScreenFlow(t *testing.T) {
	k := installed(t)
	w := k.world()
	k.productionSetting("bates_prefix", "SP")
	k.productionSetting("bates_start", "10")
	f1 := k.file(coretest.Attorney, w.Matter, "lease.pdf", multiPagePDF(t), nil)
	f2 := k.file(coretest.Attorney, w.Matter, "photo.pdf", minimalPDF(), nil)
	k.file(coretest.Attorney, w.Matter, "unmarked.pdf", minimalPDF(), nil)
	// Admin may mark (admins always may).
	k.want(k.do(coretest.Admin, "POST", "/api/matters/"+w.Matter+"/producibility/bulk", w.Matter, map[string]any{"file_ids": []string{f1, f2}, "status": "discoverable"}), http.StatusOK)
	k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/privilege-log", w.Matter, map[string]any{"description": "Counsel email", "basis": "attorney-client"}), http.StatusCreated)

	page := k.want(k.do(coretest.Staff, "GET", "/productions?matter_id="+w.Matter, w.Matter, nil), http.StatusOK).Body
	for _, want := range []string{"lease.pdf", "photo.pdf", `name="bates_prefix" type="text" value="SP"`, `name="bates_start" type="number" value="10"`, "SP0010", "Counsel email"} {
		if !strings.Contains(page, want) {
			t.Errorf("the productions page lacks %q", want)
		}
	}
	if strings.Contains(page, "unmarked.pdf") {
		t.Error("a file not marked discoverable is offered for production")
	}
	action, fields := k.pageForm(page, "/api/matters/"+w.Matter+"/productions")
	tok := fields.Get("context")
	fields.Add("file_ids", f1)
	fields.Add("file_ids", f2)
	fields.Set("name", "Screen production")
	fields.Set("bates_prefix", "SP")
	fields.Set("bates_start", "10")
	k.want(k.submit(k.As(coretest.Staff), tok, action, fields), http.StatusSeeOther)

	var ps struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/matters/"+w.Matter+"/productions", w.Matter, nil), http.StatusOK), &ps)
	if len(ps.Data) != 1 {
		t.Fatalf("productions %#v", ps)
	}
	pid := str(ps.Data[0]["id"])
	var one map[string]any
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/matters/"+w.Matter+"/productions/"+pid, w.Matter, nil), http.StatusOK), &one)
	if str(one["bates_range"]) != "SP0010 to SP0012" || len(one["items"].([]any)) != 2 {
		t.Fatalf("production %#v", one)
	}

	// The not-produced filter now hides them; the all filter shows them.
	var pf struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/matters/"+w.Matter+"/production-files", w.Matter, nil), http.StatusOK), &pf)
	if len(pf.Data) != 0 {
		t.Fatalf("produced files still listed as not produced: %#v", pf)
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/matters/"+w.Matter+"/production-files?show=all&q=LEASE", w.Matter, nil), http.StatusOK), &pf)
	if len(pf.Data) != 1 || str(pf.Data[0]["file_id"]) != f1 {
		t.Fatalf("all filter with a name %#v", pf)
	}

	page = k.want(k.do(coretest.Staff, "GET", "/productions?matter_id="+w.Matter, w.Matter, nil), http.StatusOK).Body
	if !strings.Contains(page, "SP0010 to SP0012") || !strings.Contains(page, "Ready to serve") {
		t.Fatal("the new production doesn't show its range")
	}
	action, fields = k.pageForm(page, "/productions/"+pid+"/serve")
	k.want(k.submit(k.As(coretest.Staff), fields.Get("context"), action, fields), http.StatusSeeOther)
	if n := k.moduleCount(`SELECT COUNT(*) FROM productions WHERE id = $1 AND served_at IS NOT NULL AND privilege_log_file_id IS NOT NULL`, pid); n != 1 {
		t.Fatal("the production was not served with its privilege log")
	}
	page = k.want(k.do(coretest.Staff, "GET", "/productions?matter_id="+w.Matter, w.Matter, nil), http.StatusOK).Body
	if strings.Contains(page, "/productions/"+pid+"/serve") {
		t.Error("a served production still offers Serve")
	}

	// The other screens draw for staff, and the privilege log exports to the matter.
	for _, p := range []string{"/exhibits?matter_id=" + w.Matter, "/privilege-log?matter_id=" + w.Matter} {
		body := k.want(k.do(coretest.Staff, "GET", p, w.Matter, nil), http.StatusOK).Body
		if strings.Contains(body, "<no value>") || strings.Count(body, "<h1") != 1 {
			t.Errorf("%s doesn't draw cleanly", p)
		}
	}
	var exp map[string]any
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/matters/"+w.Matter+"/privilege-log/export", w.Matter, nil), http.StatusCreated), &exp)
	if csv := k.downloadFile(coretest.Staff, str(exp["file_id"])); !strings.Contains(csv, "Counsel email") || !strings.HasPrefix(csv, "Exhibit,From,") {
		t.Fatalf("exported log %q", csv)
	}
}

// Without a PDF module linked, Redact says in plain words what is needed and changes
// nothing.
func TestProductionRedactionFallback(t *testing.T) {
	k := installed(t)
	w := k.world()
	fid := k.file(coretest.Attorney, w.Matter, "statement.pdf", minimalPDF(), nil)
	var st map[string]any
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/matters/"+w.Matter+"/redaction", w.Matter, nil), http.StatusOK), &st)
	if st["available"] != false || !strings.Contains(str(st["message"]), "togavsu-pdf") {
		t.Fatalf("redaction status %#v", st)
	}
	r := k.want(k.do(coretest.Staff, "POST", "/api/matters/"+w.Matter+"/files/"+fid+"/redact", w.Matter, nil), http.StatusConflict)
	var out map[string]any
	k.decode(r, &out)
	if str(out["code"]) != "redaction_unavailable" || !strings.Contains(str(out["message"]), "PDF module (togavsu-pdf) installed and linked") {
		t.Fatalf("fallback %#v", out)
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM redacted_copies`); n != 0 {
		t.Fatalf("%d redacted copies recorded without a provider", n)
	}
}

// fakeRedactor is a synthetic PDF module that provides pdf.redact.v1 in the test core.
// It answers every redact call with the copy the test filed beforehand.
type fakeRedactor struct {
	mu    sync.Mutex
	copy  string
	calls []map[string]any
}

const fakeRedactorID = "synthetic-redactor"

func (k *kit) installFakeRedactor(fr *fakeRedactor) {
	k.t.Helper()
	k.Serve(fakeRedactorID, func(m coretest.Module) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/redact" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			sender, body, err := coretest.ReadDelivery(m, r)
			if err != nil || sender != "discovery" {
				k.t.Errorf("redact call: sender %q, %v", sender, err)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var in map[string]any
			_ = json.Unmarshal(body, &in)
			fr.mu.Lock()
			fr.calls = append(fr.calls, in)
			copyID := fr.copy
			fr.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"file_id": copyID}})
		})
	})
	files, err := matterclock.Files()
	if err != nil {
		k.t.Fatal(err)
	}
	text := strings.Replace(string(files[modulekit.ManifestFile]), "id: matter-clock", "id: "+fakeRedactorID, 1)
	text = strings.Replace(text, "name: Matter Clock", "name: Synthetic redactor", 1)
	text = strings.Replace(text, "permissions:\n", "permissions:\n  - scope: contracts:provide\n    reason: Synthetic acceptance provider.\n", 1)
	files[modulekit.ManifestFile] = []byte(text + "\nprovides:\n  - contract: pdf.redact.v1\n    operations:\n      - name: redact\n        path: /redact\n")
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		k.t.Fatal(err)
	}
	signed, err := modulekit.Build(priv, files)
	if err != nil {
		k.t.Fatal(err)
	}
	k.TrustKey(fakeRedactorID, pub)
	k.Install(signed)
	k.ApproveAll(fakeRedactorID)
	k.Admin.Must(http.StatusCreated, "POST", "/api/v1/modules/contract-links", map[string]any{"contract": "pdf.redact.v1", "provider_id": fakeRedactorID, "consumer_id": "discovery"})
}

// With a provider linked, Redact records the copy, the original stays as it was, and a
// production stamps the redacted copy in place of the original. A copy that was moved
// to the trash stops the production instead of sending the original.
func TestProductionRedactedCopyInProduction(t *testing.T) {
	k := installed(t)
	w := k.world()
	original := pdffixture.Build(pdffixture.Embedded("Original Unredacted Text"))
	redacted := pdffixture.Build(pdffixture.Embedded("Redacted Copy Text"))
	fid := k.file(coretest.Attorney, w.Matter, "statement.pdf", original, nil)
	copyID := k.file(coretest.Attorney, w.Matter, "statement (redacted).pdf", redacted, nil)
	fr := &fakeRedactor{copy: copyID}
	k.installFakeRedactor(fr)

	var st map[string]any
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/matters/"+w.Matter+"/redaction", w.Matter, nil), http.StatusOK), &st)
	if st["available"] != true {
		t.Fatalf("redaction status with a provider %#v", st)
	}
	var out map[string]any
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/matters/"+w.Matter+"/files/"+fid+"/redact", w.Matter, nil), http.StatusCreated), &out)
	if str(out["redacted_file_id"]) != copyID {
		t.Fatalf("redact %#v", out)
	}
	fr.mu.Lock()
	if len(fr.calls) != 1 {
		t.Fatalf("provider calls %#v", fr.calls)
	}
	in, _ := fr.calls[0]["input"].(map[string]any)
	if str(in["file_id"]) != fid || str(in["matter_id"]) != w.Matter || str(fr.calls[0]["request_id"]) == "" {
		t.Fatalf("contract envelope %#v", fr.calls[0])
	}
	fr.mu.Unlock()
	if k.downloadFile(coretest.Attorney, fid) != string(original) {
		t.Fatal("the original file changed")
	}

	k.want(k.do(coretest.Admin, "POST", "/api/matters/"+w.Matter+"/producibility/bulk", w.Matter, map[string]any{"file_ids": []string{fid}, "status": "discoverable"}), http.StatusOK)
	var prod map[string]any
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/matters/"+w.Matter+"/productions", w.Matter, map[string]any{
		"name": "Redacted production", "bates_prefix": "RD", "file_ids": []string{fid},
	}), http.StatusCreated), &prod)
	item := prod["items"].([]any)[0].(map[string]any)
	if str(item["file_id"]) != fid || str(item["redacted_file_id"]) != copyID {
		t.Fatalf("production item %#v", item)
	}
	text := pdfTextBytes(t, []byte(k.downloadFile(coretest.Staff, str(item["stamped_file_id"]))))
	if !strings.Contains(text, "Redacted Copy Text") || strings.Contains(text, "Original Unredacted Text") || !strings.Contains(text, "RD0001") {
		t.Fatalf("the production did not stamp the redacted copy: %q", text)
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM production_items WHERE file_id = $1 AND source_file_id = $2`, fid, copyID); n != 1 {
		t.Fatal("the production item doesn't record the copy it stamped")
	}
	page := k.want(k.do(coretest.Staff, "GET", "/productions?matter_id="+w.Matter, w.Matter, nil), http.StatusOK).Body
	if !strings.Contains(page, "Redacted copy") {
		t.Error("the productions page doesn't say the redacted copy went out")
	}

	if tr := k.As(coretest.Attorney).Do("POST", "/api/v1/files/"+copyID+"/trash", map[string]any{}); tr.Code >= 300 {
		t.Fatalf("trash the copy: %d %s", tr.Code, tr.Body)
	}
	r := k.do(coretest.Staff, "POST", "/api/matters/"+w.Matter+"/productions", w.Matter, map[string]any{
		"name": "After trash", "bates_prefix": "RD", "file_ids": []string{fid},
	})
	if r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body, "redact the file again") {
		t.Fatalf("a trashed copy must stop the production: %d %s", r.Code, r.Body)
	}
}

// Stamping an exhibit or creating a Bates production preserves an attorney_only source
// file's restriction on the stamped derivative so staff cannot open it, while copies of
// unrestricted files stay open to staff.
func TestProductionPreservesAttorneyOnlySource(t *testing.T) {
	k := installed(t)
	w := k.world()
	restricted := k.file(coretest.Attorney, w.Matter, "restricted-exhibit.pdf", minimalPDF(), map[string]any{"attorney_only": true})
	k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/producibility/bulk", w.Matter, map[string]any{"file_ids": []string{restricted}, "status": "discoverable"}), http.StatusOK)

	var asg map[string]any
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/exhibits", w.Matter, map[string]any{"file_id": restricted}), http.StatusCreated), &asg)
	var stamped map[string]any
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/exhibits/"+str(asg["id"])+"/stamp", w.Matter, nil), http.StatusOK), &stamped)
	stampedID := str(stamped["stamped_file_id"])
	if r := k.As(coretest.Staff).Do("GET", "/api/v1/files/"+stampedID, nil); r.Code != http.StatusNotFound && r.Code != http.StatusForbidden {
		t.Fatalf("staff opened stamped copy of attorney_only file: %d %s", r.Code, r.Body)
	}
	k.As(coretest.Attorney).Must(http.StatusOK, "GET", "/api/v1/files/"+stampedID, nil)

	var prod map[string]any
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/productions", w.Matter, map[string]any{
		"name": "Restricted production", "bates_prefix": "AO", "file_ids": []string{restricted},
	}), http.StatusCreated), &prod)
	item := prod["items"].([]any)[0].(map[string]any)
	batesID := str(item["stamped_file_id"])
	if r := k.As(coretest.Staff).Do("GET", "/api/v1/files/"+batesID, nil); r.Code != http.StatusNotFound && r.Code != http.StatusForbidden {
		t.Fatalf("staff opened Bates copy of attorney_only file: %d %s", r.Code, r.Body)
	}
	k.As(coretest.Attorney).Must(http.StatusOK, "GET", "/api/v1/files/"+batesID, nil)
}
