package discovery

import (
	"net/http"
	"sort"
)

// Admin setup pages (slice K owns this file). Every firm user can open them and see
// everything; the forms that change something show only to admins, and their endpoints
// are admin-only.

// coreFirmLink is the core's firm profile settings, where the firm's name, address,
// phone and email are changed.
const coreFirmLink = "/admin?tab=firm_profile"

const staffReadOnly = "Only an admin can change setup. You can see every line and open each page."

func setupHead(title, sub string) pageHead {
	return pageHead{Title: title, Subtitle: sub, Nav: "setup"}
}

// setupBack is the link back to the checklist.
func setupBack(ctxTok string) string { return pageLink(ctxTok, "/admin/setup") }

func (s *Server) setupPage(w http.ResponseWriter, r *http.Request, v viewer) {
	lines, err := s.setupLines(r.Context(), v.Token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ctxTok := contextToken(r)
	for i := range lines {
		if lines[i].Path != "" {
			lines[i].Href = pageLink(ctxTok, lines[i].Path)
		}
	}
	s.page(w, r, v, "setup-checklist", setupHead("Setup", "Work through each line once, so nothing is missing on a filing deadline."), nil,
		map[string]any{"Sections": groupLines(lines), "Progress": setupProgress(lines), "CanEdit": v.admin(), "ReadOnly": staffReadOnly})
}

func (s *Server) setupFirmPage(w http.ResponseWriter, r *http.Request, v viewer) {
	fb, err := s.loadFirmBlock(r.Context(), v.Token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, v, "setup-firm", setupHead("Firm block", "The firm and its attorneys, as every signature shows them."), nil,
		map[string]any{"Firm": fb, "Missing": joinWords(fb.Missing()), "CanEdit": v.admin(), "ReadOnly": staffReadOnly,
			"CoreFirm": coreFirmLink, "Back": setupBack(contextToken(r))})
}

// matterChoice is a matter in a page's matter picker.
type matterChoice struct {
	ID, Label string
	Current   bool
}

// matterChoices is every matter the viewer can see, by label, with pick marked.
func matterChoices(matters map[string]coreMatter, pick string) []matterChoice {
	var out []matterChoice
	for _, m := range matters {
		out = append(out, matterChoice{ID: m.ID, Label: matterLine(m), Current: m.ID == pick})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}

func (s *Server) setupCaptionPage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	cs, err := s.loadCaptionSettings(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	shown := cs
	if l := r.URL.Query().Get("layout"); l == captionBox || l == captionCentered {
		shown.Layout = l
	}
	matters, err := s.visibleMatters(ctx, v.Token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pick := r.URL.Query().Get("matter_id")
	if _, ok := matters[pick]; !ok {
		pick = ""
		if all := matterChoices(matters, ""); len(all) > zero {
			pick = all[zero].ID
		}
	}
	data := map[string]any{"Settings": cs, "Shown": shown, "Layouts": captionLayouts, "CanEdit": v.admin(), "ReadOnly": staffReadOnly,
		"Matters": matterChoices(matters, pick), "ShownName": layoutName(shown.Layout), "Back": setupBack(contextToken(r))}
	if m, ok := matters[pick]; ok {
		data["MatterName"] = matterLine(m)
		data["Preview"] = buildCaption(shown, s.captionInputFor(ctx, v.Token, m, ""))
	}
	s.page(w, r, v, "setup-caption", setupHead("Caption builder", "Pick the layout every caption uses. Discovery fills it from the matter."), nil, data)
}

func (s *Server) setupTemplatesPage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	views, err := s.templateViews(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	matters, err := s.visibleMatters(ctx, v.Token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, v, "setup-templates", setupHead("Templates", "Each slot is empty until the firm uploads its DOCX. Discovery ships no template."), nil,
		map[string]any{"Templates": views, "Matters": matterChoices(matters, ""), "CanEdit": v.admin(), "ReadOnly": staffReadOnly,
			"Back": setupBack(contextToken(r))})
}

func (s *Server) setupObjectionsPage(w http.ResponseWriter, r *http.Request, v viewer) {
	s.objectionsPage(w, r, v, "setup-objections")
}

// adminPage is /admin/library, build 1's admin page: the objection library.
func (s *Server) adminPage(w http.ResponseWriter, r *http.Request, v viewer) {
	s.objectionsPage(w, r, v, "admin")
}

func (s *Server) objectionsPage(w http.ResponseWriter, r *http.Request, v viewer, tmpl string) {
	objs, err := s.objectionViews(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	plain := make([]objectionRow, zero, len(objs))
	for _, o := range objs {
		plain = append(plain, o.objectionRow)
	}
	s.page(w, r, v, tmpl, setupHead("Objection library", "The objections staff can pick for a response. Each one goes into the response as written here."), nil,
		map[string]any{"Objections": plain, "Views": objs, "CanEdit": v.admin(), "ReadOnly": staffReadOnly, "Back": setupBack(contextToken(r))})
}

func (s *Server) setupSettingsPage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	views, err := s.settingsViews(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var notify []string
	for _, sv := range views {
		if sv.Key == "notices" {
			notify = s.setupUserNames(ctx, v.Token, notifyIDs(sv.Values()["notify_on_submit"]))
		}
	}
	s.page(w, r, v, "setup-settings", setupHead("Deadline, reminder and notice settings", "Change these on the core's Modules tab. Mark each group checked once you have looked."), nil,
		map[string]any{"Groups": views, "Notify": notify, "CanEdit": v.admin(), "ReadOnly": staffReadOnly, "CoreSettings": coreSettingsLink,
			"Back": setupBack(contextToken(r))})
}
