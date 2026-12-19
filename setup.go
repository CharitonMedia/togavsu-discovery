package discovery

import "net/http"

// Admin setup pages (slice K owns this file).

func (s *Server) adminPage(w http.ResponseWriter, r *http.Request, v viewer) {
	objs, err := s.loadObjections(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, v, "admin", pageHead{Title: "Setup", Subtitle: "The firm's objection library for discovery responses", Nav: "setup"},
		nil, map[string]any{"Objections": objs})
}
