package discovery

// Slice B (setpage): the set page's endpoints. The page itself, GET /sets/{id}, stays in
// build 1's table in routes.go; its handler is in setpage.go.
func init() { registerRoutes("setpage", (*Server).setpageRoutes) }

func (s *Server) setpageRoutes() []route {
	return []route{
		{Method: "GET", Path: "/api/sets/{id}/next-action", Op: "getSetNextAction", Summary: "The set's next step (Send to client, Review answers, Make the response, Serve) and the endpoint or page that does it", h: s.getSetNextAction},
		{Method: "POST", Path: "/api/sets/{id}/no-objections", Op: "setNoObjections", In: noObjectionsInput{}, Require: []string{"no_objections"}, Summary: "Turn the set's No objections needed switch on or off", h: s.setNoObjections},
		{Method: "GET", Path: "/api/sets/{id}/client-link", Op: "getClientLink", Summary: "The set's client link: address, state, expiry, last opened, and whether the client has a portal sign-in", h: s.getClientLink},
		{Method: "POST", Path: "/api/sets/{id}/client-link/regenerate", Op: "regenerateClientLink", Summary: "Make a new client link for a shared set; the old link stops working", h: s.regenerateClientLink},
		{Method: "POST", Path: "/api/sets/{id}/client-link/revoke", Op: "revokeClientLink", Summary: "Turn the set's client link off; the client can't open the set until a new link is made", h: s.revokeClientLink},
		{Method: "GET", Path: "/api/sets/{id}/open-items", Op: "listOpenItems", Summary: "Requests the client hasn't answered yet (no answer, no file, not marked not applicable)", h: s.listOpenItems},
		{Method: "POST", Path: "/api/sets/{id}/open-items/notice", Op: "sendOpenItemsNotice", In: noticeInput{}, Summary: "Send the client the list of open requests with the link, by email and by text (channels: email, text; both when empty)", h: s.sendOpenItemsNotice},
	}
}
