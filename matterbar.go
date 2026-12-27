package discovery

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"time"
)

// The matter's Discovery tab, the info bar on the core matter screen, the start page
// (the document picker) and the deadlines page (slice A owns this file).

// startFile is one matter document offered on the start page.
type startFile struct {
	ID        string
	Name      string
	Added     string // YYYY-MM-DD in the firm's time zone
	AddedText string // Dec 18, 2026
	Size      string // 24 KB
	Discovery bool   // Doc Tender filed it as discovery
	Checked   bool
	Sets      []startFileSet // sets this file already started
	created   string
}

// startFileSet is a set a document already started, with a link to it.
type startFileSet struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Direction string `json:"direction"`
	Href      string `json:"-"`
}

// startFileJSON is a picker row for agents.
type startFileJSON struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Added     string         `json:"added_on"`
	SizeBytes int64          `json:"size_bytes"`
	Discovery bool           `json:"discovery"`
	Sets      []startFileSet `json:"sets"`
}

// humanSize is a byte count as people read it.
func humanSize(n int64) string {
	k := int64(one << 10)
	switch {
	case n <= int64(zero):
		return ""
	case n < k:
		return fmt.Sprintf("%d bytes", n)
	case n < k*k:
		return fmt.Sprintf("%d KB", (n+k/int64(one+one))/k)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/float64(k*k))
}

// discoveryCategoryID is the id of Doc Tender's discovery category, or "" when Doc
// Tender can't be read (the scope isn't granted, say).
func (s *Server) discoveryCategoryID(ctx context.Context, tok string) string {
	cats, err := listAll[docCategory](ctx, s, "/api/v1/doc-tender/categories", nil, tok)
	if err != nil {
		return ""
	}
	for _, c := range cats {
		if c.Key == discoveryCategoryKey {
			return c.ID
		}
	}
	return ""
}

// isDiscoveryCategory reports whether a file's category is Doc Tender's discovery
// category. The core keeps a file's category by its key; the category's id from Doc
// Tender's list is matched too.
func isDiscoveryCategory(fileCategory *string, discoveryID string) bool {
	if fileCategory == nil || *fileCategory == "" {
		return false
	}
	return *fileCategory == discoveryCategoryKey || (discoveryID != "" && *fileCategory == discoveryID)
}

// discoveryCategoryKey is the key of Doc Tender's discovery category.
const discoveryCategoryKey = "discovery"

// pickerFiles is the matter's documents for the start page: the ones Doc Tender filed as
// discovery first, then newest first, each with its upload date in the firm's time zone,
// its size and any set it already started. listed is false when the core's file list
// can't be read, and the page falls back to a typed document id.
func (s *Server) pickerFiles(ctx context.Context, tok, matterID, chosen string) (files []startFile, sizes map[string]int64, listed bool) {
	all, err := listAll[coreFile](ctx, s, "/api/v1/files", url.Values{"matter_id": {matterID}}, tok)
	if err != nil {
		return nil, nil, false
	}
	loc := s.firmLocation(ctx, tok)
	cat := s.discoveryCategoryID(ctx, tok)
	ids := make([]string, zero, len(all))
	for _, f := range all {
		if f.TrashedAt != nil || f.Library || f.matter() != matterID {
			continue
		}
		sf := startFile{ID: f.ID, Name: f.Name, created: f.CreatedAt, Discovery: isDiscoveryCategory(f.CategoryID, cat)}
		if d, ok := receivedOn(f.CreatedAt, loc); ok {
			sf.Added, sf.AddedText = dateText(d), d.Format("Jan 2, 2006")
		}
		files = append(files, sf)
		ids = append(ids, f.ID)
	}
	sort.SliceStable(files, func(i, j int) bool {
		if files[i].Discovery != files[j].Discovery {
			return files[i].Discovery
		}
		return files[i].created > files[j].created
	})
	sizes = map[string]int64{}
	for i := range files {
		if vs, err := s.versions(ctx, tok, files[i].ID); err == nil {
			var best coreVersion
			for _, v := range vs {
				if v.Number > best.Number {
					best = v
				}
			}
			sizes[files[i].ID] = best.SizeBytes
			files[i].Size = humanSize(best.SizeBytes)
		}
	}
	if used, err := s.setsForFiles(ctx, ids); err == nil {
		for i := range files {
			for _, st := range used[files[i].ID] {
				st.Href = pageLink(tok, "/sets/"+st.ID)
				files[i].Sets = append(files[i].Sets, st)
			}
		}
	}
	for i := range files {
		if files[i].ID == chosen {
			files[i].Checked = true
			return files, sizes, true
		}
	}
	if len(files) > zero {
		files[zero].Checked = true
	}
	return files, sizes, true
}

