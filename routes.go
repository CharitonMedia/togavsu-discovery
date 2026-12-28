package discovery

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
)

// route is one page or JSON endpoint. Every JSON endpoint is listed in the module's
// OpenAPI document at /api/openapi.json, so an agent reaches what a person reaches.
type route struct {
	Method  string
	Path    string
	Op      string   // operationId: unique, stable, and the name an agent's tool is built from
	Query   []string // query parameters the endpoint reads
	Headers []string // optional request headers the endpoint reads, such as Idempotency-Key
	In      any      // the body's Go type: its json fields are the body's fields
	Require []string // body fields the endpoint refuses to run without
	Upload  bool     // the body is a file: multipart "file" field, or the raw bytes
	Summary string
	Admin   bool
	Page    bool
	Client  bool
	h       func(http.ResponseWriter, *http.Request, viewer)
	handler http.HandlerFunc
}

// routeGroup is one feature's routes. Each feature registers its group from an init() in
// a routes_<feature>.go file, so features add routes without editing a shared
// table. routes() joins every group in name order and wraps each route's guard in one
// place.
type routeGroup struct {
	Name   string
	Routes func(*Server) []route
}

// routeGroups holds every registered group. Only registerRoutes appends to it.
var routeGroups []routeGroup

// registerRoutes adds a feature's route group. Call it from init() in
// routes_<feature>.go. A name used twice panics at start, so two features can't
// silently share a group.
func registerRoutes(name string, fn func(*Server) []route) {
	for _, g := range routeGroups {
		if g.Name == name {
			panic(fmt.Sprintf("discovery: route group %q registered twice", name))
		}
	}
	routeGroups = append(routeGroups, routeGroup{Name: name, Routes: fn})
}

// sortedGroups is every registered group in name order, so the route list and the
// OpenAPI document come out the same on every start.
func sortedGroups() []routeGroup {
	gs := append([]routeGroup(nil), routeGroups...)
	sort.Slice(gs, func(i, j int) bool { return gs[i].Name < gs[j].Name })
	return gs
}

func init() { registerRoutes("core", (*Server).coreRoutes) }

