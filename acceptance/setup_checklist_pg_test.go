package acceptance

import (
	"net/http"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

var setupKeys = []string{"firm_block", "caption", "template_entry_of_appearance", "template_notice_of_hearing", "template_continuance",
	"template_motion", "template_letter", "template_response", "template_supplemental", "template_privilege_log",
	"objections", "deadlines", "reminders", "checklists", "local_rules", "notices"}

// MOD-DSC-31 The setup checklist shows every item; no template ships; the motion button
// names the missing template.
func TestMODDSC31SetupChecklist(t *testing.T) {
	k := installed(t)
	w := k.world()
	lines := k.setupLines(coretest.Admin)
	for _, key := range setupKeys {
		l, ok := lines[key]
		if !ok {
			t.Fatalf("checklist has no %s line: %v", key, lines)
		}
		if str(l["name"]) == "" || str(l["detail"]) == "" {
			t.Errorf("%s line has no name or detail: %v", key, l)
		}
		// No template ships: every template line starts To do.
		if strings.HasPrefix(key, "template_") && done(l) {
			t.Errorf("%s is Done on a fresh install", key)
		}
	}
	if len(lines) != len(setupKeys) {
		t.Errorf("checklist has %d lines, want %d", len(lines), len(setupKeys))
	}
	for _, key := range []string{"firm_block", "caption", "template_motion", "objections", "deadlines", "notices"} {
		if !strings.HasPrefix(str(lines[key]["page"]), "/m/discovery/admin/setup/") {
			t.Errorf("%s line has no page to finish it: %v", key, lines[key])
		}
	}
	// Firm checklists and local rules link out only once their pages are here.
	for _, key := range []string{"checklists", "local_rules"} {
		if p := str(lines[key]["page"]); p != "" && !strings.HasPrefix(p, "/m/discovery/admin/") {
			t.Errorf("%s page %q", key, p)
		}
	}
	if n := k.moduleCount(`SELECT count(*) FROM templates WHERE origin = 'firm'`); n != 0 {
		t.Fatalf("%d firm templates on a fresh install", n)
	}
	for name := range shipped(t) {
		if strings.HasSuffix(name, ".docx") || strings.Contains(name, "template") {
			t.Errorf("the package ships %s", name)
		}
	}

	// The motion and letter refuse with the template to add, before anything is filed.
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "answers-31.pdf", k.fixture("answers-1.md"))
	id := str(k.startSet(coretest.Attorney, w.Matter, fid, "answers_received")["id"])
	for path, want := range map[string]string{"/motion": "Add your motion to compel template on the Setup screen.", "/letter": "Add your Golden Rule letter template on the Setup screen."} {
		r := k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+path, w.Matter, nil), http.StatusUnprocessableEntity)
		var out map[string]any
		k.decode(r, &out)
		if str(out["code"]) != "template_missing" || str(out["message"]) != want || str(out["setup_page"]) == "" {
			t.Fatalf("%s without a template: %v", path, out)
		}
	}

	// Staff see the checklist page read-only; the admin sees the buttons.
	staffPage := k.want(k.do(coretest.Staff, "GET", "/admin/setup", "", nil), http.StatusOK)
	adminPage := k.want(k.do(coretest.Admin, "GET", "/admin/setup", "", nil), http.StatusOK)
	for _, l := range lines {
		if !strings.Contains(staffPage.Body, str(l["name"])) {
			t.Errorf("staff checklist page lacks %s", str(l["name"]))
		}
	}
	if !strings.Contains(staffPage.Body, "Only an admin can change setup") || !strings.Contains(staffPage.Body, ">To do<") {
		t.Error("staff checklist page isn't read-only or shows no To do")
	}
	if !strings.Contains(adminPage.Body, "Upload the template") || strings.Contains(adminPage.Body, "Only an admin can change setup") {
		t.Error("admin checklist page lacks its buttons")
	}
	for _, p := range []string{"/admin/setup/firm", "/admin/setup/caption", "/admin/setup/templates", "/admin/setup/objections", "/admin/setup/settings", "/admin/library"} {
		k.want(k.do(coretest.Admin, "GET", p, "", nil), http.StatusOK)
		if p != "/admin/library" {
			k.want(k.do(coretest.Staff, "GET", p, "", nil), http.StatusOK)
		}
	}
}