// setsForFiles is the sets each file started, oldest first.
func (s *Server) setsForFiles(ctx context.Context, fileIDs []string) (map[string][]startFileSet, error) {
	out := map[string][]startFileSet{}
	if len(fileIDs) == zero {
		return out, nil
	}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT source_file_id, id, title, direction FROM sets WHERE source_file_id = ANY($1::text[]) ORDER BY created_at`, textArrayValue(fileIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var fid string
		var st startFileSet
		if err := rows.Scan(&fid, &st.ID, &st.Title, &st.Direction); err != nil {
			return nil, err
		}
		out[fid] = append(out[fid], st)
	}
	return out, rows.Err()
}

// typeChoice is one type on the start page.
type typeChoice struct {
	Key, Label, Help string
	Checked          bool
}

var typeHelp = map[string]string{
	"interrogatories":         "Questions served on our client to answer under oath",
	"requests_for_production": "Documents our client is asked to send",
	"requests_for_admission":  "Statements our client is asked to admit or deny",
	"mixed":                   "More than one kind of request in one document",
	"answers_received":        "The other side's answers to requests we served, to check",
}

func typeChoices(chosen string) []typeChoice {
	out := make([]typeChoice, zero, len(startTypes))
	for _, t := range startTypes {
		out = append(out, typeChoice{Key: t.Key, Label: t.Label, Help: typeHelp[t.Key], Checked: t.Key == chosen})
	}
	return out
}

// startMatter is the matter the start page is for: matter_id, the frame's matter, or
// the matter of the file the core's Documents view sent (file_id).
func (s *Server) startMatter(r *http.Request, v viewer) (coreMatter, error) {
	if r.URL.Query().Get("matter_id") == "" && v.MatterID == "" {
		if fid := r.URL.Query().Get("file_id"); fid != "" {
			f, err := s.getFile(r.Context(), v.Token, fid)
			if err != nil || f.matter() == "" {
				return coreMatter{}, notFound()
			}
			return s.requireMatter(r.Context(), v.Token, f.matter())
		}
	}
	return s.pageMatter(r, v)
}

func (s *Server) startPage(w http.ResponseWriter, r *http.Request, v viewer) {
	m, err := s.startMatter(r, v)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	chosenType := q.Get("type")
	if _, ok := startTypeDirection(chosenType); !ok {
		chosenType = ""
	}
	fileID := q.Get("file_id")
	files, _, listed := s.pickerFiles(ctx, v.Token, m.ID, fileID)
	// The core's Documents view sends one file: show that file alone with the type choice.
	var picked *startFile
	if fileID != "" {
		for i := range files {
			if files[i].ID == fileID {
				picked = &files[i]
			}
		}
		if picked == nil {
			f, err := s.requireFileOnMatter(ctx, v.Token, m.ID, fileID)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			picked = &startFile{ID: f.ID, Name: f.Name, Checked: true}
		}
	}
	title := "Start a discovery set"
	for _, t := range startTypes {
		if t.Key == chosenType {
			title = "Start a set: " + t.Label
		}
	}
	ret := "/matter?" + url.Values{"matter_id": {m.ID}, "message": {"The set is started. Discovery is reading the document."}}.Encode()
	s.page(w, r, v, "start", pageHead{Title: title, Subtitle: matterLine(m), Nav: "sets"},
		&m, map[string]any{"MatterID": m.ID, "Files": files, "Listed": listed, "Picked": picked,
			"Types": typeChoices(chosenType), "Return": ret, "Back": pageLink(contextToken(r), "/matter", "matter_id", m.ID)})
}

// listStartFiles is the start page's document list for agents.
func (s *Server) listStartFiles(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if _, err := s.requireMatter(r.Context(), v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	files, sizes, listed := s.pickerFiles(r.Context(), v.Token, matterID, "")
	if !listed {
		s.fail(w, r, &coreError{Status: http.StatusBadGateway, Path: "files"})
		return
	}
	out := make([]startFileJSON, zero, len(files))
	for _, f := range files {
		sets := f.Sets
		if sets == nil {
			sets = []startFileSet{}
		}
		out = append(out, startFileJSON{ID: f.ID, Name: f.Name, Added: f.Added, SizeBytes: sizes[f.ID], Discovery: f.Discovery, Sets: sets})
	}
	types := make([]map[string]string, zero, len(startTypes))
	for _, t := range startTypes {
		types = append(types, map[string]string{"type": t.Key, "label": t.Label, "direction": t.Direction})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out, "types": types})
}

// The info bar.

// barSet is one open set on the info bar.
type barSet struct {
	ID        string
	Title     string
	Href      string
	Status    string
	Word      string
	Due       deadline
	Strip     strip
	NeedsPick bool
	// NeedsCorrection marks a requests set whose split did not read the document
	// completely (C01).
	NeedsCorrection bool
	DatesHref       string
}

// barItem is one entry in the ROGs / RFP menu.
type barItem struct {
	Label string `json:"label"`
	Href  string `json:"href"`
	Type  string `json:"type,omitempty"`
}

// barNext is the next deadline across the matter's open sets.
type barNext struct {
	SetID string
	Title string
	Href  string
	Due   deadline
}

// infoBar is what the info bar and the top of the matter tab show.
type infoBar struct {
	MatterID string
	Sets     []barSet
	Next     *barNext
	Flags    []string
	Picks    []barSet
	Menu     []barItem
	Open     string
}

// pageOpen reports whether a firm page at p is registered and the viewer may open it,
// the same check the left navigation makes.
func (s *Server) pageOpen(v viewer, p string) bool {
	rt, ok := s.pageRoute(p)
	return ok && !rt.Client && (!rt.Admin || v.admin())
}

// barMenu is the ROGs / RFP menu: each type opens the document picker with it chosen,
// then Firm checklists (once that page is registered), then the matter's Discovery tab.
func (s *Server) barMenu(v viewer, ctxTok, matterID string) []barItem {
	var out []barItem
	for _, t := range startTypes {
		out = append(out, barItem{Label: t.Label, Type: t.Key, Href: pageLink(ctxTok, "/matter/start", "matter_id", matterID, "type", t.Key)})
	}
	if s.pageOpen(v, "/checklists") {
		out = append(out, barItem{Label: "Firm checklists", Href: pageLink(ctxTok, "/checklists", "matter_id", matterID)})
	}
	return append(out, barItem{Label: "Open discovery", Href: pageLink(ctxTok, "/matter", "matter_id", matterID)})
}

type barDateState struct {
	HasDeadlines bool
	NeedsPick    bool
}

// openSetsForBar is the matter's sets still being worked on (not served, not checked),
// soonest deadline first, with whether each asks staff to pick a service date.
func (s *Server) openSetsForBar(ctx context.Context, matterID string) ([]setListItem, map[string]barDateState, error) {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT s.id, s.title, s.status, COALESCE(to_char(s.response_deadline, 'YYYY-MM-DD'), ''), s.matter_id, s.direction = 'requests_received', COALESCE(d.basis_needs_pick, false)
  FROM sets s LEFT JOIN set_deadlines d ON d.set_id = s.id
 WHERE s.matter_id = $1 AND s.status NOT IN ('served', 'analyzed', 'source_trashed')
 ORDER BY s.response_deadline NULLS LAST, s.created_at`, matterID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var out []setListItem
	dates := map[string]barDateState{}
	for rows.Next() {
		var it setListItem
		var date barDateState
		if err := rows.Scan(&it.ID, &it.Title, &it.Status, &it.Deadline, &it.MatterID, &date.HasDeadlines, &date.NeedsPick); err != nil {
			return nil, nil, err
		}
		out = append(out, it)
		dates[it.ID] = date
	}
	return out, dates, rows.Err()
}

