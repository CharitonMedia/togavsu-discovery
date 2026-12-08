package discovery

import (
	"net/http"
	"regexp"
	"strings"
)

// route is one page or JSON endpoint. Every JSON endpoint is listed in the module's
// OpenAPI document at /api/openapi.json, so an agent reaches what a person reaches.
type route struct {
	Method  string
	Path    string
	Summary string
	Admin   bool
	Page    bool
	Client  bool
	h       func(http.ResponseWriter, *http.Request, viewer)
	handler http.HandlerFunc
}

func (s *Server) routes() []route {
	rs := []route{
		{Method: "GET", Path: "/home", Summary: "Home Discovery tab", Page: true, h: s.homePage},
		{Method: "GET", Path: "/matter", Summary: "Matter Discovery tab", Page: true, h: s.matterPage},
		{Method: "GET", Path: "/matter/start", Summary: "Start discovery from file", Page: true, h: s.startPage},
		{Method: "GET", Path: "/sets/{id}", Summary: "Discovery set page", Page: true, h: s.setPage},
		{Method: "GET", Path: "/widget/due", Summary: "Discovery due widget", Page: true, h: s.widgetPage},
		{Method: "GET", Path: "/admin/library", Summary: "Objection library and templates", Admin: true, Page: true, h: s.adminPage},
		{Method: "GET", Path: "/client/sets/{id}", Summary: "Client answer flow", Page: true, Client: true, h: s.clientPage},

		{Method: "GET", Path: "/api/sets", Summary: "List discovery sets (matter_id optional)", h: s.listSets},
		{Method: "POST", Path: "/api/sets", Summary: "Start a set from a matter file (file_id, direction)", h: s.createSet},
		{Method: "GET", Path: "/api/sets/{id}", Summary: "Get a set with texts and questions", h: s.getSet},
		{Method: "PATCH", Path: "/api/sets/{id}", Summary: "Patch set metadata or type_override", h: s.patchSet},
		{Method: "POST", Path: "/api/sets/{id}/process", Summary: "Run or continue processing passes", h: s.processSet},
		{Method: "POST", Path: "/api/sets/{id}/passes/{pass}/retry", Summary: "Retry a failed analysis pass", h: s.retryPass},
		{Method: "POST", Path: "/api/sets/{id}/share", Summary: "Share the set with the client", h: s.shareSet},
		{Method: "POST", Path: "/api/sets/{id}/submit", Summary: "Client submit: lock answers and notify", Client: true, h: s.submitSet},
		{Method: "POST", Path: "/api/sets/{id}/review-done", Summary: "Mark firm review done", h: s.reviewDone},
		{Method: "POST", Path: "/api/sets/{id}/attorney-approve", Summary: "Attorney approve the set", h: s.attorneyApprove},
		{Method: "POST", Path: "/api/sets/{id}/export", Summary: "Export the response DOCX", h: s.exportResponse},
		{Method: "POST", Path: "/api/sets/{id}/export-supplemental", Summary: "Export the Supplemental Answers DOCX", h: s.exportSupplemental},
		{Method: "POST", Path: "/api/sets/{id}/final-pdf", Summary: "Make a final PDF of an export (file_id) through the core conversion", h: s.finalPDF},
		{Method: "POST", Path: "/api/sets/{id}/client-form", Summary: "Make the printable client form PDF through the core conversion", h: s.clientFormPDF},
		{Method: "POST", Path: "/api/sets/{id}/serve", Summary: "Mark the set served", h: s.serveSet},
		{Method: "POST", Path: "/api/sets/{id}/motion", Summary: "Draft motion to compel", h: s.draftMotion},
		{Method: "POST", Path: "/api/sets/{id}/letter", Summary: "Draft Golden Rule letter", h: s.draftLetter},
		{Method: "POST", Path: "/api/sets/{id}/report", Summary: "File the answers received analysis report to the matter", h: s.fileReport},
		{Method: "GET", Path: "/api/sets/{id}/flags", Summary: "Computed matter flags for this set's matter", h: s.setFlags},
		{Method: "GET", Path: "/api/sets/{id}/analyses", Summary: "Analysis passes for answers received", h: s.listAnalyses},

		{Method: "GET", Path: "/api/sets/{id}/questions", Summary: "List questions", h: s.listQuestions},
		{Method: "POST", Path: "/api/sets/{id}/questions/split", Summary: "Split a question (numbering 5a, 5b)", h: s.splitQuestion},
		{Method: "POST", Path: "/api/sets/{id}/questions/merge", Summary: "Merge questions (3 to 5 numbering)", h: s.mergeQuestions},
		{Method: "PUT", Path: "/api/sets/{id}/questions/{qid}/answer", Summary: "Save a client answer", Client: true, h: s.saveAnswer},
		{Method: "POST", Path: "/api/sets/{id}/questions/{qid}/files", Summary: "Upload a document for an answer (name in query, file as body; supplement=1 after service)", Client: true, h: s.uploadAnswerFile},
		{Method: "GET", Path: "/api/sets/{id}/supplements", Summary: "List client supplements", Client: true, h: s.listSupplements},
		{Method: "POST", Path: "/api/sets/{id}/supplements", Summary: "Client supplement after the response is served", Client: true, h: s.addSupplement},
		{Method: "PATCH", Path: "/api/sets/{id}/supplements/{sid}", Summary: "Review a supplement: firm text, notes, mark reviewed", h: s.patchSupplement},
		{Method: "GET", Path: "/api/sets/{id}/questions/{qid}/history", Summary: "Answer history for a question", h: s.answerHistory},
		{Method: "PUT", Path: "/api/sets/{id}/questions/{qid}/firm-answer", Summary: "Save a versioned firm answer", h: s.saveFirmAnswer},
		{Method: "PATCH", Path: "/api/sets/{id}/questions/{qid}/review", Summary: "Notes, come-back, objection text", h: s.patchReview},
		{Method: "POST", Path: "/api/sets/{id}/questions/{qid}/privilege", Summary: "Add a privilege claim", h: s.addPrivilege},
		{Method: "DELETE", Path: "/api/sets/{id}/questions/{qid}/privilege/{pid}", Summary: "Remove a privilege claim", h: s.deletePrivilege},

		{Method: "GET", Path: "/api/matters/{matter_id}/flags", Summary: "Computed discovery flags for a matter", h: s.matterFlags},
		{Method: "GET", Path: "/api/matters/{matter_id}/exhibits", Summary: "Exhibit assignments", h: s.listExhibits},
		{Method: "POST", Path: "/api/matters/{matter_id}/exhibits", Summary: "Assign the next exhibit number", h: s.assignExhibit},
		{Method: "DELETE", Path: "/api/matters/{matter_id}/exhibits/{assignment_id}", Summary: "Clear an exhibit (leaves a gap)", h: s.clearExhibit},
		{Method: "POST", Path: "/api/matters/{matter_id}/exhibits/{assignment_id}/stamp", Summary: "Stamp a derivative copy", h: s.stampExhibit},

		{Method: "GET", Path: "/api/matters/{matter_id}/producibility", Summary: "File producibility marks", h: s.listProducibility},
		{Method: "PUT", Path: "/api/matters/{matter_id}/producibility/{file_id}", Summary: "Mark producibility", h: s.markProducibility},
		{Method: "POST", Path: "/api/matters/{matter_id}/recommendations", Summary: "Recommend a producibility mark", h: s.recommend},
		{Method: "POST", Path: "/api/matters/{matter_id}/recommendations/{id}/accept", Summary: "Accept a recommendation", h: s.acceptRecommendation},

		{Method: "GET", Path: "/api/matters/{matter_id}/privilege-log", Summary: "Privilege log entries", h: s.privilegeLog},
		{Method: "POST", Path: "/api/matters/{matter_id}/privilege-log", Summary: "Add a privilege log entry (takes next exhibit)", h: s.addPrivilegeLog},

		{Method: "GET", Path: "/api/matters/{matter_id}/productions", Summary: "List production sets", h: s.listProductions},
		{Method: "POST", Path: "/api/matters/{matter_id}/productions", Summary: "Create and Bates-stamp a production set", h: s.createProduction},
		{Method: "POST", Path: "/api/matters/{matter_id}/productions/{id}/serve", Summary: "Serve production with privilege log", h: s.serveProduction},

		{Method: "GET", Path: "/api/objections", Summary: "Objection library", h: s.listObjections},
		{Method: "PUT", Path: "/api/objections/{key}", Summary: "Update an objection", Admin: true, h: s.putObjection},
		{Method: "GET", Path: "/api/widget/due", Summary: "Sets due in widget_due_days", h: s.widgetAPI},
		{Method: "POST", Path: "/api/people/{id}/add-contact", Summary: "Add a found person as witness contact", h: s.addContact},
	}
	for i := range rs {
		if rs[i].Client {
			rs[i].handler = s.guardClient(rs[i].h)
		} else {
			rs[i].handler = s.guard(rs[i].Admin, rs[i].h)
		}
	}
	rs = append(rs, route{Method: "GET", Path: "/api/openapi.json", Summary: "This document", handler: s.openapi},
		route{Method: "GET", Path: "/api/{$}", Summary: "API index", handler: s.openapi})
	return rs
}