// Uploading a template turns its line Done; replace, download and remove work; the motion
// is then filled from it with the matter's caption.
func TestSetupTemplateLifecycle(t *testing.T) {
	k := installed(t)
	w := k.world()
	// A file that isn't a Word document is refused.
	k.want(k.do(coretest.Admin, "POST", "/api/setup/templates/motion", "", &form{fileName: "motion.txt", data: []byte("{{body}}")}), http.StatusUnprocessableEntity)
	k.want(k.do(coretest.Admin, "POST", "/api/setup/templates/no_such_slot", "", &form{fileName: "x.docx", data: testMotionTemplate(t)}), http.StatusNotFound)

	up := k.loadTemplate("motion", "Example motion.docx", templateDOCX(t, "{{caption}}", "{{role}}'s Motion to Compel", "{{body}}", "{{typo_field}}"))
	if unknown, _ := up["unknown_fields"].([]any); len(unknown) != 1 || unknown[0] != "typo_field" {
		t.Fatalf("upload should name the field Discovery doesn't fill: %v", up)
	}
	if !done(k.setupLines(coretest.Staff)["template_motion"]) {
		t.Fatal("motion line isn't Done after the upload")
	}
	r := k.want(k.do(coretest.Staff, "GET", "/api/setup/templates", "", nil), http.StatusOK)
	if !strings.Contains(r.Body, `"loaded":true`) || !strings.Contains(r.Body, `"name":"caption"`) {
		t.Fatalf("listTemplates: %s", r.Body)
	}
	dl := k.want(k.do(coretest.Staff, "GET", "/api/setup/templates/motion/download", "", nil), http.StatusOK)
	if !strings.HasPrefix(dl.Body, "PK") {
		t.Fatal("download isn't the DOCX")
	}

	// Replace keeps one active template per slot.
	k.loadTemplate("motion", "Example motion v2.docx", testMotionTemplate(t))
	if n := k.moduleCount(`SELECT count(*) FROM templates WHERE kind = 'motion' AND active AND origin = 'firm'`); n != 1 {
		t.Fatalf("%d active motion templates after replace", n)
	}
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "answers-lc.pdf", k.fixture("answers-1.md"))
	id := str(k.startSet(coretest.Attorney, w.Matter, fid, "answers_received")["id"])
	r = k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/motion", w.Matter, nil), http.StatusCreated)
	var out map[string]any
	k.decode(r, &out)
	text := docxLines(t, k.downloadFile(coretest.Attorney, str(out["file_id"])))
	for _, want := range []string{"AVERY SAMPLE,", "RILEY PLACEHOLDER,", "Petitioner", "Respondent", "CV-26-001", "Example Law LLC test motion.", "COUNT I", "COUNT II"} {
		if !strings.Contains(text, want) {
			t.Errorf("motion missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "{{") {
		t.Errorf("motion has an unfilled field:\n%s", text)
	}

	// Remove empties the slot; the motion refuses again.
	k.want(k.do(coretest.Admin, "POST", "/api/setup/templates/motion/remove", "", nil), http.StatusOK)
	if done(k.setupLines(coretest.Admin)["template_motion"]) {
		t.Fatal("motion line Done after remove")
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/motion", w.Matter, nil), http.StatusUnprocessableEntity)
	k.want(k.do(coretest.Admin, "POST", "/api/setup/templates/motion/remove", "", nil), http.StatusNotFound)
}

// Matter templates fill for a matter and file on it; the caption comes from the matter.
func TestSetupMatterTemplateAndCaption(t *testing.T) {
	k := installed(t)
	w := k.world()
	k.want(k.do(coretest.Staff, "POST", "/api/setup/templates/entry_of_appearance/draft", "", map[string]any{"matter_id": w.Matter}), http.StatusUnprocessableEntity)
	k.loadTemplate("entry_of_appearance", "Entry.docx", templateDOCX(t, "{{caption}}", "Entry of appearance for {{client_name}} in {{matter}}.", "{{signature_block}}"))
	r := k.want(k.do(coretest.Staff, "POST", "/api/setup/templates/entry_of_appearance/draft", "", map[string]any{"matter_id": w.Matter}), http.StatusCreated)
	var out map[string]any
	k.decode(r, &out)
	text := docxLines(t, k.downloadFile(coretest.Staff, str(out["file_id"])))
	if !strings.Contains(text, "Entry of appearance for Avery Sample in Sample v. Placeholder.") || !strings.Contains(text, "AVERY SAMPLE,") {
		t.Fatalf("entry of appearance:\n%s", text)
	}
	// Staff filed it, and staff can see it: no attorney-only default.
	var f map[string]any
	k.want(k.coreJSON(coretest.Staff, "/api/v1/files/"+str(out["file_id"]), &f), http.StatusOK)
	if f["attorney_only"] == true {
		t.Error("a filled template was filed attorney-only")
	}
	// Set templates aren't filled for a bare matter.
	k.want(k.do(coretest.Staff, "POST", "/api/setup/templates/motion/draft", "", map[string]any{"matter_id": w.Matter}), http.StatusNotFound)

	// The caption: preview in both layouts, then the firm's saved heading.
	r = k.want(k.do(coretest.Staff, "GET", "/api/matters/"+w.Matter+"/caption", "", nil), http.StatusOK)
	k.decode(r, &out)
	if str(out["layout"]) != "box" || !strings.Contains(str(out["text"]), "AVERY SAMPLE,") || !strings.Contains(str(out["text"]), "Case No. CV-26-001") {
		t.Fatalf("caption preview %v", out)
	}
	if done(k.setupLines(coretest.Admin)["caption"]) {
		t.Fatal("caption Done before a layout is saved")
	}
	for _, upper := range []bool{false, true} {
		k.want(k.do(coretest.Admin, "POST", "/api/setup/caption", "", map[string]any{"layout": "box", "upper_names": upper}), http.StatusOK)
		resp := k.want(k.do(coretest.Admin, "GET", "/api/setup/caption", "", nil), http.StatusOK)
		var got map[string]any
		k.decode(resp, &got)
		if got["caption"].(map[string]any)["upper_names"] != upper {
			t.Fatalf("upper_names %v: %v", upper, got)
		}
	}
	k.want(k.do(coretest.Admin, "POST", "/api/setup/caption", "", map[string]any{"layout": "centered", "heading": "IN THE {{court}} OF {{county}} COUNTY", "case_label": "Cause No.", "upper_names": "false"}), http.StatusOK)
	r = k.want(k.do(coretest.Staff, "GET", "/api/matters/"+w.Matter+"/caption", "", nil), http.StatusOK)
	k.decode(r, &out)
	txt := str(out["text"])
	if str(out["layout"]) != "centered" || !strings.Contains(txt, "IN THE Circuit Court OF Testcounty COUNTY") || !strings.Contains(txt, "Avery Sample,") || !strings.Contains(txt, "Cause No. CV-26-001") {
		t.Fatalf("saved caption %v", out)
	}
	if !done(k.setupLines(coretest.Admin)["caption"]) {
		t.Fatal("caption not Done after saving")
	}
	k.want(k.do(coretest.Admin, "POST", "/api/setup/caption", "", map[string]any{"layout": "sideways"}), http.StatusUnprocessableEntity)
	page := k.want(k.do(coretest.Staff, "GET", "/admin/setup/caption?matter_id="+w.Matter, "", nil), http.StatusOK)
	if !strings.Contains(page.Body, "Avery Sample,") || !strings.Contains(page.Body, "setup-caption-centered") {
		t.Error("caption page preview")
	}
}

// Only admins change setup; staff and attorneys see it all (MOD-DSC-34). The firm block,
// objection library and settings checks turn their lines Done from real data.
func TestSetupAdminOnlyChanges(t *testing.T) {
	k := installed(t)
	k.world()
	for _, who := range []string{coretest.Staff, coretest.Attorney} {
		for _, c := range []struct {
			method, path string
			body         any
		}{
			{"POST", "/api/setup/attorneys", map[string]any{"name": "Jordan Testwell", "bar_number": "12345"}},
			{"POST", "/api/setup/caption", map[string]any{"layout": "box"}},
			{"POST", "/api/setup/templates/motion", &form{fileName: "m.docx", data: testMotionTemplate(t)}},
			{"POST", "/api/setup/templates/motion/remove", nil},
			{"POST", "/api/objections", map[string]any{"label": "Test objection", "body": "This {{request_noun}} is a test."}},
			{"POST", "/api/objections/vague/remove", nil},
			{"PUT", "/api/objections/vague", map[string]any{"body": "Changed."}},
			{"POST", "/api/setup/settings/deadlines/confirm", nil},
		} {
			k.want(k.do(who, c.method, c.path, "", c.body), http.StatusNotFound)
		}
		for _, p := range []string{"/api/setup", "/api/setup/firm-block", "/api/setup/caption", "/api/setup/templates", "/api/setup/settings", "/api/objections"} {
			k.want(k.do(who, "GET", p, "", nil), http.StatusOK)
		}
		page := k.want(k.do(who, "GET", "/admin/setup/firm", "", nil), http.StatusOK)
		if strings.Contains(page.Body, `action="/m/discovery/api/setup/attorneys"`) {
			t.Errorf("%s see the add attorney form", who)
		}
	}

	// The firm block: attorneys are the module's; the rest is the core's firm profile.
	if done(k.setupLines(coretest.Admin)["firm_block"]) {
		t.Fatal("firm block Done with no attorneys")
	}
	r := k.want(k.do(coretest.Admin, "POST", "/api/setup/attorneys", "", map[string]any{"name": "Jordan Testwell", "bar_number": "12345", "email": "jordan@example.test"}), http.StatusCreated)
	var added map[string]any
	k.decode(r, &added)
	k.want(k.do(coretest.Admin, "POST", "/api/setup/attorneys", "", map[string]any{"bar_number": "1"}), http.StatusUnprocessableEntity)
	r = k.want(k.do(coretest.Staff, "GET", "/api/setup/firm-block", "", nil), http.StatusOK)
	var fb struct {
		Firm struct {
			Readable  bool             `json:"profile_readable"`
			Name      string           `json:"firm_name"`
			Attorneys []map[string]any `json:"attorneys"`
		} `json:"firm_block"`
		Done    bool              `json:"done"`
		Missing []string          `json:"missing"`
		Fields  map[string]string `json:"fields"`
	}
	k.decode(r, &fb)
	if len(fb.Firm.Attorneys) != 1 || !strings.Contains(fb.Fields["signature_block"], "Jordan Testwell, Bar No. 12345") {
		t.Fatalf("firm block %+v", fb)
	}
	if fb.Firm.Readable {
		// With firm read access the profile fills the rest and the line is Done.
		if fb.Firm.Name != "Example Law LLC" || !fb.Done || !strings.Contains(fb.Fields["firm_block"], "100 Main St") {
			t.Fatalf("readable firm profile %+v", fb)
		}
	} else if fb.Done || len(fb.Missing) != 1 || fb.Missing[0] != "the firm profile" {
		t.Fatalf("unreadable firm profile %+v", fb)
	}
	if done(k.setupLines(coretest.Admin)["firm_block"]) != fb.Done {
		t.Fatal("checklist and firm block disagree")
	}
	k.want(k.do(coretest.Admin, "POST", "/api/setup/attorneys/"+str(added["id"]), "", map[string]any{"name": "Jordan Testwell", "bar_number": "54321"}), http.StatusOK)
	k.want(k.do(coretest.Admin, "POST", "/api/setup/attorneys/"+str(added["id"])+"/remove", "", nil), http.StatusOK)
	k.want(k.do(coretest.Admin, "POST", "/api/setup/attorneys/"+str(added["id"])+"/remove", "", nil), http.StatusNotFound)

	// The objection library: add, edit, preview, remove.
	r = k.want(k.do(coretest.Admin, "POST", "/api/objections", "", map[string]any{"label": "Test objection", "body": "{{party}} objects: this {{request_noun}} is a test."}), http.StatusCreated)
	var obj map[string]any
	k.decode(r, &obj)
	if str(obj["key"]) != "test_objection" || str(obj["preview"]) != "Petitioner objects: this Interrogatory is a test." {
		t.Fatalf("saveObjection %v", obj)
	}
	k.want(k.do(coretest.Admin, "POST", "/api/objections", "", map[string]any{"label": "Test objection", "body": "Again."}), http.StatusConflict)
	k.want(k.do(coretest.Admin, "POST", "/api/objections", "", map[string]any{"key": "test_objection", "label": "Test objection", "body": "Edited {{request_noun}}."}), http.StatusOK)
	r = k.want(k.do(coretest.Staff, "GET", "/api/objections/preview?body=Edited+%7B%7Brequest_noun%7D%7D.&item_type=request_for_production", "", nil), http.StatusOK)
	if !strings.Contains(r.Body, `"text":"Edited Request."`) {
		t.Fatalf("preview %s", r.Body)
	}
	k.want(k.do(coretest.Admin, "POST", "/api/objections/test_objection/remove", "", nil), http.StatusOK)
	r = k.want(k.do(coretest.Staff, "GET", "/api/objections", "", nil), http.StatusOK)
	if strings.Contains(r.Body, "test_objection") {
		t.Fatal("removed objection still listed")
	}
	if !done(k.setupLines(coretest.Admin)["objections"]) {
		t.Fatal("objection line To do with objections in the library")
	}

	// Deadline settings: To do until an admin marks them checked.
	lines := k.setupLines(coretest.Admin)
	if done(lines["deadlines"]) || done(lines["notices"]) {
		t.Fatalf("settings lines Done before anyone checked: %v %v", lines["deadlines"], lines["notices"])
	}
	k.want(k.do(coretest.Admin, "POST", "/api/setup/settings/deadlines/confirm", "", nil), http.StatusOK)
	k.want(k.do(coretest.Admin, "POST", "/api/setup/settings/notices/confirm", "", nil), http.StatusNotFound)
	if !done(k.setupLines(coretest.Staff)["deadlines"]) {
		t.Fatal("deadlines not Done after the check")
	}
	r = k.want(k.do(coretest.Staff, "GET", "/api/setup/settings", "", nil), http.StatusOK)
	if !strings.Contains(r.Body, `"key":"response_days"`) || !strings.Contains(r.Body, "Days to respond after service") || !strings.Contains(r.Body, "tab=modules") {
		t.Fatalf("settings %s", r.Body)
	}
}
