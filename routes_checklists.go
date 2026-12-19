package discovery

// Slice K2 (checklists): firm checklists, checklist sets on a matter, and courts' local
// rules with their reference panel. Viewing is open to every firm user; adding,
// replacing, renaming and removing checklists and local rules are admin changes.
func init() { registerRoutes("checklists", (*Server).checklistsRoutes) }

func (s *Server) checklistsRoutes() []route {
	return []route{
		{Method: "GET", Path: "/admin/checklists", Summary: "Firm checklists", Page: true, h: s.checklistsAdminPage},
		{Method: "GET", Path: "/admin/checklists/{id}", Summary: "One firm checklist, or a draft's preview", Page: true, h: s.checklistPage},
		{Method: "GET", Path: "/checklists", Summary: "Put a firm checklist on a matter", Page: true, h: s.matterChecklistsPage},
		{Method: "GET", Path: "/admin/local-rules", Summary: "Courts' local rules", Page: true, h: s.localRulesAdminPage},
		{Method: "GET", Path: "/admin/local-rules/{id}", Summary: "One court's local rules", Page: true, h: s.localRulesCourtPage},
		{Method: "GET", Path: "/sets/{id}/local-rules", Summary: "Local rules for a set's court", Page: true, h: s.setLocalRulesPage},

		{Method: "GET", Path: "/api/checklists", Op: "listChecklists", Query: []string{"drafts"}, Summary: "List firm checklists (drafts=1 adds drafts waiting for their preview)", h: s.listChecklists},
		{Method: "POST", Path: "/api/checklists/preview", Op: "previewChecklist", Query: []string{"name"}, Upload: true, Summary: "Read a .txt or .ts checklist file and answer what it holds; nothing is kept and a .ts file is never run", h: s.previewChecklist},
		{Method: "POST", Path: "/api/checklists", Op: "uploadChecklist", Query: []string{"name", "replaces"}, Upload: true, Admin: true, Summary: "Add a checklist from a .txt or .ts file as a draft to preview (replaces names a checklist to replace)", h: s.uploadChecklist},
		{Method: "GET", Path: "/api/checklists/{id}", Op: "getChecklist", Summary: "Get a firm checklist with its items", h: s.getChecklist},
		{Method: "POST", Path: "/api/checklists/{id}/save", Op: "saveChecklist", Admin: true, Summary: "Save a draft checklist after its preview", h: s.saveChecklist},
		{Method: "POST", Path: "/api/checklists/{id}/rename", Op: "renameChecklist", In: renameChecklistInput{}, Require: []string{"title"}, Admin: true, Summary: "Rename a firm checklist", h: s.renameChecklist},
		{Method: "POST", Path: "/api/checklists/{id}/remove", Op: "removeChecklist", Admin: true, Summary: "Remove a firm checklist or discard a draft; sets already on matters keep their requests", h: s.removeChecklist},
		{Method: "POST", Path: "/api/checklists/{id}/apply", Op: "putChecklistOnMatter", In: applyChecklistInput{}, Require: []string{"matter_id"}, Summary: "Put a firm checklist on a matter as a set of type checklist, ready to send to the client", h: s.applyChecklist},

		{Method: "GET", Path: "/api/local-rules", Op: "listLocalRuleCourts", Summary: "List the courts with local rules loaded", h: s.listLocalRules},
		{Method: "POST", Path: "/api/local-rules", Op: "uploadLocalRules", Query: []string{"name", "court", "county_id"}, Upload: true, Admin: true, Summary: "Upload a court's local rules (PDF, DOCX or text) with the court's name and county; replaces rules already loaded for that court and county", h: s.uploadLocalRules},
		{Method: "GET", Path: "/api/local-rules/{id}", Op: "getLocalRuleCourt", Summary: "Get one court's local rules", h: s.getLocalRules},
		{Method: "POST", Path: "/api/local-rules/{id}/parse", Op: "reparseLocalRules", Admin: true, Summary: "Read a court's local rules again from its file", h: s.reparseLocalRules},
		{Method: "POST", Path: "/api/local-rules/{id}/remove", Op: "removeLocalRules", Admin: true, Summary: "Remove a court's local rules", h: s.removeLocalRules},
		{Method: "GET", Path: "/api/matters/{matter_id}/local-rules", Op: "getMatterLocalRules", Query: []string{"q"}, Summary: "The local rules for a matter's court, discovery topics first (q searches them); a reference only", h: s.matterLocalRules},
	}
}
