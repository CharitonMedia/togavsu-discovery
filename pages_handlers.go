package discovery

import (
	"net/http"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// Shared page helpers. Each page's handler lives in the file of the build slice that
// owns the page (docs/build-slices.md): matterbar.go, setpage.go, portal.go, hometab.go
// and setup.go.

// page draws a page in its shell. A head with a Nav key gets the firm shell's left
// navigation with that item marked; client pages and the widget pass no Nav key.
func (s *Server) page(w http.ResponseWriter, r *http.Request, v viewer, name string, head pageHead, m *coreMatter, data any) {
	ctxTok := contextToken(r)
	pd := pageData{Title: head.Title, Context: ctxTok, CSRF: r.Header.Get(modulekit.FrameSessionCSRFHeader), Viewer: v, Matter: m,
		Grants: s.grants(r.Context(), v.Token), Data: data, Message: r.URL.Query().Get("message"), Head: head}
	if head.Nav != "" && v.firm() {
		matterID := ""
		if m != nil {
			matterID = m.ID
		}
		pd.Nav = s.nav(v, ctxTok, matterID, head.Nav)
	}
	// A page in layoutScreens draws its panels in the viewer's arrangement (layouts.go).
	sc, err := s.screenFor(r, name, pd)
	if err != nil {
		s.logf("discovery: page %s: %v", name, err)
		http.Error(w, "the page could not be drawn", http.StatusInternalServerError)
		return
	}
	pd.Screen = sc
	s.render(w, http.StatusOK, name, pd)
}

// pageMatter is the matter a page is for: ?matter_id=, or the matter the frame's
// context token names.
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

// matterLine is a matter as a subtitle: "2026-0001 Sample v. Placeholder".
func matterLine(m coreMatter) string {
	if m.Number == "" {
		return m.Name
	}
	return m.Number + " " + m.Name
}
