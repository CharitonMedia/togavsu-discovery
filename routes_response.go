package discovery

// Slice G (response): the response page, the working copy read-back, and imports of
// prior responses and supplements. Making the response, the final PDF, Mark served
// and the supplemental answers are build 1's export, final-pdf, serve and
// export-supplemental endpoints; this page posts to them.
func init() { registerRoutes("response", (*Server).responseRoutes) }

func (s *Server) responseRoutes() []route {
	return []route{
		{Method: "GET", Path: "/sets/{id}/response", Summary: "Response page", Page: true, h: s.responsePage},
		{Method: "GET", Path: "/sets/{id}/response/imports/{iid}", Summary: "Import preview page", Page: true, h: s.importPage},

		{Method: "GET", Path: "/api/sets/{id}/response", Op: "getResponse", Summary: "The response: working copy status, editor path, what each answer will say, read-back results, imports and importable matter files", h: s.getResponse},
		{Method: "POST", Path: "/api/sets/{id}/response/read-back", Op: "readBackResponse", In: readBackInput{}, Summary: "Read the working copy (kind response or supplemental) back into the firm answers now", h: s.readBackResponse},
		{Method: "POST", Path: "/api/sets/{id}/response/imports", Op: "previewResponseImport", In: importInput{}, Require: []string{"file_id"}, Summary: "Preview an import of a prior response or supplement from a matter DOCX or PDF (file_id): answers matched by number, differences highlighted", h: s.previewResponseImport},
		{Method: "POST", Path: "/api/sets/{id}/response/imports/upload", Op: "uploadResponseImport", Query: []string{"name"}, Upload: true, Summary: "Upload a DOCX or PDF of a prior response or supplement to the matter and preview its import (name in query, file as body)", h: s.uploadResponseImport},
		{Method: "GET", Path: "/api/sets/{id}/response/imports/{iid}", Op: "getResponseImport", Summary: "One import preview with its matches and differences", h: s.getResponseImport},
		{Method: "POST", Path: "/api/sets/{id}/response/imports/{iid}/load", Op: "loadResponseImport", In: loadImportInput{}, Summary: "Load the checked answers of an import (question_ids, or all that differ) as firm answers, or as supplements once served", h: s.loadResponseImport},
		{Method: "POST", Path: "/api/sets/{id}/response/imports/{iid}/discard", Op: "discardResponseImport", Summary: "Discard an import preview without loading it", h: s.discardResponseImport},
	}
}
