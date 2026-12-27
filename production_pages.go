package discovery

import (
	"net/http"
	"net/url"
	"sort"
)

// The production screens (slice H): Productions, Exhibits, Privilege log and the produced
// list per request. Every button posts to a JSON endpoint and comes back to its page.

// productionLinks are the links between the production screens for one matter.
func productionLinks(ctxTok, matterID string) map[string]string {
	return map[string]string{
		"Productions": pageLink(ctxTok, "/productions", "matter_id", matterID),
		"Exhibits":    pageLink(ctxTok, "/exhibits", "matter_id", matterID),
		"Privilege":   pageLink(ctxTok, "/privilege-log", "matter_id", matterID),
	}
}

// returnTo is a page path with its matter and a flash message, for a form's _return.
func returnTo(p, matterID, message string) string {
	q := url.Values{}
	if matterID != "" {
		q.Set("matter_id", matterID)
	}
	if message != "" {
		q.Set("message", message)
	}
	if len(q) == zero {
		return p
	}
	return p + "?" + q.Encode()
}

// The messages after a redaction form comes back.
const (
	copyChosenText   = "Redacted copy chosen. It goes out in place of the original."
	needsSetText     = "Marked Needs redaction."
	needsClearedText = "Needs redaction mark taken off."
)

// matterPromptRow is one matter on the pick-a-matter page: what the matter is called
// and the link that opens the screen on it.
type matterPromptRow struct {
	Label, Href string
}

// matterRedirect is the address of path on matterID, keeping the query the screen was
// asked with and the context token, so the screen comes back as the viewer asked for it.
func matterRedirect(path, ctxTok, matterID string, keep url.Values) string {
	q := url.Values{}
	for k, vs := range keep {
		q[k] = vs
	}
	q.Set("matter_id", matterID)
	if ctxTok != "" {
		q.Set("context", ctxTok)
	}
	return Prefix + path + "?" + q.Encode()
}

// queryPairs are a URL's query as pageLink key-value pairs, in key order, so the
// picker's links draw the same every time.
func queryPairs(q url.Values) []string {
	keys := make([]string, zero, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		for _, v := range q[k] {
			out = append(out, k, v)
		}
	}
	return out
}

// productionMatter is the matter a production screen works on: ?matter_id=, or the
// matter the frame's context token names. The three production screens sit in the
// global navigation, which links them without a matter, so with neither the screen
// explains what it needs instead of answering not found: the prompt when the viewer
// sees no matter, a redirect to the screen when exactly one is visible, and a picker
// when several are. The query and the context token carry over, so the screen comes
// back as the viewer asked for it. ok is false once the answer is written.
func (s *Server) productionMatter(w http.ResponseWriter, r *http.Request, v viewer, title, nav, path string) (coreMatter, bool) {
	ctx := r.Context()
	id := r.URL.Query().Get("matter_id")
	if id == "" {
		id = v.MatterID
	}
	if id != "" {
		m, err := s.requireMatter(ctx, v.Token, id)
		if err != nil {
			s.fail(w, r, err)
			return coreMatter{}, false
		}
		return m, true
	}
	visible, err := s.visibleMatters(ctx, v.Token)
	if err != nil {
		s.fail(w, r, err)
		return coreMatter{}, false
	}
	ctxTok := contextToken(r)
	// The query the screen was asked with, without the matter and the token: both are
	// set again on the resolved address and on every picker link.
	keep := url.Values{}
	for k, vs := range r.URL.Query() {
		if k != "matter_id" && k != "context" {
			keep[k] = vs
		}
	}
	if len(visible) == one {
		var only coreMatter
		for _, m := range visible {
			only = m
		}
		http.Redirect(w, r, matterRedirect(path, ctxTok, only.ID, keep), http.StatusSeeOther)
		return coreMatter{}, false
	}
	pairs := queryPairs(keep)
	rows := make([]matterPromptRow, zero, len(visible))
	for _, m := range visible {
		rows = append(rows, matterPromptRow{Label: matterLine(m), Href: pageLink(ctxTok, path, append([]string{"matter_id", m.ID}, pairs...)...)})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Label < rows[j].Label })
	s.page(w, r, v, "production-context", pageHead{Title: title, Subtitle: "Pick the matter to work on", Nav: nav}, nil,
		map[string]any{"Matters": rows})
	return coreMatter{}, false
}