// buildInfoBar gathers the info bar for a matter: each open set with its progress, the
// next deadline, the matter's flags, sets that ask staff to pick a service date, and the
// ROGs / RFP menu.
func (s *Server) buildInfoBar(ctx context.Context, v viewer, ctxTok, matterID string) (infoBar, error) {
	sets, dates, err := s.openSetsForBar(ctx, matterID)
	if err != nil {
		return infoBar{}, err
	}
	rows, err := s.summarizeSets(ctx, sets, s.firmNow(ctx, v.Token))
	if err != nil {
		return infoBar{}, err
	}
	flags, err := s.flagsForMatter(ctx, matterID)
	if err != nil {
		return infoBar{}, err
	}
	bar := infoBar{MatterID: matterID, Flags: flags, Menu: s.barMenu(v, ctxTok, matterID),
		Open: pageLink(ctxTok, "/matter", "matter_id", matterID)}
	for _, row := range rows {
		bs := barSet{ID: row.ID, Title: row.Title, Href: pageLink(ctxTok, "/sets/"+row.ID), Status: row.Status, Word: row.Word,
			Due: row.Due, Strip: row.Strip, NeedsPick: dates[row.ID].NeedsPick, NeedsCorrection: row.NeedsCorrection}
		if dates[row.ID].HasDeadlines {
			bs.DatesHref = pageLink(ctxTok, "/sets/"+row.ID+"/deadlines")
		}
		bar.Sets = append(bar.Sets, bs)
		if bs.NeedsPick {
			bar.Picks = append(bar.Picks, bs)
		}
		if row.Due.Set() && (bar.Next == nil || row.Due.Date < bar.Next.Due.Date) {
			bar.Next = &barNext{SetID: row.ID, Title: row.Title, Href: bs.Href, Due: row.Due}
		}
	}
	return bar, nil
}

