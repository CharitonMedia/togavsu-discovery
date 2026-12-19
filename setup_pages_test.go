package discovery

import (
	"strings"
	"testing"
	"time"
)

// setupSamples draws every setup page with data shaped like its handler's, for an admin
// and for staff, who see everything read-only.
func setupSamples(t *testing.T, v viewer) map[string]pageData {
	t.Helper()
	s := &Server{}
	admin := v.admin()
	head := func(title string) pageHead { return setupHead(title, "Subtitle line.") }
	base := func(title string, data map[string]any) pageData {
		data["CanEdit"], data["ReadOnly"], data["Back"] = admin, staffReadOnly, "/m/discovery/admin/setup?context=x"
		return pageData{Title: title, Context: "ctx-token", CSRF: "csrf", Viewer: v, Head: head(title), Nav: s.nav(v, "ctx-token", "", "setup"), Data: data}
	}
	checked := time.Date(2026, time.December, 19, 0, 0, 0, 0, time.UTC)
	lines := []setupLine{
		{Key: "firm_block", Section: sectionFirm, Name: "Firm block", About: "About it.", Detail: "Still needs an attorney with a bar number.", Button: "Finish the firm block", Href: "/m/discovery/admin/setup/firm?context=x"},
		{Key: "caption", Section: sectionFirm, Name: "Caption builder", About: "About it.", Done: true, Detail: "Box on the left layout saved.", Button: "Review the caption", Href: "/m/discovery/admin/setup/caption?context=x"},
		{Key: "template_motion", Section: sectionTemplates, Name: "Motion to compel template", About: "Use.", Detail: "No template loaded.", Button: "Upload the template", Href: "/x"},
		{Key: "checklists", Section: sectionLibrary, Name: "Firm checklists", About: "About it.", Detail: "Comes with a later Discovery update."},
	}
	fb := firmBlock{Name: "Example Law LLC", Address: "100 Main St\nTestville, MO 65000", Readable: true,
		Attorneys: []firmAttorney{{ID: "a1", Name: "Jordan Testwell", BarNumber: "12345"}, {ID: "a2", Name: "Pat Example"}}}
	in := captionInput{Court: "Circuit Court", CaseNumber: "2026-0001", ClientNames: []string{"Avery Sample"}, OpposingNames: []string{"Riley Placeholder"}, ClientRole: "Petitioner"}
	matters := []matterChoice{{ID: "m1", Label: "2026-0001 Sample v. Placeholder", Current: true}}
	loaded := firmTemplate{Kind: "motion", FileID: "f1", FileName: "Motion to compel.docx", Fields: []string{"body", "made_up"}, UpdatedAt: checked}
	var tvs []templateView
	for _, slot := range templateSlots {
		tv := templateView{templateSlot: slot, List: slot.Fields()}
		if slot.Kind == "motion" || slot.Kind == "entry_of_appearance" {
			ft := loaded
			tv.Loaded, tv.Template, tv.Unknown = true, &ft, unknownFields(slot, ft.Fields)
		}
		tvs = append(tvs, tv)
	}
	objs := []objectionView{{objectionRow: objectionRow{Key: "vague", Label: "Vague", Body: "This {{request_noun}} is vague."}, Preview: "This Interrogatory is vague."}}
	groups := []settingsView{
		{Key: "deadlines", Name: "Deadline settings", About: "How.", Readable: true, CheckedAt: &checked, Settings: []settingRow{{Key: "response_days", Label: "Days to respond after service", Value: "30", Default: "30"}}},
		{Key: "reminders", Name: "Reminder settings", About: "When.", Readable: false, Settings: []settingRow{}},
		{Key: "notices", Name: "Notice recipients", About: "Who.", Readable: true, Settings: []settingRow{{Key: "notify_on_submit", Label: "User ids to notify", Value: ""}}},
	}
	return map[string]pageData{
		"setup-checklist":    base("Setup", map[string]any{"Sections": groupLines(lines), "Progress": setupProgress(lines)}),
		"setup-firm":         base("Firm block", map[string]any{"Firm": fb, "Missing": joinWords(fb.Missing()), "CoreFirm": coreFirmLink}),
		"setup-firm/0":       base("Firm block", map[string]any{"Firm": firmBlock{Reason: profileUnreadable}, "Missing": "the firm profile", "CoreFirm": coreFirmLink}),
		"setup-caption":      base("Caption builder", map[string]any{"Settings": defaultCaption(), "Shown": defaultCaption(), "ShownName": "Box on the left", "Layouts": captionLayouts, "Matters": matters, "MatterName": matters[zero].Label, "Preview": buildCaption(defaultCaption(), in)}),
		"setup-caption/0":    base("Caption builder", map[string]any{"Settings": captionSettings{Layout: captionCentered, Saved: true}, "Shown": captionSettings{Layout: captionCentered}, "ShownName": "Centered", "Layouts": captionLayouts, "Matters": []matterChoice(nil)}),
		"setup-caption/c":    base("Caption builder", map[string]any{"Settings": defaultCaption(), "Shown": captionSettings{Layout: captionCentered}, "ShownName": "Centered", "Layouts": captionLayouts, "Matters": matters, "MatterName": matters[zero].Label, "Preview": buildCaption(captionSettings{Layout: captionCentered}, in)}),
		"setup-templates":    base("Templates", map[string]any{"Templates": tvs, "Matters": matters}),
		"setup-objections":   base("Objection library", map[string]any{"Objections": []objectionRow{objs[zero].objectionRow}, "Views": objs}),
		"setup-objections/0": base("Objection library", map[string]any{"Objections": []objectionRow(nil), "Views": []objectionView(nil)}),
		"admin/views":        base("Objection library", map[string]any{"Objections": []objectionRow{objs[zero].objectionRow}, "Views": objs}),
		"setup-settings":     base("Settings", map[string]any{"Groups": groups, "Notify": []string(nil), "CoreSettings": coreSettingsLink}),
		"setup-settings/n":   base("Settings", map[string]any{"Groups": groups, "Notify": []string{"Jordan Testwell"}, "CoreSettings": coreSettingsLink}),
	}
}

