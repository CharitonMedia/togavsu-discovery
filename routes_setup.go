package discovery

// Slice K (setup): the setup checklist and the screens it points to. Pages are open to
// every firm user, who can see everything; every change is an admin-only endpoint, since
// only admins change settings.
func init() { registerRoutes("setup", (*Server).setupRoutes) }

func (s *Server) setupRoutes() []route {
	return []route{
		{Method: "GET", Path: "/admin/setup", Summary: "Setup checklist", Page: true, h: s.setupPage},
		{Method: "GET", Path: "/admin/setup/firm", Summary: "Firm block", Page: true, h: s.setupFirmPage},
		{Method: "GET", Path: "/admin/setup/caption", Summary: "Caption builder", Query: []string{"matter_id", "layout"}, Page: true, h: s.setupCaptionPage},
		{Method: "GET", Path: "/admin/setup/templates", Summary: "Templates", Page: true, h: s.setupTemplatesPage},
		{Method: "GET", Path: "/admin/setup/objections", Summary: "Objection library", Page: true, h: s.setupObjectionsPage},
		{Method: "GET", Path: "/admin/setup/settings", Summary: "Deadline, reminder and notice settings", Page: true, h: s.setupSettingsPage},

		{Method: "GET", Path: "/api/setup", Op: "getSetupChecklist", Summary: "The setup checklist: every item, Done or To do, with the page that finishes it", h: s.getSetupChecklist},

		{Method: "GET", Path: "/api/setup/firm-block", Op: "getFirmBlock", Summary: "The firm block: the core firm profile, the attorneys with bar numbers and the merge fields they fill", h: s.getFirmBlock},
		{Method: "POST", Path: "/api/setup/attorneys", Op: "addFirmAttorney", In: attorneyInput{}, Require: []string{"name"}, Summary: "Add an attorney to the firm block", Admin: true, h: s.addFirmAttorney},
		{Method: "POST", Path: "/api/setup/attorneys/{id}", Op: "updateFirmAttorney", In: attorneyInput{}, Require: []string{"name"}, Summary: "Change an attorney on the firm block", Admin: true, h: s.updateFirmAttorney},
		{Method: "POST", Path: "/api/setup/attorneys/{id}/remove", Op: "removeFirmAttorney", Summary: "Remove an attorney from the firm block", Admin: true, h: s.removeFirmAttorney},

		{Method: "GET", Path: "/api/setup/caption", Op: "getCaptionSettings", Summary: "The caption layout the firm saved, and the layouts to pick from", h: s.getCaptionSettings},
		{Method: "POST", Path: "/api/setup/caption", Op: "saveCaptionSettings", In: captionInputBody{}, Require: []string{"layout"}, Summary: "Save the caption layout (box or centered), heading and case number label", Admin: true, h: s.saveCaptionSettings},
		{Method: "GET", Path: "/api/matters/{matter_id}/caption", Op: "previewCaption", Query: []string{"layout"}, Summary: "The caption for a matter in the firm's layout", h: s.previewCaption},

		{Method: "GET", Path: "/api/setup/templates", Op: "listTemplates", Summary: "Every template slot, whether the firm loaded it, and the merge fields it can use", h: s.listTemplates},
		{Method: "POST", Path: "/api/setup/templates/{kind}", Op: "uploadTemplate", Upload: true, Summary: "Upload or replace the firm's DOCX template for a slot", Admin: true, h: s.uploadTemplate},
		{Method: "GET", Path: "/api/setup/templates/{kind}/download", Op: "downloadTemplate", Summary: "Download the firm's template for a slot", h: s.downloadTemplate},
		{Method: "POST", Path: "/api/setup/templates/{kind}/remove", Op: "removeTemplate", Summary: "Remove the firm's template from a slot", Admin: true, h: s.removeTemplate},
		{Method: "POST", Path: "/api/setup/templates/{kind}/draft", Op: "draftFromTemplate", In: draftTemplateInput{}, Require: []string{"matter_id"}, Summary: "Fill a matter template (entry of appearance, notice of hearing, continuance) and file it on the matter", h: s.draftFromTemplate},

		{Method: "POST", Path: "/api/objections", Op: "saveObjection", In: saveObjectionInput{}, Require: []string{"label", "body"}, Summary: "Add an objection, or save one already in the library when key names it", Admin: true, h: s.saveObjection},
		{Method: "POST", Path: "/api/objections/{key}/remove", Op: "removeObjection", Summary: "Remove an objection from the library", Admin: true, h: s.removeObjection},
		{Method: "GET", Path: "/api/objections/preview", Op: "previewObjection", Query: []string{"body", "party", "item_type"}, Summary: "Fill objection wording with a party role and request kind", h: s.previewObjection},

		{Method: "GET", Path: "/api/setup/settings", Op: "getSetupSettings", Summary: "Deadline, reminder and notice settings with their values and when an admin checked them", h: s.getSetupSettings},
		{Method: "POST", Path: "/api/setup/settings/{group}/confirm", Op: "confirmSetupSettings", Summary: "Mark a group of settings (deadlines or reminders) checked", Admin: true, h: s.confirmSetupSettings},
	}
}
