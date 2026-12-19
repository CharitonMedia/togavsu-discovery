package discovery

import "net/http"

// Client pages in the client portal (slice D owns this file).

func (s *Server) clientPage(w http.ResponseWriter, r *http.Request, v viewer) {
	set, err := s.requireClientSet(r.Context(), v, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The client's due date is a separate deadline (slice A); until it exists the client
	// page shows no date rather than the firm's response deadline.
	// Staff marks (come back to this) stay off the client's strip.
	qs := make([]questionRow, len(set.Questions))
	for i, q := range set.Questions {
		q.ComeBack = false
		qs[i] = q
	}
	st := questionStrip("Your answers", qs, func(q questionRow) string { return "#" + questionAnchor(q.Number) }, false, true).Called("Question")
	var todo []chip
	for _, c := range st.Cells {
		if c.Status != stDone {
			todo = append(todo, chip{Label: "Question " + c.Number, Href: c.Href, Status: c.Status})
		}
	}
	s.page(w, r, v, "client", pageHead{Title: set.Title}, nil, map[string]any{
		"Title": set.Title, "Questions": set.Questions, "Strip": st, "Todo": todo,
		"Submitted": set.SubmittedAt.Valid, "Instructions": set.Instructions,
	})
}
