package discovery

// Slice D (portal): the client side in the client portal, and the firm's inbox of
// questions from clients (Ask your attorney). docs/build-slices.md gives /questions to
// slice J; slice D built it with the client side, so J doesn't.
func init() { registerRoutes("portal", (*Server).portalRoutes) }

func (s *Server) portalRoutes() []route {
	return []route{
		{Method: "GET", Path: "/client/sets", Summary: "Client list of discovery question sets", Page: true, Client: true, h: s.clientSetsPage},
		{Method: "GET", Path: "/client/sets/{id}/receipt", Summary: "Client receipt of sent answers", Page: true, Client: true, h: s.clientReceipt},
		{Method: "GET", Path: "/questions", Summary: "Questions from clients", Page: true, h: s.questionsPage},
		{Method: "GET", Path: "/questions/print", Summary: "Questions from clients, print view", Page: true, h: s.questionsPrint},

		{Method: "GET", Path: "/api/client/sets", Op: "listClientSets", Query: []string{"matter_id"}, Summary: "Sets shared with the client, with progress and due dates (matter_id optional)", Client: true, h: s.clientSetsAPI},
		{Method: "POST", Path: "/api/sets/{id}/questions/{qid}/autosave", Op: "autosaveClientAnswer", In: portalAutosaveInput{}, Summary: "Autosave a client answer: answer text, not_applicable and not_applicable_reason (whole-form or kit autosave shape)", Client: true, h: s.autosaveAnswer},
		{Method: "PUT", Path: "/api/sets/{id}/questions/{qid}/not-applicable", Op: "markNotApplicable", In: notApplicableInput{}, Require: []string{"not_applicable"}, Summary: "Mark a request as not applying to the client, with a short reason, or clear the mark", Client: true, h: s.markNotApplicable},
		{Method: "GET", Path: "/api/sets/{id}/receipt", Op: "getClientReceipt", Summary: "The client's receipt: every request, the answer or not applicable reason, files with times, submitted time", Client: true, h: s.receiptAPI},
		{Method: "POST", Path: "/api/sets/{id}/questions/{qid}/ask", Op: "askAttorney", In: askInput{}, Require: []string{"text"}, Summary: "Client asks the attorney a question about a request", Client: true, h: s.askAttorney},
		{Method: "GET", Path: "/api/sets/{id}/asks", Op: "listSetQuestionsAsked", Summary: "Questions the client asked about a set, with replies", Client: true, h: s.listSetAsks},
		{Method: "GET", Path: "/api/questions", Op: "listClientQuestions", Query: []string{"matter_id", "status"}, Summary: "Questions from clients (status open, done or all; matter_id optional)", h: s.listClientQuestions},
		{Method: "POST", Path: "/api/questions/{id}/reply", Op: "replyClientQuestion", In: replyInput{}, Require: []string{"reply"}, Summary: "Reply to a client's question; the client sees it on the request", h: s.replyClientQuestion},
		{Method: "POST", Path: "/api/questions/{id}/done", Op: "markClientQuestionDone", Summary: "Mark a client's question done", h: s.markClientQuestionDone},
	}
}
