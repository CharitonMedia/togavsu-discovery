package discovery

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"
)

// The shared view layer. Every page draws its status colors, request strips, progress
// bars, deadlines and navigation from the types here, so a set looks the same on the
// info bar, the set page, Home and the client overview. docs/build-slices.md lists the
// template blocks in pages/components.html that draw them.

// Status keys. One set is used everywhere, and every status is drawn with its word
// beside the color (statusWords), never color alone.
const (
	stNone      = "none"
	stProgress  = "progress"
	stAttention = "attention"
	stDone      = "done"
	stOverdue   = "overdue"
)

// statusOrder is the order counts and legends list statuses in.
var statusOrder = []string{stDone, stProgress, stAttention, stNone, stOverdue}

var statusWords = map[string]string{
	stNone:      "Not started",
	stProgress:  "In progress",
	stAttention: "Needs attention",
	stDone:      "Done",
	stOverdue:   "Overdue",
}

// statusCountWords is the phrase a count reads with: "2 need attention".
var statusCountWords = map[string]struct{ One, Many string }{
	stNone:      {"not started", "not started"},
	stProgress:  {"in progress", "in progress"},
	stAttention: {"needs attention", "need attention"},
	stDone:      {"done", "done"},
	stOverdue:   {"overdue", "overdue"},
}

// statusWord is the word shown beside a status color. An unknown key reads Not started.
func statusWord(key string) string {
	if w, ok := statusWords[key]; ok {
		return w
	}
	return statusWords[stNone]
}

// questionStatus is one request's status as the request strip shows it:
//   - locked (the client submitted) is done;
//   - an answer the check passed is done;
//   - an answer the check flagged, or one staff marked to come back to, needs attention;
//   - any other saved answer is in progress;
//   - no answer is not started.
func questionStatus(q questionRow) string {
	switch {
	case q.AnswerState == "locked":
		return stDone
	case questionNeedsAttention(q):
		return stAttention
	case q.AnswerState == "draft" && q.ValidationStatus == "pass":
		return stDone
	case q.AnswerState == "draft":
		return stProgress
	}
	return stNone
}

func questionNeedsAttention(q questionRow) bool {
	return q.ComeBack || q.ValidationStatus == "needs_attention" || q.ValidationStatus == "fail"
}

// CheckTone is the notice tone for a request's answer check result.
func (q questionRow) CheckTone() string {
	if q.ValidationStatus == "pass" {
		return stDone
	}
	return stAttention
}

// CheckText is the answer check message with its Missing: line, in one sentence pair.
func (q questionRow) CheckText() string {
	if q.ValidationMissing == "" {
		return q.ValidationMessage
	}
	return strings.TrimSpace(q.ValidationMessage + " Missing: " + q.ValidationMissing)
}

// setTone maps a set's stored status to a status key and the word shown with it. A set
// whose deadline has passed and isn't served reads Overdue in red, whatever it is
// waiting on.
func setTone(status string, overdue bool) (key, word string) {
	if overdue && status != "served" && status != "analyzed" {
		return stOverdue, statusWords[stOverdue]
	}
	switch status {
	case "processing":
		return stProgress, "Reading the document"
	case "ready":
		return stNone, "Ready to send"
	case "shared":
		return stProgress, "With the client"
	case "in_progress":
		return stProgress, "Client answering"
	case "submitted":
		return stAttention, "Client finished: review"
	case "firm_reviewed":
		return stAttention, "Firm reviewed: attorney review"
	case "attorney_approved":
		return stProgress, "Approved: ready to serve"
	case "served":
		return stDone, "Served"
	case "analyzing":
		return stProgress, "Checking the answers"
	case "analyzed":
		return stDone, "Answers checked"
	case "failed":
		return stAttention, "Processing incomplete: review the document and analysis passes"
	case "source_trashed":
		return stAttention, "Source document trashed"
	}
	return stNone, statusWords[stNone]
}

// stripCell is one request in a request strip.
type stripCell struct {
	Number string // the request number as served: 4, 5a, 3 to 5
	Status string // a status key
	Href   string // where the cell goes; an anchor such as #q-4, or empty
	Label  string // what a screen reader hears: "Request 4: Done"
}

// Word is the status word for the cell.
func (c stripCell) Word() string { return statusWord(c.Status) }

// statusCount is how many requests in a strip have one status.
type statusCount struct {
	Status string
	N      int
}

// Text reads like "3 in progress".
func (c statusCount) Text() string {
	w := statusCountWords[c.Status]
	if c.N == one {
		return fmt.Sprintf("%d %s", c.N, w.One)
	}
	return fmt.Sprintf("%d %s", c.N, w.Many)
}

