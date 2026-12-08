package discovery

import (
	"net/http"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

func (s *Server) page(w http.ResponseWriter, r *http.Request, v viewer, name, title string, m *coreMatter, data any) {
	s.render(w, http.StatusOK, name, pageData{Title: title, Context: contextToken(r), CSRF: r.Header.Get(modulekit.FrameSessionCSRFHeader), Viewer: v, Matter: m,
		Grants: s.grants(r.Context(), v.Token), Data: data, Message: r.URL.Query().Get("message")})
}

func (s *Server) pageMatter(r *http.Request, v viewer) (coreMatter, error) {
	id := r.URL.Query().Get("matter_id")
	if id == "" {
		id = v.MatterID
	}
	if id == "" {
		return coreMatter{}, notFound()
	}
	return s.requireMatter(r.Context(), v.Token, id)
}

func (s *Server) homePage(w http.ResponseWriter, r *http.Request, v viewer) {
	page := parseListPage(r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
	sets, err := s.openSets(r.Context(), v.Token, page)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, v, "home", "Discovery", nil, map[string]any{"Sets": sets})
}

func (s *Server) matterPage(w http.ResponseWriter, r *http.Request, v viewer) {
	m, err := s.pageMatter(r, v)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page := parseListPage(r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
	sets, err := s.setsForMatter(r.Context(), m.ID, page)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	flags, err := s.flagsForMatter(r.Context(), m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, v, "matter", "Discovery", &m, map[string]any{"MatterID": m.ID, "Sets": sets, "Flags": flags})
}

func (s *Server) startPage(w http.ResponseWriter, r *http.Request, v viewer) {
	m, err := s.pageMatter(r, v)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, v, "start", "Start discovery from file", &m, map[string]any{"MatterID": m.ID})
}

func (s *Server) setPage(w http.ResponseWriter, r *http.Request, v viewer) {
	set, err := s.requireSet(r.Context(), v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m, err := s.requireMatter(r.Context(), v.Token, set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	flags, err := s.flagsForMatter(r.Context(), set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, v, "set", set.Title, &m, map[string]any{
		"Title": set.Title, "Status": set.Status, "Type": set.EffectiveType(),
		"Instructions": set.Instructions, "Definitions": set.Definitions,
		"Questions": set.Questions, "Flags": flags,
	})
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
	s.page(w, r, v, "widget", "Discovery due", nil, map[string]any{"Sets": sets, "Days": days})
}

func (s *Server) adminPage(w http.ResponseWriter, r *http.Request, v viewer) {
	objs, err := s.loadObjections(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, v, "admin", "Discovery library", nil, map[string]any{"Objections": objs})
}

func (s *Server) clientPage(w http.ResponseWriter, r *http.Request, v viewer) {
	set, err := s.requireClientSet(r.Context(), v, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, v, "client", set.Title, nil, map[string]any{"Title": set.Title, "Questions": set.Questions})
}
