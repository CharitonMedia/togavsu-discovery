package discovery

import (
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// The matter's Discovery tab and the start page (slice A owns this file).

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
	rows, err := s.summarizeSets(r.Context(), sets, s.firmNow(r.Context(), v.Token))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	flags, err := s.flagsForMatter(r.Context(), m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	start := action{Label: "Start a set from a document", Kind: "primary", Href: pageLink(contextToken(r), "/matter/start", "matter_id", m.ID)}
	s.page(w, r, v, "matter", pageHead{Title: "Discovery", Subtitle: matterLine(m), Nav: "sets", Actions: []action{start}},
		&m, map[string]any{"MatterID": m.ID, "Sets": rows, "Flags": flags, "Start": start})
}

// startFile is one matter document offered on the start page.
type startFile struct {
	ID      string
	Name    string
	Added   string
	Checked bool
}

func (s *Server) startPage(w http.ResponseWriter, r *http.Request, v viewer) {
	m, err := s.pageMatter(r, v)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The matter's documents, newest first, from the core file list. If the list can't
	// be read, the page falls back to a typed document id.
	var files []startFile
	listed := true
	all, err := listAll[coreFile](r.Context(), s, "/api/v1/files", url.Values{"matter_id": {m.ID}}, v.Token)
	if err != nil {
		listed = false
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].CreatedAt > all[j].CreatedAt })
	for _, f := range all {
		if f.TrashedAt != nil || f.Library || f.matter() != m.ID {
			continue
		}
		added := f.CreatedAt
		if i := strings.IndexByte(added, 'T'); i > zero {
			added = added[:i]
		}
		files = append(files, startFile{ID: f.ID, Name: f.Name, Added: added})
	}
	if len(files) > zero {
		files[zero].Checked = true
	}
	s.page(w, r, v, "start", pageHead{Title: "Start a discovery set", Subtitle: matterLine(m), Nav: "sets"},
		&m, map[string]any{"MatterID": m.ID, "Files": files, "Listed": listed,
			"Back": pageLink(contextToken(r), "/matter", "matter_id", m.ID)})
}