// strip is a request strip: each request in a set as one cell, colored by its status,
// like a row of file tabs. Large strips print the request number in each cell.
type strip struct {
	Name   string // what the strip is for, read before the counts: "Requests"
	Cells  []stripCell
	Counts []statusCount
	Done   int
	Total  int
	Large  bool
}

// Summary is the strip in words: "5 of 12 done; 3 in progress, 2 need attention".
func (st strip) Summary() string {
	if st.Total == zero {
		return "No requests yet"
	}
	var rest []string
	for _, c := range st.Counts {
		if c.Status != stDone {
			rest = append(rest, c.Text())
		}
	}
	out := fmt.Sprintf("%d of %d done", st.Done, st.Total)
	if len(rest) > zero {
		out += "; " + strings.Join(rest, ", ")
	}
	return out
}

// Progress is the strip as a single progress bar.
func (st strip) Progress() progressBar {
	return progressBar{Value: st.Done, Max: st.Total, Label: st.Name}
}

// newStrip builds a strip from cells, counting each status.
func newStrip(name string, cells []stripCell, large bool) strip {
	st := strip{Name: name, Cells: cells, Total: len(cells), Large: large}
	n := map[string]int{}
	for i := range st.Cells {
		c := &st.Cells[i]
		if _, ok := statusWords[c.Status]; !ok {
			c.Status = stNone
		}
		if c.Label == "" {
			c.Label = "Request " + c.Number + ": " + c.Word()
		}
		n[c.Status]++
	}
	st.Done = n[stDone]
	for _, k := range statusOrder {
		if n[k] > zero {
			st.Counts = append(st.Counts, statusCount{Status: k, N: n[k]})
		}
	}
	return st
}

// Called relabels every cell with another noun: "Question 4: Done" on client pages.
func (st strip) Called(noun string) strip {
	cells := make([]stripCell, len(st.Cells))
	for i, c := range st.Cells {
		c.Label = noun + " " + c.Number + ": " + c.Word()
		cells[i] = c
	}
	st.Cells = cells
	return st
}

// questionStrip builds a strip from a set's questions. href, when set, gives each
// cell's link (an anchor on the same page, usually). overdue turns every request that
// isn't done red.
func questionStrip(name string, qs []questionRow, href func(questionRow) string, overdue, large bool) strip {
	cells := make([]stripCell, zero, len(qs))
	for _, q := range qs {
		c := stripCell{Number: q.Number, Status: questionStatus(q)}
		if overdue && c.Status != stDone {
			c.Status = stOverdue
		}
		if href != nil {
			c.Href = href(q)
		}
		cells = append(cells, c)
	}
	return newStrip(name, cells, large)
}

// questionAnchor is the in-page anchor id of a request card: q-<number>.
func questionAnchor(number string) string {
	var b strings.Builder
	for _, r := range number {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	return "q-" + b.String()
}

// progressBar is a single progress bar: Value of Max, with a label read before it.
type progressBar struct {
	Value int
	Max   int
	Label string
}

// Text reads like "5 of 12".
func (p progressBar) Text() string { return fmt.Sprintf("%d of %d", p.Value, p.Max) }

// deadline is a due date as every page shows it: the date, and how far off it is in the
// firm's time zone. Past dates read Overdue in red.
type deadline struct {
	Date     string // YYYY-MM-DD, for <time datetime>
	Text     string // Jan 4, 2027
	Overdue  bool
	DueToday bool
	Days     int    // days left; negative when overdue
	Note     string // Due today, Due in 3 days; when overdue, "by 2 days" (drawn after the word Overdue)
}

// Set reports whether there is a date.
func (d deadline) Set() bool { return d.Date != "" }

// newDeadline reads a YYYY-MM-DD date against today in the firm's time zone.
func newDeadline(date string, today time.Time) deadline {
	if date == "" {
		return deadline{}
	}
	t, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return deadline{Date: date, Text: date}
	}
	d := deadline{Date: date, Text: t.Format("Jan 2, 2006")}
	y, m, dd := today.Date()
	base := time.Date(y, m, dd, zero, zero, zero, zero, time.UTC)
	d.Days = int(t.Sub(base).Hours()) / hoursPerDay
	switch {
	case d.Days < zero && -d.Days == one:
		d.Overdue, d.Note = true, "by 1 day"
	case d.Days < zero:
		d.Overdue, d.Note = true, fmt.Sprintf("by %d days", -d.Days)
	case d.Days == zero:
		d.DueToday, d.Note = true, "Due today"
	case d.Days == one:
		d.Note = "Due tomorrow"
	default:
		d.Note = fmt.Sprintf("Due in %d days", d.Days)
	}
	return d
}

