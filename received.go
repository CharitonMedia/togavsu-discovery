package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Answers received (slice I): the page at /sets/{id}/received with one tab per pass,
// the people found, the deficiency list and the outputs (report, Golden Rule letter,
// motion to compel). Candor shows on its tab, marked internal, and is never read by
// the deficiency list or any output.

// passLabels names each answers received pass as people read it.
var passLabels = map[string]string{
	"inventory":   "Inventory",
	"people":      "People",
	"sufficiency": "Sufficiency",
	"consistency": "Consistency",
	"candor":      "Candor",
	"admissions":  "Admissions",
}

func passLabel(pass string) string {
	if l, ok := passLabels[pass]; ok {
		return l
	}
	return "The pass"
}

// passTone is a pass's stored state as a status key and its word.
func passTone(state string) (key, word string) {
	switch state {
	case "running":
		return stProgress, "Running"
	case "done":
		return stDone, "Done"
	case "failed":
		return stAttention, "Failed"
	}
	return stNone, "Not run"
}

// passRow is one saved pass from analyses.
type passRow struct {
	Pass     string
	State    string
	Result   []byte
	Error    string
	Finished sql.NullTime
}

// passRows reads every saved answers received pass of a set, by pass.
func (s *Server) passRows(ctx context.Context, setID string) (map[string]passRow, error) {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT pass, status, result, error_message, finished_at FROM analyses WHERE set_id = $1`, setID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]passRow{}
	for rows.Next() {
		var p passRow
		if err := rows.Scan(&p.Pass, &p.State, &p.Result, &p.Error, &p.Finished); err != nil {
			return nil, err
		}
		out[p.Pass] = p
	}
	return out, rows.Err()
}

// Deficiency list.

// deficiency is one blank, deficient or objected answer with the reasons the passes
// give. Kind is blank, deficient or objected; an objected answer that also falls short
// keeps the kind objected and lists both reasons.
type deficiency struct {
	Number   string   `json:"number"`
	Label    string   `json:"label"`
	Kind     string   `json:"kind"`
	KindWord string   `json:"kind_word"`
	Question string   `json:"question"`
	Answer   string   `json:"answer"`
	Reasons  []string `json:"reasons"`
}

var deficiencyKinds = []string{"blank", "deficient", "objected"}

var deficiencyKindWords = map[string]string{
	"blank":     "Blank",
	"deficient": "Deficient",
	"objected":  "Objected",
}

var completenessWords = map[string]string{
	"partial": "Partial answer.",
	"evasive": "The answer avoids the information asked for.",
	"refused": "The answer declines to give the information.",
}

// buildDeficiencies lists every blank, deficient or objected answer from the inventory
// and sufficiency passes, in number order. It reads only what readOpposing returns,
// which never includes candor.
func buildDeficiencies(setType string, a opposingRead) []deficiency {
	q := map[string]splitItem{}
	for _, it := range a.Items {
		q[it.Number] = it
	}
	byNum := map[string]*deficiency{}
	var order []string
	add := func(n, kind string) *deficiency {
		if d, ok := byNum[n]; ok {
			return d
		}
		d := &deficiency{Number: n, Label: itemLabel(setType, n), Kind: kind, KindWord: deficiencyKindWords[kind],
			Question: stripNumberHeading(q[n].Question), Answer: strings.TrimSpace(q[n].Answer)}
		byNum[n] = d
		order = append(order, n)
		return d
	}
	for _, i := range a.Inventory {
		n := i.QuestionNumber.String()
		switch {
		case i.Objection != nil || i.State == "objected":
			d := add(n, "objected")
			reason := "The answer objects."
			if i.Objection != nil {
				text := strings.TrimSpace(i.Objection.Text)
				grounds := strings.TrimSpace(i.Objection.Grounds)
				switch {
				case text != "" && grounds != "" && !strings.Contains(strings.ToLower(text), strings.ToLower(grounds)):
					reason = "Objection: " + text + " (Grounds: " + grounds + ")"
				case text != "":
					reason = "Objection: " + text
				case grounds != "":
					reason = "Objection on the grounds: " + grounds
				}
			}
			d.Reasons = append(d.Reasons, reason)
		case i.State == "blank":
			d := add(n, "blank")
			d.Reasons = append(d.Reasons, "No answer was given.")
		}
	}
	for _, x := range a.Sufficiency {
		if x.MeetsCall {
			continue
		}
		n := x.QuestionNumber.String()
		d, listed := byNum[n]
		if listed && d.Kind == "blank" {
			continue
		}
		if !listed {
			d = add(n, "deficient")
		}
		if w := completenessWords[strings.ToLower(strings.TrimSpace(x.Completeness))]; w != "" && d.Kind == "deficient" {
			d.Reasons = append(d.Reasons, w)
		}
		if m := strings.TrimSpace(x.Missing); m != "" {
			d.Reasons = append(d.Reasons, "Missing: "+strings.TrimRight(m, ". ")+".")
		}
		if w := strings.TrimSpace(x.Why); w != "" {
			d.Reasons = append(d.Reasons, w)
		}
		if len(d.Reasons) == zero {
			d.Reasons = append(d.Reasons, "The answer does not meet the call of the question.")
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return numericLess(order[i], order[j]) })
	out := make([]deficiency, zero, len(order))
	for _, n := range order {
		out = append(out, *byNum[n])
	}
	return out
}

// filterDeficiencies keeps one kind; "" or "all" keeps everything.
func filterDeficiencies(list []deficiency, kind string) []deficiency {
	if kind == "" || kind == "all" {
		return list
	}
	var out []deficiency
	for _, d := range list {
		if d.Kind == kind {
			out = append(out, d)
		}
	}
	return out
}

// countDeficiencies counts each kind.
func countDeficiencies(list []deficiency) map[string]int {
	out := map[string]int{"all": len(list)}
	for _, k := range deficiencyKinds {
		out[k] = zero
	}
	for _, d := range list {
		out[d.Kind]++
	}
	return out
}

var errBadKind = &inputError{Status: http.StatusUnprocessableEntity, Code: "bad_kind",
	Msg: "kind must be all, blank, deficient or objected"}

func checkKind(kind string) error {
	if kind == "" || kind == "all" || deficiencyKindWords[kind] != "" {
		return nil
	}
	return errBadKind
}

// deficiencyDOCXLines is the deficiency list as paragraphs for trial prep.
func deficiencyDOCXLines(set setRow, m coreMatter, list []deficiency, kind string) []string {
	lines := []string{"DEFICIENCY LIST", m.Name}
	if m.CaseNumber != "" {
		lines = append(lines, "Case No. "+m.CaseNumber)
	}
	lines = append(lines, set.Title, "For trial preparation. Built from the inventory and sufficiency passes.")
	if w := deficiencyKindWords[kind]; w != "" {
		lines = append(lines, "Showing "+strings.ToLower(w)+" answers only.")
	}
	lines = append(lines, "")
	if len(list) == zero {
		lines = append(lines, "No blank, deficient or objected answers found.")
	}
	for _, d := range list {
		lines = append(lines, d.Label+": "+d.KindWord)
		if d.Question != "" {
			lines = append(lines, "Question: "+d.Question)
		}
		if d.Answer != "" {
			lines = append(lines, "Answer given: "+d.Answer)
		} else {
			lines = append(lines, "Answer given: none")
		}
		for _, r := range d.Reasons {
			lines = append(lines, "Reason: "+r)
		}
		lines = append(lines, "")
	}
	return lines
}

var errNotReceivedSet = &inputError{Status: http.StatusConflict, Code: "not_answers_received",
	Msg: "This page is for answers received from the other side. Open the set page instead."}

// receivedSet loads a set the viewer may see that holds answers received, and its matter.
func (s *Server) receivedSet(ctx context.Context, tok, id string) (setRow, coreMatter, error) {
	set, err := s.requireSet(ctx, tok, id)
	if err != nil {
		return setRow{}, coreMatter{}, err
	}
	if set.Direction != "answers_received" {
		return setRow{}, coreMatter{}, errNotReceivedSet
	}
	m, err := s.requireMatter(ctx, tok, set.MatterID)
	return set, m, err
}

// Templates.

// templateLoaded reports whether the firm has an active template of kind, read through
// activeTemplateFileID, the lookup libraryTemplateText (and so draftMotion and
// draftLetter) uses.
func (s *Server) templateLoaded(ctx context.Context, kind string) (bool, error) {
	if s.c.TemplateText != nil {
		t, err := s.c.TemplateText(kind)
		return err == nil && strings.TrimSpace(t) != "", nil
	}
	id, err := s.activeTemplateFileID(ctx, kind)
	return id != "", err
}

// setupPath is the setup screen's path: the setup checklist once it is registered, the
// library page until then.
func (s *Server) setupPath() string {
	if _, ok := s.pageRoute("/admin/setup"); ok {
		return "/admin/setup"
	}
	return "/admin/library"
}

// People found.

type personFound struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Role      string `json:"role_hint"`
	Context   string `json:"context"`
	ContactID string `json:"contact_id,omitempty"`
	Matched   bool   `json:"matched_existing_contact"`
}

// KindWord is Person or Organization.
func (p personFound) KindWord() string {
	if p.Kind == "organization" {
		return "Organization"
	}
	return "Person"
}

func (s *Server) peopleFound(ctx context.Context, setID string) ([]personFound, error) {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT id, name, kind, role_hint, context, COALESCE(contact_id, ''), contact_matched
  FROM people_found WHERE set_id = $1 ORDER BY lower(name)`, setID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []personFound
	for rows.Next() {
		var p personFound
		if err := rows.Scan(&p.ID, &p.Name, &p.Kind, &p.Role, &p.Context, &p.ContactID, &p.Matched); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// doneMessage answers a successful write like done, adding a ?message= line when a form
// asked to go back to a page.
func (s *Server) doneMessage(w http.ResponseWriter, r *http.Request, status int, v any, msg string) {
	if ret := wantsPage(r); ret != "" {
		if u, err := url.Parse(ret); err == nil {
			q := u.Query()
			q.Set("context", contextToken(r))
			if msg != "" {
				q.Set("message", msg)
			}
			u.RawQuery = q.Encode()
			http.Redirect(w, r, Prefix+u.String(), http.StatusSeeOther)
			return
		}
	}
	writeJSON(w, status, v)
}

// The page.

// passView is one pass as its tab and the pass list show it.
type passView struct {
	Key      string
	Label    string
	Status   string
	Word     string
	Finished string
	Error    string
	ByRule   bool
	Internal bool
	Href     string
	Run      *action
}

type inventoryRow struct {
	Label, Status, Word, Summary, Objection string
}

type sufficiencyCard struct {
	Label, Question, Answer, Status, Word, Completeness, Missing, Why string
}

type quoteRef struct {
	Label, Quote string
}

type conflictCard struct {
	Kind, Description string
	A, B              quoteRef
}

type candorItem struct {
	Label, Quote, Reason string
}

type admissionRow struct {
	Label, Fact, Quote string
}

// outputButton is the letter or motion: a post action when the firm's template is
// loaded, or the line that says which template to add.
type outputButton struct {
	Name      string
	Action    *action
	Missing   string // "Add your motion to compel template on the Setup screen"
	SetupHref string // set when the viewer may open the setup screen
	Blocked   string // why there is nothing to draft yet
}

type receivedView struct {
	ID          string
	Title       string
	Type        string
	Tab         string
	Tabs        []tab
	Passes      []passView
	Pass        *passView
	Inventory   []inventoryRow
	People      []personFound
	Sufficiency []sufficiencyCard
	Conflicts   []conflictCard
	Candor      []candorItem
	Admissions  []admissionRow
	Defs        []deficiency
	Filter      string
	Filters     []tab
	Counts      map[string]int
	Report      action
	Letter      outputButton
	Motion      outputButton
	Return      string
	Back        string
	Export      action
}

var receivedTabs = append(append([]string(nil), answerPasses...), "deficiencies")

func (s *Server) receivedPage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, m, err := s.receivedSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cur := r.URL.Query().Get("tab")
	if !containsString(receivedTabs, cur) {
		cur = "inventory"
	}
	filter := r.URL.Query().Get("kind")
	if checkKind(filter) != nil || filter == "all" {
		filter = ""
	}
	view, err := s.buildReceivedView(ctx, v, contextToken(r), set, cur, filter)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	head := pageHead{Title: set.Title, Subtitle: matterLine(m) + ": answers received", Nav: "sets",
		Actions: []action{{Label: "Run every pass", API: "sets/" + set.ID + "/process", Return: view.Return}}}
	s.page(w, r, v, "received", head, &m, view)
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (s *Server) buildReceivedView(ctx context.Context, v viewer, ctxTok string, set setRow, cur, filter string) (receivedView, error) {
	base := "/sets/" + set.ID + "/received"
	ret := base + "?tab=" + cur
	if cur == "deficiencies" && filter != "" {
		ret += "&kind=" + filter
	}
	view := receivedView{ID: set.ID, Title: set.Title, Type: typeWord(set.EffectiveType()), Tab: cur, Filter: filter, Return: ret,
		Back: pageLink(ctxTok, "/sets/"+set.ID)}
	view.Export = action{Label: "Export to Word", Kind: "primary", API: "sets/" + set.ID + "/deficiencies/export", Return: ret}
	if filter != "" {
		view.Export.Fields = map[string]string{"kind": filter}
	}
	rows, err := s.passRows(ctx, set.ID)
	if err != nil {
		return view, err
	}
	var loc *time.Location
	if f, err := s.firm(ctx, v.Token); err == nil && f.TimeZone != "" {
		loc, _ = time.LoadLocation(f.TimeZone)
	}
	if loc == nil {
		loc = time.UTC
	}
	for _, p := range answerPasses {
		row := rows[p]
		key, word := passTone(row.State)
		pv := passView{Key: p, Label: passLabel(p), Status: key, Word: word, Internal: p == "candor",
			Href: pageLink(ctxTok, base, "tab", p), Error: strings.TrimSpace(row.Error)}
		if row.Finished.Valid {
			pv.Finished = row.Finished.Time.In(loc).Format("Jan 2, 2006, 3:04 PM")
		}
		var flag struct {
			ByRule bool `json:"by_rule"`
		}
		_ = json.Unmarshal(row.Result, &flag)
		pv.ByRule = row.State == "done" && flag.ByRule
		if row.State != "running" {
			label := "Run " + strings.ToLower(pv.Label)
			switch row.State {
			case "failed":
				label = "Retry " + strings.ToLower(pv.Label)
			case "done":
				label = "Run " + strings.ToLower(pv.Label) + " again"
			}
			kind := "secondary"
			if row.State != "done" {
				kind = "primary"
			}
			pv.Run = &action{Label: label, Kind: kind, API: "sets/" + set.ID + "/passes/" + p + "/retry", Return: base + "?tab=" + p}
		}
		view.Passes = append(view.Passes, pv)
		t := tab{Label: pv.Label, Href: pv.Href, Current: cur == p}
		if p == "candor" {
			t.Label = "Candor (internal)"
		}
		view.Tabs = append(view.Tabs, t)
		if cur == p {
			pvCopy := pv
			view.Pass = &pvCopy
		}
	}

	setType := set.EffectiveType()
	a, err := s.readOpposing(ctx, set.ID)
	if err != nil {
		return view, err
	}
	all := buildDeficiencies(setType, a)
	view.Counts = countDeficiencies(all)
	view.Tabs = append(view.Tabs, tab{Label: "Deficiency list", Href: pageLink(ctxTok, base, "tab", "deficiencies"),
		Current: cur == "deficiencies", Count: len(all)})
	view.Defs = filterDeficiencies(all, filter)
	view.Filters = append(view.Filters, tab{Label: "All", Href: pageLink(ctxTok, base, "tab", "deficiencies"), Current: filter == "", Count: view.Counts["all"]})
	for _, k := range deficiencyKinds {
		view.Filters = append(view.Filters, tab{Label: deficiencyKindWords[k], Href: pageLink(ctxTok, base, "tab", "deficiencies", "kind", k),
			Current: filter == k, Count: view.Counts[k]})
	}

	done := func(p string, out any) bool {
		row, ok := rows[p]
		return ok && row.State == "done" && json.Unmarshal(row.Result, out) == nil
	}
	q := map[string]splitItem{}
	for _, it := range a.Items {
		q[it.Number] = it
	}
	switch cur {
	case "inventory":
		for _, i := range a.Inventory {
			row := inventoryRow{Label: itemLabel(setType, i.QuestionNumber.String()), Summary: strings.TrimSpace(i.AnswerSummary)}
			switch i.State {
			case "objected":
				row.Status, row.Word = stAttention, "Objected"
			case "blank":
				row.Status, row.Word = stAttention, "Blank"
			default:
				row.Status, row.Word = stDone, "Answered"
			}
			if i.Objection != nil {
				row.Objection = strings.TrimSpace(i.Objection.Text)
			}
			view.Inventory = append(view.Inventory, row)
		}
	case "people":
		if view.People, err = s.peopleFound(ctx, set.ID); err != nil {
			return view, err
		}
	case "sufficiency":
		for _, x := range a.Sufficiency {
			n := x.QuestionNumber.String()
			c := sufficiencyCard{Label: itemLabel(setType, n), Question: stripNumberHeading(q[n].Question), Answer: strings.TrimSpace(q[n].Answer),
				Completeness: strings.TrimSpace(x.Completeness), Missing: strings.TrimSpace(x.Missing), Why: strings.TrimSpace(x.Why)}
			if x.MeetsCall {
				c.Status, c.Word = stDone, "Meets the call"
			} else {
				c.Status, c.Word = stAttention, "Falls short"
			}
			view.Sufficiency = append(view.Sufficiency, c)
		}
	case "consistency":
		var res struct {
			Conflicts []struct {
				Kind        string `json:"kind"`
				Description string `json:"description"`
				A, B        struct {
					QuestionNumber flexString `json:"question_number"`
					Quote          string     `json:"quote"`
				}
			} `json:"conflicts"`
		}
		if done("consistency", &res) {
			for _, c := range res.Conflicts {
				view.Conflicts = append(view.Conflicts, conflictCard{Kind: conflictWord(c.Kind), Description: strings.TrimSpace(c.Description),
					A: quoteRef{Label: itemLabel(setType, c.A.QuestionNumber.String()), Quote: c.A.Quote},
					B: quoteRef{Label: itemLabel(setType, c.B.QuestionNumber.String()), Quote: c.B.Quote}})
			}
		}
	case "candor":
		// Shown only here, on its internal tab. No output reads this pass.
		var res struct {
			Items []struct {
				QuestionNumber flexString `json:"question_number"`
				Quote          string     `json:"quote"`
				Reason         string     `json:"reason"`
			} `json:"items"`
		}
		if done("candor", &res) {
			for _, c := range res.Items {
				view.Candor = append(view.Candor, candorItem{Label: itemLabel(setType, c.QuestionNumber.String()), Quote: c.Quote, Reason: c.Reason})
			}
		}
	case "admissions":
		var res struct {
			Admissions []admission `json:"admissions"`
		}
		if done("admissions", &res) {
			for _, ad := range res.Admissions {
				label := "From the answers"
				if n := ad.QuestionNumber.String(); n != "" {
					label = itemLabel(setType, n)
				}
				view.Admissions = append(view.Admissions, admissionRow{Label: label, Fact: strings.TrimSpace(ad.Fact), Quote: strings.TrimSpace(ad.Quote)})
			}
		}
	}

	view.Report = action{Label: "File the report to the matter", Kind: "primary", API: "sets/" + set.ID + "/report", Return: ret}
	defs, objs := motionSections(a)
	letterList := letterItems(a)
	if view.Letter, err = s.outputButton(ctx, v, ctxTok, "letter", "Golden Rule letter", "Draft the Golden Rule letter",
		"sets/"+set.ID+"/letter", ret, len(letterList) > zero, "No unanswered or incomplete answers to list yet. Run the inventory and sufficiency passes first."); err != nil {
		return view, err
	}
	if view.Motion, err = s.outputButton(ctx, v, ctxTok, "motion", "motion to compel", "Draft the motion to compel",
		"sets/"+set.ID+"/motion", ret, len(defs)+len(objs) > zero, "No objections or deficient answers to compel yet. Run the inventory and sufficiency passes first."); err != nil {
		return view, err
	}
	return view, nil
}

func (s *Server) outputButton(ctx context.Context, v viewer, ctxTok, kind, name, label, api, ret string, ready bool, blocked string) (outputButton, error) {
	b := outputButton{Name: name}
	loaded, err := s.templateLoaded(ctx, kind)
	if err != nil {
		return b, err
	}
	if !loaded {
		b.Missing = "Add your " + name + " template on the Setup screen"
		if v.admin() {
			b.SetupHref = pageLink(ctxTok, s.setupPath())
		}
		return b, nil
	}
	if !ready {
		b.Blocked = blocked
		return b, nil
	}
	b.Action = &action{Label: label, API: api, Return: ret}
	return b, nil
}

func conflictWord(kind string) string {
	switch kind {
	case "date":
		return "Dates conflict"
	case "amount":
		return "Amounts conflict"
	case "name":
		return "Names conflict"
	case "place":
		return "Places conflict"
	}
	return "Facts conflict"
}

// JSON endpoints.

type deficiencyExportInput struct {
	Kind string `json:"kind"`
}

func (s *Server) listDeficiencies(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, _, err := s.receivedSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	kind := r.URL.Query().Get("kind")
	if err := checkKind(kind); err != nil {
		s.fail(w, r, err)
		return
	}
	a, err := s.readOpposing(ctx, set.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	all := buildDeficiencies(set.EffectiveType(), a)
	list := filterDeficiencies(all, kind)
	if list == nil {
		list = []deficiency{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": list, "counts": countDeficiencies(all),
		"passes": map[string]bool{"inventory": a.HasInv, "sufficiency": a.HasSuff}})
}

func (s *Server) exportDeficiencies(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, m, err := s.receivedSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in deficiencyExportInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := checkKind(in.Kind); err != nil {
		s.fail(w, r, err)
		return
	}
	a, err := s.readOpposing(ctx, set.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list := filterDeficiencies(buildDeficiencies(set.EffectiveType(), a), in.Kind)
	// Visible to every firm user: trial prep is staff work too.
	f, err := s.publishMatterFile(ctx, v.Token, set.MatterID, set.Title+"-deficiency-list.docx", docxMedia,
		buildDOCX(deficiencyDOCXLines(set, m, list, in.Kind)), false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.doneMessage(w, r, http.StatusCreated, map[string]any{"file_id": f.ID, "count": len(list)},
		"The deficiency list is on the matter as a draft Word file.")
}

func (s *Server) listPeopleFound(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, _, err := s.receivedSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	people, err := s.peopleFound(ctx, set.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if people == nil {
		people = []personFound{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": people})
}

func (s *Server) getReceived(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, _, err := s.receivedSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, err := s.passRows(ctx, set.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	passes := make([]map[string]any, zero, len(answerPasses))
	for _, p := range answerPasses {
		row := rows[p]
		state := row.State
		if state == "" {
			state = "not_run"
		}
		item := map[string]any{"pass": p, "status": state, "retry": state == "failed", "internal": p == "candor"}
		if row.Error != "" {
			item["error_message"] = row.Error
		}
		if row.Finished.Valid {
			item["finished_at"] = row.Finished.Time
		}
		passes = append(passes, item)
	}
	a, err := s.readOpposing(ctx, set.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defs, objs := motionSections(a)
	outputs := map[string]any{"setup_path": Prefix + s.setupPath()}
	for kind, ready := range map[string]bool{"motion": len(defs)+len(objs) > zero, "letter": len(letterItems(a)) > zero} {
		loaded, err := s.templateLoaded(ctx, kind)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		outputs[kind] = map[string]bool{"template_loaded": loaded, "has_items": ready}
	}
	writeJSON(w, http.StatusOK, map[string]any{"set_id": set.ID, "title": set.Title, "passes": passes,
		"deficiency_counts": countDeficiencies(buildDeficiencies(set.EffectiveType(), a)), "outputs": outputs})
}
