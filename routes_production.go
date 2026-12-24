package discovery

// Slice H (production): the produced list per request, productions, exhibits, the
// privilege log and redaction before production. Build 1's exhibit, producibility,
// production and privilege endpoints stay in the core table in routes.go; this group adds
// the screens and the endpoints they need.
func init() { registerRoutes("production", (*Server).productionRoutes) }

func (s *Server) productionRoutes() []route {
	return []route{
		{Method: "GET", Path: "/productions", Summary: "Productions on a matter", Page: true, h: s.productionsPage},
		{Method: "GET", Path: "/exhibits", Summary: "Exhibits on a matter", Page: true, h: s.exhibitsPage},
		{Method: "GET", Path: "/privilege-log", Summary: "Privilege log on a matter", Page: true, h: s.privilegeLogPage},
		{Method: "GET", Path: "/sets/{id}/produced", Summary: "Produced list for each request in a set", Page: true, h: s.producedPage},

		{Method: "GET", Path: "/api/sets/{id}/produced", Op: "listProducedFiles", Summary: "Every file sent for each request in a set, with its mark, exhibit number, production and redacted copy", h: s.listProducedFiles},
		{Method: "POST", Path: "/api/sets/{id}/questions/{qid}/attached-files", Op: "attachRequestFile", In: attachRequestFileInput{}, Require: []string{"file_id"}, Summary: "Attach a matter file to a request's produced list", h: s.attachRequestFile},
		{Method: "POST", Path: "/api/sets/{id}/questions/{qid}/attached-files/{file_id}/remove", Op: "removeRequestFile", Summary: "Take a firm-attached file off a request (the file stays on the matter)", h: s.removeRequestFile},

		{Method: "POST", Path: "/api/matters/{matter_id}/producibility/bulk", Op: "markProducibilityBulk", In: bulkMarkInput{}, Require: []string{"file_ids", "status"}, Summary: "Mark many files in one step (file_ids, status)", h: s.markProducibilityBulk},
		{Method: "POST", Path: "/api/matters/{matter_id}/recommendations/bulk", Op: "recommendProducibilityBulk", In: bulkRecommendInput{}, Require: []string{"file_ids", "status"}, Summary: "Recommend one mark for many files", h: s.recommendProducibilityBulk},
		{Method: "GET", Path: "/api/matters/{matter_id}/recommendations", Op: "listRecommendations", Query: []string{"limit", "offset"}, Summary: "Open producibility recommendations", h: s.listRecommendations},

		{Method: "POST", Path: "/api/matters/{matter_id}/exhibits/{assignment_id}/clear", Op: "clearExhibitByPost", Summary: "Clear an exhibit from a form (leaves a gap; same as clearExhibit)", h: s.clearExhibit},

		{Method: "GET", Path: "/api/matters/{matter_id}/production-files", Op: "listProducibleFiles", Query: []string{"show", "q"}, Summary: "Discoverable files a production can take (show=unproduced or all, q to match names)", h: s.listProducibleFiles},
		{Method: "GET", Path: "/api/matters/{matter_id}/productions/{id}", Op: "getProduction", Summary: "One production with its Bates range and files", h: s.getProduction},

		{Method: "POST", Path: "/api/matters/{matter_id}/privilege-log/export", Op: "exportPrivilegeLog", Summary: "File the privilege log as a CSV on the matter", h: s.exportPrivilegeLog},

		{Method: "POST", Path: "/api/matters/{matter_id}/files/{file_id}/needs-redaction", Op: "markNeedsRedaction", Summary: "Mark a file Needs redaction: it can't go out until its redacted copy is chosen", h: s.markNeedsRedaction},
		{Method: "POST", Path: "/api/matters/{matter_id}/files/{file_id}/needs-redaction/remove", Op: "clearNeedsRedaction", Summary: "Take the Needs redaction mark off a file", h: s.clearNeedsRedaction},
		{Method: "POST", Path: "/api/matters/{matter_id}/files/{file_id}/redacted-copy", Op: "chooseRedactedCopy", In: chooseRedactedCopyInput{}, Require: []string{"redacted_file_id"}, Summary: "Choose the PDF on the matter that is a file's redacted copy (redacted_file_id); productions and exhibits stamp the newest choice", h: s.chooseRedactedCopy},
		{Method: "GET", Path: "/api/matters/{matter_id}/redacted-copies", Op: "listRedactedCopies", Query: []string{"limit", "offset"}, Summary: "Redacted copies on the matter, newest first", h: s.listRedactedCopies},
	}
}