// setSummary is one set as a row on Home, the matter tab and the widget.
type setSummary struct {
	ID       string
	Title    string
	Matter   string
	MatterID string
	Status   string // status key
	Word     string // status word
	Due      deadline
	Strip    strip
	// NeedsCorrection marks a requests set whose split did not read the document
	// completely (empty, or partial without review) or that holds no requests.
	NeedsCorrection bool
}

// summarizeSets turns list rows into display rows with deadlines read in the firm's time
// zone and a request strip per set.
func (s *Server) summarizeSets(ctx context.Context, sets []setListItem, today time.Time) ([]setSummary, error) {
	ids := make([]string, zero, len(sets))
	for _, it := range sets {
		ids = append(ids, it.ID)
	}
	qs, err := s.stripQuestions(ctx, ids)
	if err != nil {
		return nil, err
	}
	states, err := s.parseStates(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]setSummary, zero, len(sets))
	for _, it := range sets {
		due := newDeadline(it.Deadline, today)
		key, word := setTone(it.Status, due.Overdue)
		out = append(out, setSummary{ID: it.ID, Title: it.Title, Matter: it.MatterName, MatterID: it.MatterID,
			Status: key, Word: word, Due: due,
			Strip:           questionStrip("Requests", qs[it.ID], nil, due.Overdue && it.Status != "served", false),
			NeedsCorrection: needsCorrection(it.Status, states[it.ID])})
	}
	return out, nil
}

// parseStateRow is one set's requests-quality read for a list row.
type parseStateRow struct {
	Direction string
	Flag      string
	Reviewed  bool
	Count     int
}

// parseStates reads each set's split quality and request count in one query.
func (s *Server) parseStates(ctx context.Context, setIDs []string) (map[string]parseStateRow, error) {
	out := map[string]parseStateRow{}
	if len(setIDs) == zero {
		return out, nil
	}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT s.id, s.direction, s.parse_flag, s.parse_reviewed_at IS NOT NULL,
       (SELECT count(*) FROM questions q WHERE q.set_id = s.id)
  FROM sets s WHERE s.id = ANY($1::text[])`, textArrayValue(setIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var p parseStateRow
		if err := rows.Scan(&id, &p.Direction, &p.Flag, &p.Reviewed, &p.Count); err != nil {
			return nil, err
		}
		out[id] = p
	}
	return out, rows.Err()
}

// needsCorrection reports whether a list row's set still owes its requests a
// correction: a requests set that is not done, whose split read no requests or holds
// none, or whose partial split the firm has not reviewed.
func needsCorrection(status string, p parseStateRow) bool {
	switch status {
	case "served", "analyzed", "source_trashed":
		return false
	}
	if p.Direction != "requests_received" {
		return false
	}
	if p.Flag == "empty" || p.Count == zero {
		return true
	}
	return p.Flag == "partial" && !p.Reviewed
}

// stripQuestions reads just enough of each set's questions to draw its strip.
func (s *Server) stripQuestions(ctx context.Context, setIDs []string) (map[string][]questionRow, error) {
	out := map[string][]questionRow{}
	if len(setIDs) == zero {
		return out, nil
	}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT set_id, number, answer_state, COALESCE(validation_status, ''), come_back
  FROM questions WHERE set_id = ANY($1::text[]) ORDER BY set_id, sort_order`, textArrayValue(setIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var setID string
		var q questionRow
		if err := rows.Scan(&setID, &q.Number, &q.AnswerState, &q.ValidationStatus, &q.ComeBack); err != nil {
			return nil, err
		}
		out[setID] = append(out[setID], q)
	}
	return out, rows.Err()
}

// typeWords is a set type as people read it.
var typeWords = map[string]string{
	"interrogatories":         "Interrogatories",
	"requests_for_production": "Requests for production",
	"requests_for_admission":  "Requests for admission",
	"mixed":                   "Mixed requests",
	"unknown":                 "Type not set",
	"checklist":               "Checklist",
}

func typeWord(t string) string {
	if w, ok := typeWords[t]; ok {
		return w
	}
	return t
}

// itemTypeWords is one request's type as people read it.
var itemTypeWords = map[string]string{
	"interrogatory":          "Interrogatory",
	"request_for_production": "Request for production",
	"request_for_admission":  "Request for admission",
	"checklist_item":         "Checklist item",
}

func itemTypeWord(t string) string {
	if w, ok := itemTypeWords[t]; ok {
		return w
	}
	return t
}

// Page shell.

// navItem is one link in the left navigation.
type navItem struct {
	Key     string
	Label   string
	Href    string
	Current bool
}