// routes is every page and endpoint the module serves: each group's routes, guarded,
// then the OpenAPI document.
func (s *Server) routes() []route {
	var rs []route
	for _, g := range sortedGroups() {
		rs = append(rs, g.Routes(s)...)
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

// coreRoutes is build 1's table: every page and endpoint that existed before the
// route groups. Its paths and operationIds don't change.
func (s *Server) coreRoutes() []route {
	return []route{
		{Method: "GET", Path: "/home", Summary: "Home Discovery tab", Page: true, h: s.homePage},
		{Method: "GET", Path: "/matter", Summary: "Matter Discovery tab", Page: true, h: s.matterPage},
		{Method: "GET", Path: "/matter/start", Summary: "Start discovery from file", Page: true, h: s.startPage},
		{Method: "GET", Path: "/sets/{id}", Summary: "Discovery set page", Page: true, h: s.setPage},
		{Method: "GET", Path: "/widget/due", Summary: "Discovery due widget", Page: true, h: s.widgetPage},
		{Method: "GET", Path: "/admin/library", Summary: "Objection library and templates", Admin: true, Page: true, h: s.adminPage},
		{Method: "GET", Path: "/client/sets/{id}", Summary: "Client answer flow", Page: true, Client: true, h: s.clientPage},

		{Method: "GET", Path: "/api/sets", Op: "listSets", Query: []string{"matter_id", "limit", "offset"}, Summary: "List discovery sets (matter_id optional)", h: s.listSets},
		{Method: "POST", Path: "/api/sets", Op: "createSet", In: createSetInput{}, Require: []string{"matter_id", "file_id", "direction"}, Summary: "Start a set from a matter file (file_id, direction)", h: s.createSet},
		{Method: "GET", Path: "/api/sets/{id}", Op: "getSet", Summary: "Get a set with texts and questions", h: s.getSet},
		{Method: "PATCH", Path: "/api/sets/{id}", Op: "updateSet", In: patchSetInput{}, Summary: "Patch set metadata or type_override", h: s.patchSet},
		{Method: "POST", Path: "/api/sets/{id}/process", Op: "processSet", Summary: "Run or continue processing passes", h: s.processSet},
		{Method: "POST", Path: "/api/sets/{id}/passes/{pass}/retry", Op: "retryPass", Summary: "Retry a failed analysis pass", h: s.retryPass},
		{Method: "POST", Path: "/api/sets/{id}/share", Op: "shareSet", Summary: "Share the set with the client", h: s.shareSet},
		{Method: "POST", Path: "/api/sets/{id}/requests-reviewed", Op: "reviewRequests", Summary: "Mark the parsed requests reviewed (clears a partial-parse block)", h: s.markRequestsReviewed},
		{Method: "POST", Path: "/api/sets/{id}/submit", Op: "submitSet", Summary: "Client submit: lock answers and notify", Client: true, h: s.submitSet},
		{Method: "POST", Path: "/api/sets/{id}/review-done", Op: "markReviewDone", Summary: "Mark firm review done", h: s.reviewDone},
		{Method: "POST", Path: "/api/sets/{id}/attorney-approve", Op: "attorneyApproveSet", Summary: "Attorney approve the set", h: s.attorneyApprove},
		{Method: "POST", Path: "/api/sets/{id}/export", Op: "exportResponse", Summary: "Export the response DOCX", h: s.exportResponse},
		{Method: "POST", Path: "/api/sets/{id}/export-supplemental", Op: "exportSupplemental", Summary: "Export the Supplemental Answers DOCX", h: s.exportSupplemental},
		{Method: "POST", Path: "/api/sets/{id}/final-pdf", Op: "makeFinalPDF", In: finalPDFInput{}, Require: []string{"file_id"}, Summary: "Make a final PDF of an export (file_id) through the core conversion", h: s.finalPDF},
		{Method: "POST", Path: "/api/sets/{id}/client-form", Op: "makeClientFormPDF", Summary: "Make the printable client form PDF through the core conversion", h: s.clientFormPDF},
		{Method: "POST", Path: "/api/sets/{id}/serve", Op: "serveSet", Summary: "Mark the set served", h: s.serveSet},
		{Method: "POST", Path: "/api/sets/{id}/motion", Op: "draftMotionToCompel", Summary: "Draft motion to compel", h: s.draftMotion},
		{Method: "POST", Path: "/api/sets/{id}/letter", Op: "draftGoldenRuleLetter", Summary: "Draft Golden Rule letter", h: s.draftLetter},
		{Method: "POST", Path: "/api/sets/{id}/report", Op: "fileAnalysisReport", Summary: "File the answers received analysis report to the matter", h: s.fileReport},
		{Method: "GET", Path: "/api/sets/{id}/flags", Op: "getSetFlags", Summary: "Computed matter flags for this set's matter", h: s.setFlags},
		{Method: "GET", Path: "/api/sets/{id}/analyses", Op: "listAnalyses", Summary: "Analysis passes for answers received", h: s.listAnalyses},

		{Method: "GET", Path: "/api/sets/{id}/questions", Op: "listQuestions", Summary: "List questions", h: s.listQuestions},
		{Method: "POST", Path: "/api/sets/{id}/questions/split", Op: "splitQuestion", In: splitQuestionInput{}, Require: []string{"question_id"}, Summary: "Split a question (numbering 5a, 5b)", h: s.splitQuestion},
		{Method: "POST", Path: "/api/sets/{id}/questions/merge", Op: "mergeQuestions", In: mergeQuestionsInput{}, Require: []string{"question_ids"}, Summary: "Merge questions (3 to 5 numbering)", h: s.mergeQuestions},
		{Method: "PUT", Path: "/api/sets/{id}/questions/{qid}/answer", Op: "saveClientAnswer", In: saveAnswerInput{}, Summary: "Save a client answer", Client: true, h: s.saveAnswer},
		{Method: "POST", Path: "/api/sets/{id}/questions/{qid}/files", Op: "uploadAnswerFile", Query: []string{"name", "supplement"}, Upload: true, Summary: "Upload a document for an answer (name in query, file as body; supplement=1 after service)", Client: true, h: s.uploadAnswerFile},
		{Method: "GET", Path: "/api/sets/{id}/client", Op: "getClientSet", Summary: "The client answer flow for a shared set: each question with the client's answer, files and answer check", Client: true, h: s.clientSetView},
		{Method: "GET", Path: "/api/sets/{id}/supplements", Op: "listSupplements", Summary: "List client supplements", Client: true, h: s.listSupplements},
		{Method: "POST", Path: "/api/sets/{id}/supplements", Op: "addSupplement", In: addSupplementInput{}, Require: []string{"question_id"}, Summary: "Client supplement after the response is served", Client: true, h: s.addSupplement},
		{Method: "PATCH", Path: "/api/sets/{id}/supplements/{sid}", Op: "reviewSupplement", In: patchSupplementInput{}, Summary: "Review a supplement: firm text, notes, mark reviewed", h: s.patchSupplement},
		{Method: "GET", Path: "/api/sets/{id}/questions/{qid}/history", Op: "getAnswerHistory", Summary: "Answer history for a question", h: s.answerHistory},
		{Method: "PUT", Path: "/api/sets/{id}/questions/{qid}/firm-answer", Op: "saveFirmAnswer", In: saveFirmAnswerInput{}, Summary: "Save a versioned firm answer", h: s.saveFirmAnswer},
		{Method: "PATCH", Path: "/api/sets/{id}/questions/{qid}/review", Op: "updateQuestionReview", In: patchReviewInput{}, Summary: "Notes, come-back, objection text", h: s.patchReview},
		{Method: "POST", Path: "/api/sets/{id}/questions/{qid}/privilege", Op: "addPrivilegeClaim", In: addPrivilegeInput{}, Summary: "Add a privilege claim", h: s.addPrivilege},
		{Method: "DELETE", Path: "/api/sets/{id}/questions/{qid}/privilege/{pid}", Op: "deletePrivilegeClaim", Summary: "Remove a privilege claim", h: s.deletePrivilege},

		{Method: "GET", Path: "/api/matters/{matter_id}/flags", Op: "getMatterFlags", Summary: "Computed discovery flags for a matter", h: s.matterFlags},
		{Method: "GET", Path: "/api/matters/{matter_id}/exhibits", Op: "listExhibits", Query: []string{"limit", "offset"}, Summary: "Exhibit assignments", h: s.listExhibits},
		{Method: "POST", Path: "/api/matters/{matter_id}/exhibits", Op: "assignExhibit", In: assignExhibitInput{}, Require: []string{"file_id"}, Summary: "Assign the next exhibit number", h: s.assignExhibit},
		{Method: "DELETE", Path: "/api/matters/{matter_id}/exhibits/{assignment_id}", Op: "clearExhibit", Summary: "Clear an exhibit (leaves a gap)", h: s.clearExhibit},
		{Method: "POST", Path: "/api/matters/{matter_id}/exhibits/{assignment_id}/stamp", Op: "stampExhibit", Summary: "Stamp a derivative copy", h: s.stampExhibit},

		{Method: "GET", Path: "/api/matters/{matter_id}/producibility", Op: "listProducibility", Query: []string{"limit", "offset"}, Summary: "File producibility marks", h: s.listProducibility},
		{Method: "PUT", Path: "/api/matters/{matter_id}/producibility/{file_id}", Op: "markProducibility", In: markProducibilityInput{}, Require: []string{"status"}, Summary: "Mark producibility", h: s.markProducibility},
		{Method: "POST", Path: "/api/matters/{matter_id}/recommendations", Op: "recommendProducibility", In: recommendInput{}, Require: []string{"file_id", "status"}, Summary: "Recommend a producibility mark", h: s.recommend},
		{Method: "POST", Path: "/api/matters/{matter_id}/recommendations/{id}/accept", Op: "acceptRecommendation", Summary: "Accept a recommendation", h: s.acceptRecommendation},

		{Method: "GET", Path: "/api/matters/{matter_id}/privilege-log", Op: "listPrivilegeLog", Query: []string{"limit", "offset"}, Summary: "Privilege log entries", h: s.privilegeLog},
		{Method: "POST", Path: "/api/matters/{matter_id}/privilege-log", Op: "addPrivilegeLogEntry", In: addPrivilegeLogInput{}, Summary: "Add a privilege log entry (takes next exhibit)", h: s.addPrivilegeLog},

		{Method: "GET", Path: "/api/matters/{matter_id}/productions", Op: "listProductions", Query: []string{"limit", "offset"}, Summary: "List production sets", h: s.listProductions},
		{Method: "POST", Path: "/api/matters/{matter_id}/productions", Op: "createProduction", In: createProductionInput{}, Require: []string{"file_ids"}, Summary: "Create and Bates-stamp a production set", h: s.createProduction},
		{Method: "POST", Path: "/api/matters/{matter_id}/productions/{id}/serve", Op: "serveProduction", Summary: "Serve production with privilege log", h: s.serveProduction},

		{Method: "GET", Path: "/api/objections", Op: "listObjections", Summary: "Objection library", h: s.listObjections},
		{Method: "PUT", Path: "/api/objections/{key}", Op: "updateObjection", In: putObjectionInput{}, Summary: "Update an objection", Admin: true, h: s.putObjection},
		{Method: "GET", Path: "/api/widget/due", Op: "listDueSets", Query: []string{"limit", "offset"}, Summary: "Sets due in widget_due_days", h: s.widgetAPI},
		{Method: "POST", Path: "/api/people/{id}/add-contact", Op: "addPersonAsContact", Summary: "Add a found person as witness contact", h: s.addContact},
	}
}

var pathParam = regexp.MustCompile(`\{([a-z_]+)\}`)

// hasBody reports whether a method takes a request body.
func hasBody(method string) bool {
	return method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch
}

// openapi answers the module's OpenAPI 3 document: every JSON endpoint with its
// operationId, parameters, body and security, so the core builds an agent tool
// from each. The listed paths are module-relative (/api/sets), not the full
// /m/discovery/api/sets a browser calls: the core calls each tool as
// "/m/" + module id + the listed path (internal/core mcp_modules.go), so a path
// that already carries the prefix sends the core to
// /m/discovery/m/discovery/api/sets, which the module's mux does not serve --
// a bare 404 for every agent call. Browsers keep calling the full address; only
// the document's paths are module-relative.
func (s *Server) openapi(w http.ResponseWriter, r *http.Request) {
	paths := map[string]map[string]any{}
	for _, rt := range s.routes() {
		if rt.Page || !strings.HasPrefix(rt.Path, "/api/") || rt.Path == "/api/{$}" || rt.Path == "/api/openapi.json" {
			continue
		}
		// Module-relative on purpose: the core calls "/m/" + module id + this path.
		p := rt.Path
		if paths[p] == nil {
			paths[p] = map[string]any{}
		}
		var params []map[string]any
		for _, m := range pathParam.FindAllStringSubmatch(rt.Path, -1) {
			params = append(params, map[string]any{"name": m[one], "in": "path", "required": true, "schema": map[string]string{"type": "string"}})
		}
		for _, q := range rt.Query {
			params = append(params, map[string]any{"name": q, "in": "query", "required": false, "schema": map[string]string{"type": "string"}})
		}
		for _, h := range rt.Headers {
			params = append(params, map[string]any{"name": h, "in": "header", "required": false, "schema": map[string]string{"type": "string"}})
		}
		op := map[string]any{
			"operationId": rt.Op,
			"summary":     rt.Summary,
			"parameters":  params,
			"responses":   map[string]any{"200": map[string]string{"description": "OK"}},
			"security":    []map[string][]string{{"contextToken": {}}},
		}
		if rt.Op == "attachRequestFile" {
			op["responses"] = map[string]any{"201": map[string]string{"description": "Created"}}
		}
		if rt.Upload || hasBody(rt.Method) {
			op["requestBody"] = requestBody(rt)
		}
		paths[p][strings.ToLower(rt.Method)] = op
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"openapi": "3.0.3",
		"info":    map[string]string{"title": "Discovery", "version": Version},
		"servers": []map[string]string{{"url": Prefix}},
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
