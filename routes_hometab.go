package discovery

// Slice J (hometab): Home's list for agents. The pages themselves, GET /home and GET
// /widget/due, stay in build 1's table in routes.go with GET /api/widget/due
// (listDueSets); their handlers are in hometab.go.
func init() { registerRoutes("hometab", (*Server).hometabRoutes) }

func (s *Server) hometabRoutes() []route {
	return []route{
		{Method: "GET", Path: "/api/home", Op: "listHomeSets", Query: []string{"type", "waiting", "q", "due_within", "limit", "offset"},
			Summary: "Home's list: every open set on the matters you can see, soonest firm deadline first, with its group (overdue, soon, later, none), status, request counts, client answers, client due date and next step, and the summary counts (open, overdue, waiting on the firm, open client questions). Filters: type (interrogatories, requests_for_production, requests_for_admission, mixed, checklist, answers_received, unknown), waiting (client, review, response, serve), q (words in the title, matter or type) and due_within (days ahead, overdue included; the widget uses widget_due_days)",
			h:       s.listHome},
	}
}