// navPlan is the left navigation in order. An item shows only when a page route with
// its path is registered and the viewer may open it, so a slice's screen appears in the
// navigation the moment its route group registers the path named here. Sets goes to the
// matter's Discovery tab inside a matter and to Home outside one.
var navPlan = []struct {
	Key, Label, Path, MatterPath string
	Firmwide                     bool // not about one matter: no matter_id on the link
}{
	{Key: "sets", Label: "Sets", Path: "/home", MatterPath: "/matter"},
	{Key: "questions", Label: "Questions from clients", Path: "/questions"},
	{Key: "productions", Label: "Productions", Path: "/productions"},
	{Key: "exhibits", Label: "Exhibits", Path: "/exhibits"},
	{Key: "privilege", Label: "Privilege log", Path: "/privilege-log"},
	{Key: "setup", Label: "Setup", Path: "/admin/setup", Firmwide: true},
}

// pageRoute finds the registered GET page route at p.
func (s *Server) pageRoute(p string) (route, bool) {
	for _, rt := range s.routes() {
		if rt.Page && rt.Method == "GET" && rt.Path == p {
			return rt, true
		}
	}
	return route{}, false
}

// nav builds the left navigation for a firm viewer, current marked.
func (s *Server) nav(v viewer, ctxTok, matterID, current string) []navItem {
	var out []navItem
	for _, it := range navPlan {
		p := it.Path
		if matterID != "" && it.MatterPath != "" {
			p = it.MatterPath
		}
		rt, ok := s.pageRoute(p)
		if !ok || rt.Client || (rt.Admin && !v.admin()) {
			continue
		}
		mid := matterID
		if it.Firmwide {
			mid = ""
		}
		out = append(out, navItem{Key: it.Key, Label: it.Label, Href: pageLink(ctxTok, p, "matter_id", mid), Current: it.Key == current})
	}
	return out
}

// pageLink is a module page address with the context token and query pairs; empty
// values are left out.
func pageLink(ctxTok, p string, kv ...string) string {
	q := url.Values{"context": {ctxTok}}
	for i := zero; i+one < len(kv); i += one + one {
		if kv[i+one] != "" {
			q.Set(kv[i], kv[i+one])
		}
	}
	return Prefix + p + "?" + q.Encode()
}

// pageHead is the sticky page header: title, a subtitle line, and the page's actions.
// Nav names the current left navigation item.
type pageHead struct {
	Title    string
	Subtitle string
	Nav      string
	Actions  []action
}

// action is one button in a header or card. A link action has Href. A post action has
// API, the endpoint path after /api/, and posts the context, the frame CSRF token, the
// Return page and Fields.
type action struct {
	Label  string
	Kind   string // primary, secondary or danger; empty is secondary
	Href   string
	API    string
	Return string
	Fields map[string]string
}

// Class is the button class for the action's kind.
func (a action) Class() string {
	switch a.Kind {
	case "primary":
		return "btn btn-primary"
	case "danger":
		return "btn btn-danger"
	}
	return "btn btn-secondary"
}

// tab is one tab in a tab row. Tabs are links, so they work without JavaScript.
type tab struct {
	Label   string
	Href    string
	Current bool
	Count   int
}

// chip is a small link to an anchor on the page: "Request 4".
type chip struct {
	Label  string
	Href   string
	Status string
}

// panelSection is one titled block of text in a side panel, kept as written (line
// breaks and all): a set's instructions or definitions.
type panelSection struct {
	Heading string
	Text    string
}

// empty is an empty state: what's missing and what to do about it. Its action is a
// link; a step that posts belongs in a card with its form.
type empty struct {
	Title  string
	Body   string
	Action *action
}

// Static assets.

// assetList is every embedded pages file with ext, first first, then the rest in name
// order. A slice's pages/<slice>.css or pages/<slice>.js is linked on every page without
// editing the layout.
func assetList(ext, first string) []string {
	names, _ := fs.Glob(pagesFS, "pages/*"+ext)
	out := []string{first}
	var rest []string
	for _, n := range names {
		if b := path.Base(n); b != first {
			rest = append(rest, b)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

func stylesheets() []string { return assetList(".css", "style.css") }
func scripts() []string     { return assetList(".js", "app.js") }

// dict builds a map for a template block from name and value pairs.
func dict(kv ...any) (map[string]any, error) {
	if len(kv)%(one+one) != zero {
		return nil, fmt.Errorf("dict: odd number of arguments")
	}
	m := make(map[string]any, len(kv)/(one+one))
	for i := zero; i < len(kv); i += one + one {
		k, ok := kv[i].(string)
		if !ok {
			return nil, fmt.Errorf("dict: key %v is not a string", kv[i])
		}
		m[k] = kv[i+one]
	}
	return m, nil
}
