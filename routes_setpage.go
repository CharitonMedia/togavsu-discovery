package discovery

// Slice B (setpage): the set page's endpoints. The page itself, GET /sets/{id}, stays in
// build 1's table in routes.go; its handler is in setpage.go.
func init() { registerRoutes("setpage", (*Server).setpageRoutes) }

func (s *Server) setpageRoutes() []route {
	return []route{
		{Method: "GET", Path: "/api/sets/{id}/next-action", Op: "getSetNextAction", Summary: "The set's next step (Send to client, Review answers, Make the response, Serve) and the endpoint or page that does it", h: s.getSetNextAction},
		{Method: "POST", Path: "/api/sets/{id}/no-objections", Op: "setNoObjections", In: noObjectionsInput{}, Require: []string{"no_objections"}, Summary: "Turn the set's No objections needed switch on or off", h: s.setNoObjections},
		{Method: "GET", Path: "/api/sets/{id}/open-items", Op: "listOpenItems", Summary: "Requests the client hasn't answered yet (no answer, no file, not marked not applicable)", h: s.listOpenItems},
	}
}