var pathParam = regexp.MustCompile(`\{([a-z_]+)\}`)

func (s *Server) openapi(w http.ResponseWriter, r *http.Request) {
	paths := map[string]map[string]any{}
	for _, rt := range s.routes() {
		if rt.Page || !strings.HasPrefix(rt.Path, "/api/") || rt.Path == "/api/{$}" || rt.Path == "/api/openapi.json" {
			continue
		}
		p := Prefix + rt.Path
		if paths[p] == nil {
			paths[p] = map[string]any{}
		}
		var params []map[string]any
		for _, m := range pathParam.FindAllStringSubmatch(rt.Path, -1) {
			params = append(params, map[string]any{"name": m[one], "in": "path", "required": true, "schema": map[string]string{"type": "string"}})
		}
		paths[p][strings.ToLower(rt.Method)] = map[string]any{
			"summary":    rt.Summary,
			"parameters": params,
			"responses":  map[string]any{"200": map[string]string{"description": "OK"}},
			"security":   []map[string][]string{{"contextToken": {}}},
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"openapi": "3.0.3",
		"info":    map[string]string{"title": "Discovery", "version": Version},
		"paths":   paths,
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"contextToken": map[string]string{"type": "apiKey", "in": "header", "name": "X-Togavsu-Context-Token"},
			},
		},
	})
}

// guardClient allows firm users and the client role.
func (s *Server) guardClient(h func(http.ResponseWriter, *http.Request, viewer)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := s.viewer(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if !v.firm() && !v.has("client") {
			s.fail(w, r, notFound())
			return
		}
		h(w, r, v)
	}
}
