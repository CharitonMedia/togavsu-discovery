package discovery

// Answers received (slice I): the page with one tab per pass, the deficiency list and
// its Word export, and the people found. Retry, Run every pass, Add as witness, the
// report, the letter and the motion post to build 1's endpoints in routes.go.
func init() { registerRoutes("received", (*Server).receivedRoutes) }

func (s *Server) receivedRoutes() []route {
	return []route{
		{Method: "GET", Path: "/sets/{id}/received", Summary: "Answers received: passes, people, deficiency list and outputs", Page: true, h: s.receivedPage},
		{Method: "GET", Path: "/api/sets/{id}/received", Op: "getAnswersReceived", Summary: "Answers received at a glance: each pass's status, deficiency counts and whether the letter and motion templates are loaded", h: s.getReceived},
		{Method: "GET", Path: "/api/sets/{id}/deficiencies", Op: "listDeficiencies", Query: []string{"kind"}, Summary: "Deficiency list: every blank, deficient or objected answer with its reasons (kind: all, blank, deficient or objected)", h: s.listDeficiencies},
		{Method: "POST", Path: "/api/sets/{id}/deficiencies/export", Op: "exportDeficiencyList", In: deficiencyExportInput{}, Summary: "Export the deficiency list to a Word file on the matter, visible to every firm user (kind optional)", h: s.exportDeficiencies},
		{Method: "GET", Path: "/api/sets/{id}/people", Op: "listPeopleFound", Summary: "People and organizations found in answers received, with their ids for addPersonAsContact", h: s.listPeopleFound},
	}
}