func TestSetupPagesDraw(t *testing.T) {
	for _, v := range []viewer{{UserID: "u1", Roles: []string{"admin"}, Token: "ctx-token"}, {UserID: "u2", Roles: []string{"staff"}, Token: "ctx-token"}} {
		for key, data := range setupSamples(t, v) {
			where := v.Roles[zero] + " " + key
			page := drawPage(t, key, data)
			checkMarkup(t, where, page)
			for _, m := range textRE.FindAllStringSubmatch(page, -1) {
				checkCopy(t, where, m[1])
			}
			if strings.Contains(page, "<no value>") {
				t.Errorf("%s: a template printed <no value>", where)
			}
			if strings.Contains(page, " style=") {
				t.Errorf("%s: an inline style", where)
			}
			// Filling a matter template is document work, open to everyone; every other
			// form changes setup.
			posts := strings.Count(page, `method="post"`) - strings.Count(page, `/draft" class="setup-pick"`)
			if v.admin() && posts == zero && key != "setup-checklist" && key != "setup-firm/0" && key != "setup-caption/0" && key != "setup-objections/0" {
				t.Errorf("%s: an admin has no form to change anything", where)
			}
			if !v.admin() {
				if posts != zero {
					t.Errorf("%s: staff see %d forms that change setup", where, posts)
				}
				if !strings.Contains(page, staffReadOnly) {
					t.Errorf("%s: staff aren't told the page is read-only", where)
				}
			}
		}
	}
}

func TestSetupChecklistPageShowsEveryLine(t *testing.T) {
	sp := setupSamples(t, viewer{Roles: []string{"admin"}, Token: "ctx-token"})
	page := drawPage(t, "setup-checklist", sp["setup-checklist"])
	for _, want := range []string{"Firm block", "Caption builder", "Motion to compel template", "Firm checklists", ">To do<", ">Done<", "1 of 4",
		"Finish the firm block", "Comes with a later Discovery update."} {
		if !strings.Contains(page, want) {
			t.Errorf("checklist page missing %q", want)
		}
	}
	tmpl := drawPage(t, "setup-templates", sp["setup-templates"])
	for _, want := range []string{"{{caption}}", "{{made_up}}", "Download", "Replace", "Upload", "File it on the matter", `enctype="multipart/form-data"`} {
		if !strings.Contains(tmpl, want) {
			t.Errorf("templates page missing %q", want)
		}
	}
	capPage := drawPage(t, "setup-caption", sp["setup-caption"])
	if !strings.Contains(capPage, "AVERY SAMPLE,") || !strings.Contains(capPage, "setup-caption-box") || !strings.Contains(capPage, "Case No. 2026-0001") {
		t.Error("caption preview missing")
	}
}

// The left navigation's Setup item opens the checklist, and the checklist's lines for
// firm checklists and local rules link to their pages only once those routes exist.
func TestSetupNavAndPendingLines(t *testing.T) {
	s := &Server{}
	nav := s.nav(viewer{Roles: []string{"admin"}}, "x", "", "setup")
	found := false
	for _, it := range nav {
		if it.Key == "setup" {
			found = true
			if !strings.Contains(it.Href, "/admin/setup?") || !it.Current {
				t.Errorf("Setup nav %+v", it)
			}
		}
	}
	if !found {
		t.Fatal("no Setup item")
	}
	for _, p := range []string{"/admin/setup", "/admin/library", "/admin/setup/templates"} {
		if _, ok := s.pageRoute(p); !ok {
			t.Errorf("no page at %s", p)
		}
	}
	for _, p := range []string{"/admin/setup", "/admin/setup/firm", "/admin/setup/caption", "/admin/setup/templates", "/admin/setup/objections", "/admin/setup/settings"} {
		if rt, _ := s.pageRoute(p); rt.Admin {
			t.Errorf("%s is admin-only; every firm user may see setup", p)
		}
	}
	for _, rt := range s.setupRoutes() {
		if rt.Method != "GET" && !rt.Admin && rt.Op != "draftFromTemplate" {
			t.Errorf("%s %s changes setup but isn't admin-only", rt.Method, rt.Path)
		}
	}
}
