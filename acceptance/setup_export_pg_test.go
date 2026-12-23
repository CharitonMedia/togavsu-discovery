package acceptance

import (
	"net/http"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// The responses export without a firm template uses Discovery's plain layout with the
// matter's caption and the firm block; once the firm loads a responses template, the
// export fills that template instead. MOD-DSC-09's rules hold in both.
func TestSetupResponseExportLayouts(t *testing.T) {
	k := installed(t)
	w := k.world()
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "rogs-setup.pdf", k.fixture("served-1-rogs-only.md"))
	set := k.startSet(coretest.Attorney, w.Matter, fid, "requests_received")
	setID := str(set["id"])
	qid := str(k.getSet(coretest.Attorney, w.Matter, setID)["questions"].([]any)[0].(map[string]any)["id"])
	k.want(k.do(coretest.Staff, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/firm-answer", w.Matter, map[string]any{"answer": "Firm final answer."}), http.StatusOK)
	k.want(k.do(coretest.Staff, "PATCH", "/api/sets/"+setID+"/questions/"+qid+"/review", w.Matter, map[string]any{"objection_key": "overbroad"}), http.StatusOK)
	k.want(k.do(coretest.Admin, "POST", "/api/setup/attorneys", "", map[string]any{"name": "Jordan Testwell", "bar_number": "12345"}), http.StatusCreated)

	export := func() string {
		r := k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/export", w.Matter, nil), http.StatusCreated)
		var out map[string]any
		k.decode(r, &out)
		return docxLines(t, k.downloadFile(coretest.Attorney, str(out["file_id"])))
	}
	plain := export()
	for _, want := range []string{"AVERY SAMPLE,", "RILEY PLACEHOLDER,", "Case No. CV-26-001", "Petitioner's Answers and Responses to", "Firm final answer.",
		"This Interrogatory is overbroad.", "Subject to and without waiving", "Jordan Testwell, Bar No. 12345", "Attorney for Petitioner", "CERTIFICATE OF SERVICE"} {
		if !strings.Contains(plain, want) {
			t.Errorf("plain layout missing %q:\n%s", want, plain)
		}
	}
	k.loadTemplate("response", "Responses.docx", templateDOCX(t, "{{caption}}", "EXAMPLE LAW LLC RESPONSES TEMPLATE", "{{role}}'s {{heading}}", "{{body}}", "{{signature_block}}", "{{signature}}"))
	firm := export()
	for _, want := range []string{"EXAMPLE LAW LLC RESPONSES TEMPLATE", "Petitioner's Answers and Responses", "AVERY SAMPLE,", "Firm final answer.", "Subject to and without waiving", "Attorney for Petitioner"} {
		if !strings.Contains(firm, want) {
			t.Errorf("firm template export missing %q:\n%s", want, firm)
		}
	}
	if strings.Contains(firm, "{{") || strings.Contains(firm, "CERTIFICATE OF SERVICE") {
		t.Errorf("firm template export:\n%s", firm)
	}
}

// Serving a production uses the firm's uploaded privilege_log DOCX template when present,
// filling the caption, production title and privilege entries.
func TestSetupPrivilegeLogTemplateOnServeProduction(t *testing.T) {
	k := installed(t)
	w := k.world()

	k.loadTemplate("privilege_log", "Privilege Log.docx", templateDOCX(t,
		"{{caption}}",
		"EXAMPLE LAW LLC PRIVILEGE LOG",
		"Production: {{title}}",
		"{{body}}",
		"{{signature_block}}",
	))
	if !done(k.setupLines(coretest.Staff)["template_privilege_log"]) {
		t.Fatal("privilege_log line isn't Done after upload")
	}

	f1 := k.file(coretest.Attorney, w.Matter, "records.pdf", minimalPDF(), nil)
	k.want(k.do(coretest.Admin, "POST", "/api/matters/"+w.Matter+"/producibility/bulk", w.Matter, map[string]any{
		"file_ids": []string{f1}, "status": "discoverable",
	}), http.StatusOK)
	k.want(k.do(coretest.Attorney, "POST", "/api/matters/"+w.Matter+"/privilege-log", w.Matter, map[string]any{
		"description": "Email with counsel about strategy", "basis": "attorney-client",
	}), http.StatusCreated)

	var prod map[string]any
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/matters/"+w.Matter+"/productions", w.Matter, map[string]any{
		"name": "First Production", "file_ids": []string{f1},
	}), http.StatusCreated), &prod)
	pid := str(prod["id"])

	var served map[string]any
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/matters/"+w.Matter+"/productions/"+pid+"/serve", w.Matter, nil), http.StatusOK), &served)
	logID := str(served["privilege_log_file_id"])
	if logID == "" {
		t.Fatalf("privilege_log_file_id missing: %v", served)
	}
	raw := k.downloadFile(coretest.Staff, logID)
	if !strings.HasPrefix(raw, "PK") {
		t.Fatalf("served privilege log is not a DOCX: %q", raw[:min(40, len(raw))])
	}
	text := docxLines(t, raw)
	for _, want := range []string{"AVERY SAMPLE,", "EXAMPLE LAW LLC PRIVILEGE LOG", "Production: First Production",
		"Email with counsel about strategy", "Basis: attorney-client."} {
		if !strings.Contains(text, want) {
			t.Errorf("served privilege log missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "{{") {
		t.Errorf("served privilege log has an unfilled merge field:\n%s", text)
	}
}
