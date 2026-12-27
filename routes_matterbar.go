package discovery

// Slice A (matterbar): the info bar on the core matter screen, the document picker, and
// a set's deadlines.
func init() { registerRoutes("matterbar", (*Server).matterbarRoutes) }

func (s *Server) matterbarRoutes() []route {
	return []route{
		{Method: "GET", Path: "/matter/bar", Summary: "Discovery info bar for the core matter screen", Page: true, h: s.barPage},
		{Method: "GET", Path: "/sets/{id}/deadlines", Summary: "A set's deadlines: received and served dates, pick, overrides", Page: true, h: s.deadlinesPage},

		{Method: "GET", Path: "/api/matters/{matter_id}/bar", Op: "getMatterInfoBar", Summary: "The info bar: open sets with progress, next deadline, flags, ROGs / RFP menu", h: s.matterBarAPI},
		{Method: "GET", Path: "/api/matters/{matter_id}/start-files", Op: "listStartFiles", Summary: "Documents a set can start from: discovery-tagged first, then newest, with sets each already started", h: s.listStartFiles},
		{Method: "GET", Path: "/api/sets/{id}/deadlines", Op: "getSetDeadlines", Summary: "A set's received and served dates, the date the deadlines count from, and the firm and client deadlines", h: s.getSetDeadlines},
		{Method: "POST", Path: "/api/sets/{id}/deadlines/basis", Op: "pickDeadlineBasis", In: pickBasisInput{}, Require: []string{"basis"}, Summary: "Pick the date the deadlines count from (received or served)", h: s.pickDeadlineBasis},
		{Method: "POST", Path: "/api/sets/{id}/deadlines/override", Op: "overrideSetDeadline", In: overrideInput{}, Require: []string{"which"}, Summary: "Change the firm or client deadline (which, due_on); an empty due_on puts the calculated date back. A late date (client past firm, or firm before the client deadline) also needs acknowledge and a recorded reason", h: s.overrideSetDeadline},
	}
}