// producedPage is GET /sets/{id}/produced.
func (s *Server) producedPage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m, err := s.requireMatter(ctx, v.Token, set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reqs, err := s.producedRequests(ctx, v.Token, set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var listed []producedFile
	for _, q := range reqs {
		listed = append(listed, q.Files...)
	}
	choices := s.matterFileChoices(ctx, v.Token, m.ID)
	chooser, err := s.newCopyChooser(ctx, listed, r.URL.Query().Get("copy_for"), choices)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ctxTok := contextToken(r)
	back := "/sets/" + set.ID + "/produced"
	s.page(w, r, v, "production-produced", pageHead{Title: "Produced list", Subtitle: set.Title + " · " + matterLine(m), Nav: "productions"}, &m,
		map[string]any{
			"SetID": set.ID, "SetTitle": set.Title, "MatterID": m.ID, "Requests": reqs, "Total": len(listed),
			"MayMark": s.canMarkProducibility(ctx, v), "Copy": chooser,
			"Files": choices, "Return": back,
			"Marked": returnTo(back, "", "Marks saved."), "Recommended": returnTo(back, "", "Recommendations sent."),
			"Assigned": returnTo(back, "", "Exhibit number assigned."), "Chosen": returnTo(back, "", copyChosenText),
			"NeedsSet": returnTo(back, "", needsSetText), "NeedsCleared": returnTo(back, "", needsClearedText),
			"Attached": returnTo(back, "", "File attached to the request."), "Removed": returnTo(back, "", "File taken off the request."),
			"SetLink": pageLink(ctxTok, "/sets/"+set.ID), "Links": productionLinks(ctxTok, m.ID),
		})
}

// productionsPage is GET /productions?matter_id=.
func (s *Server) productionsPage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	m, ok := s.productionMatter(w, r, v, "Productions", "productions", "/productions")
	if !ok {
		return
	}
	show := r.URL.Query().Get("show")
	if show != showAll {
		show = showUnproduced
	}
	q := r.URL.Query().Get("q")
	files, err := s.producibleFiles(ctx, v.Token, m.ID, show, q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var chooser *copyChooser
	if copyFor := r.URL.Query().Get("copy_for"); copyFor != "" {
		if chooser, err = s.newCopyChooser(ctx, files, copyFor, s.matterFileChoices(ctx, v.Token, m.ID)); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	loc := s.firmNow(ctx, v.Token).Location()
	prods, err := s.matterProductions(ctx, v.Token, m.ID, "", loc)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	st, err := s.settings(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	prefix := st["bates_prefix"]
	next, err := s.nextBatesStart(ctx, m.ID, prefix)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	entries, err := s.privilegeEntries(ctx, v.Token, m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	logNum, err := s.privilegeLogExhibit(ctx, m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sets, err := s.setsForMatter(ctx, m.ID, listPage{Limit: listPageSize})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ctxTok := contextToken(r)
	tabs := []tab{
		{Label: "Not produced yet", Href: pageLink(ctxTok, "/productions", "matter_id", m.ID, "show", showUnproduced, "q", q), Current: show == showUnproduced},
		{Label: "All discoverable", Href: pageLink(ctxTok, "/productions", "matter_id", m.ID, "show", showAll, "q", q), Current: show == showAll},
	}
	logTitle := "Privilege log"
	if logNum != "" {
		logTitle = "Privilege log, Exhibit " + logNum
	}
	var logText string
	for _, e := range entries {
		logText += e.Description
		if e.Basis != "" {
			logText += " (" + e.Basis + ")"
		}
		logText += "\n"
	}
	back := returnTo("/productions", m.ID, "")
	s.page(w, r, v, "production-productions", pageHead{Title: "Productions", Subtitle: matterLine(m), Nav: "productions"}, &m,
		map[string]any{
			"MatterID": m.ID, "Files": files, "Show": show, "Query": q, "Tabs": tabs,
			"Prefix": prefix, "Next": next, "NextBates": formatBatesNumber(prefix, next),
			"Productions": prods, "Sets": sets, "Return": back,
			"Copy":         chooser,
			"Chosen":       returnTo("/productions", m.ID, copyChosenText),
			"NeedsSet":     returnTo("/productions", m.ID, needsSetText),
			"NeedsCleared": returnTo("/productions", m.ID, needsClearedText),
			"Created":      returnTo("/productions", m.ID, "Production made. Serve it when it is ready."),
			"ServedMsg":    returnTo("/productions", m.ID, "Production served with the privilege log."),
			"Panel":        []panelSection{{Heading: logTitle, Text: logText}},
			"Links":        productionLinks(ctxTok, m.ID), "Context": ctxTok,
		})
}

// exhibitsPage is GET /exhibits?matter_id=.
func (s *Server) exhibitsPage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	m, ok := s.productionMatter(w, r, v, "Exhibits", "exhibits", "/exhibits")
	if !ok {
		return
	}
	loc := s.firmNow(ctx, v.Token).Location()
	exhibits, err := s.matterExhibits(ctx, v.Token, m.ID, loc)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	side, known, err := s.exhibitSideOrAsk(ctx, v.Token, m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	next := ""
	if known {
		if next, err = s.nextExhibitNumber(ctx, m.ID, side); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	logNum, err := s.privilegeLogExhibit(ctx, m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// A file takes one exhibit number for good, so files that ever had one aren't offered.
	taken := map[string]bool{}
	for _, e := range exhibits {
		taken[e.FileID] = true
	}
	var choices []fileChoice
	for _, f := range s.matterFileChoices(ctx, v.Token, m.ID) {
		if !taken[f.ID] {
			choices = append(choices, f)
		}
	}
	sideWord := ""
	switch side {
	case sideNumerals:
		sideWord = "Numbers (1, 2, 3), because the client is the petitioner or plaintiff."
	case sideLetters:
		sideWord = "Letters (A, B, C), because the client is the respondent or defendant."
	}
	back := returnTo("/exhibits", m.ID, "")
	s.page(w, r, v, "production-exhibits", pageHead{Title: "Exhibits", Subtitle: matterLine(m), Nav: "exhibits"}, &m,
		map[string]any{
			"MatterID": m.ID, "Exhibits": exhibits, "Known": known, "Next": next, "SideWord": sideWord, "LogNumber": logNum,
			"Choices": choices, "Return": back,
			"Assigned": returnTo("/exhibits", m.ID, "Exhibit number assigned."),
			"Cleared":  returnTo("/exhibits", m.ID, "Exhibit number cleared. The number stays unused."),
			"Stamped":  returnTo("/exhibits", m.ID, "Stamped copy made. The original file is unchanged."),
			"Links":    productionLinks(contextToken(r), m.ID),
		})
}

// privilegeLogPage is GET /privilege-log?matter_id=.
func (s *Server) privilegeLogPage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	m, ok := s.productionMatter(w, r, v, "Privilege log", "privilege", "/privilege-log")
	if !ok {
		return
	}
	entries, err := s.privilegeEntries(ctx, v.Token, m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	logNum, err := s.privilegeLogExhibit(ctx, m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, known, err := s.exhibitSideOrAsk(ctx, v.Token, m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	export := action{Label: "Export the log", API: "matters/" + m.ID + "/privilege-log/export",
		Return: returnTo("/privilege-log", m.ID, "Privilege log filed to the matter's documents as "+privilegeExportName+".")}
	s.page(w, r, v, "production-privilege", pageHead{Title: "Privilege log", Subtitle: matterLine(m), Nav: "privilege", Actions: []action{export}}, &m,
		map[string]any{
			"MatterID": m.ID, "Entries": entries, "LogNumber": logNum, "Known": known || logNum != "",
			"Files": s.matterFileChoices(ctx, v.Token, m.ID),
			"Added": returnTo("/privilege-log", m.ID, "Entry added to the privilege log."),
			"Links": productionLinks(contextToken(r), m.ID),
		})
}
