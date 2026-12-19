package discovery

import "net/http"

// Home tab and widget pages (slice J owns this file).

func (s *Server) homePage(w http.ResponseWriter, r *http.Request, v viewer) {
	page := parseListPage(r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
	sets, err := s.openSets(r.Context(), v.Token, page)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, err := s.summarizeSets(r.Context(), sets, s.firmNow(r.Context(), v.Token))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, v, "home", pageHead{Title: "Discovery", Subtitle: "Open sets on every matter you can see, soonest deadline first", Nav: "sets"},
		nil, map[string]any{"Sets": rows})
}

func (s *Server) widgetPage(w http.ResponseWriter, r *http.Request, v viewer) {
	days, err := s.intSetting(r.Context(), "widget_due_days")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if days < one {
		s.fail(w, r, unprocessable("widget_due_days must be at least 1", nil))
		return
	}
	page := parseListPage(r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
	sets, err := s.dueSets(r.Context(), v.Token, days, page)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, err := s.summarizeSets(r.Context(), sets, s.firmNow(r.Context(), v.Token))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, v, "widget", pageHead{Title: "Discovery due"}, nil, map[string]any{"Sets": rows, "Days": days})
}