func (s *Server) barPage(w http.ResponseWriter, r *http.Request, v viewer) {
	m, err := s.pageMatter(r, v)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	bar, err := s.buildInfoBar(r.Context(), v, contextToken(r), m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, v, "matterbar-bar", pageHead{Title: "Discovery"}, &m, bar)
}

// matterBarAPI is the info bar for agents.
func (s *Server) matterBarAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if _, err := s.requireMatter(r.Context(), v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	bar, err := s.buildInfoBar(r.Context(), v, contextToken(r), matterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sets := make([]map[string]any, zero, len(bar.Sets))
	for _, bs := range bar.Sets {
		sets = append(sets, map[string]any{"id": bs.ID, "title": bs.Title, "status": bs.Status, "status_word": bs.Word,
			"due_on": bs.Due.Date, "overdue": bs.Due.Overdue, "done": bs.Strip.Done, "total": bs.Strip.Total,
			"summary": bs.Strip.Summary(), "needs_service_date_pick": bs.NeedsPick, "needs_correction": bs.NeedsCorrection})
	}
	flags := bar.Flags
	if flags == nil {
		flags = []string{}
	}
	out := map[string]any{"matter_id": matterID, "sets": sets, "flags": flags, "menu": bar.Menu}
	if bar.Next != nil {
		out["next_deadline"] = map[string]any{"set_id": bar.Next.SetID, "title": bar.Next.Title, "due_on": bar.Next.Due.Date,
			"overdue": bar.Next.Due.Overdue, "note": bar.Next.Due.Note}
	}
	writeJSON(w, http.StatusOK, out)
}

// The matter tab: the full list of the matter's sets under the info bar's summary.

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
	ctxTok := contextToken(r)
	bar, err := s.buildInfoBar(r.Context(), v, ctxTok, m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	start := action{Label: "Start a set from a document", Kind: "primary", Href: pageLink(ctxTok, "/matter/start", "matter_id", m.ID)}
	s.page(w, r, v, "matter", pageHead{Title: "Discovery", Subtitle: matterLine(m), Nav: "sets", Actions: []action{start}},
		&m, map[string]any{"MatterID": m.ID, "Sets": rows, "Flags": bar.Flags, "Start": start, "Bar": bar})
}

// The deadlines page: both dates the deadlines could count from, the pick, and the two
// deadlines with their overrides.

// deadlinesPageSide is one deadline as the page shows it. The late fields (C02) tell
// the change form when the new date would be past the deadline it would displace: the
// form then asks for the acknowledgement and reason the handler requires.
type deadlinesPageSide struct {
	Key           string
	Title         string
	Due           deadline
	Calculated    string
	Overridden    bool
	ChangedBy     string
	ChangedAt     string
	Reason        string
	Value         string
	LateWhen      string // "after" or "before": which side of the threshold is late
	LateThreshold string // the deadline the new date would pass, ISO
	LateHelp      string
	LateAck       string
}

// deadlinesPageOption is one date the deadlines could count from, in words.
type deadlinesPageOption struct {
	deadlineOption
	DateText, FirmText, ClientText string
}

func longDate(iso string) string {
	if t, err := time.Parse(time.DateOnly, iso); err == nil {
		return t.Format("Jan 2, 2006")
	}
	return ""
}

func (s *Server) deadlinesPage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	d, err := s.requireDeadlineSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m, err := s.requireMatter(ctx, v.Token, d.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	view := s.deadlinesView(ctx, d)
	today := s.firmNow(ctx, v.Token)
	loc := s.firmLocation(ctx, v.Token)
	names := s.userNames(ctx, v.Token)
	rules := s.deadlineRules(ctx)
	firmNow, _ := effectiveDeadlines(d, rules)
	side := func(key, title string, ds deadlineSide) deadlinesPageSide {
		out := deadlinesPageSide{Key: key, Title: title, Due: newDeadline(ds.Due, today), Overridden: ds.Overridden,
			Value: ds.Due, Calculated: longDate(ds.Calculated), Reason: ds.OverrideReason}
		if ds.Overridden {
			out.ChangedBy = names[ds.OverrideBy]
			if out.ChangedBy == "" {
				out.ChangedBy = "a member of staff"
			}
			if t, err := time.Parse(time.RFC3339, ds.OverrideAt); err == nil {
				out.ChangedAt = t.In(loc).Format("Jan 2, 2006 at 3:04 PM")
			}
		}
		// C02: when the new date could be late, the form carries the threshold and
		// the acknowledgement the handler asks for.
		switch key {
		case "firm":
			if d.ClientOverride.Valid {
				out.LateWhen = "before"
				out.LateThreshold = dateText(nullDate(d.ClientOverride))
				out.LateHelp = "A firm deadline before the client deadline is a late override."
				out.LateAck = "I acknowledge the firm deadline is before the client deadline."
			}
		case "client":
			if !firmNow.IsZero() {
				out.LateWhen = "after"
				out.LateThreshold = dateText(firmNow)
				out.LateHelp = "A client deadline past the firm deadline is a late override."
				out.LateAck = "I acknowledge the client deadline is past the firm deadline."
			}
		}
		return out
	}
	var opts []deadlinesPageOption
	for _, o := range view.Options {
		opts = append(opts, deadlinesPageOption{deadlineOption: o, DateText: longDate(o.Date), FirmText: longDate(o.FirmDue), ClientText: longDate(o.Client)})
	}
	// C02: both dates are on screen before the change is saved.
	known := func(s string) string {
		if s == "" {
			return "not known yet"
		}
		return s
	}
	both := "Before you save: firm deadline " + known(longDate(view.Firm.Due)) + "; client deadline " + known(longDate(view.Client.Due)) + "."
	ctxTok := contextToken(r)
	s.page(w, r, v, "matterbar-deadlines", pageHead{Title: "Deadlines: " + d.Title, Subtitle: matterLine(m), Nav: "sets"}, &m,
		map[string]any{"SetID": d.SetID, "NeedsPick": view.NeedsPick, "Options": opts, "Method": serviceMethodWords[view.ServiceMethod],
			"Mail": view.ServiceMethod == methodMail, "MailDays": view.Rules["mail_service_days"], "ResponseDays": view.Rules["response_days"],
			"LeadDays": view.Rules["client_lead_days"], "BothDates": both,
			"Sides": []deadlinesPageSide{side("firm", "Firm deadline: response due", view.Firm),
				side("client", "Client deadline: answers due to the firm", view.Client)},
			"Return": "/sets/" + d.SetID + "/deadlines", "Back": pageLink(ctxTok, "/sets/"+d.SetID)})
}

// userNames maps user ids to names from the core's user directory, empty when it can't
// be read.
func (s *Server) userNames(ctx context.Context, tok string) map[string]string {
	out := map[string]string{}
	users, err := listAll[dirUser](ctx, s, "/api/v1/user-directory", nil, tok)
	if err != nil {
		return out
	}
	for _, u := range users {
		out[u.ID] = u.Name
	}
	return out
}
