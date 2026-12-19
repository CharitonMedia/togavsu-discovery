package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Firm review (slice E). One screen per set, /sets/{id}/review: the requests down the
// left with their flags, the current request in the middle (the plain version, the full
// text as served, the client's answer with its files, the answer history with a word
// diff, the answer check), and the review panel (staff notes, come back to this, the
// objection picker, privilege claims, the versioned firm answer). Every form posts to a
// JSON endpoint and comes back to the same request and filter, so a paralegal working
// through forty answers never loses their place; review.js adds keyboard steps and
// saves without a reload.

// Review filters, in the order the screen offers them.
const (
	reviewAll        = "all"
	reviewAttention  = "attention"
	reviewComeBack   = "come_back"
	reviewUnanswered = "unanswered"
	reviewObjected   = "objected"
)

var reviewFilters = []struct{ Key, Label string }{
	{reviewAll, "All"},
	{reviewAttention, "Needs attention"},
	{reviewComeBack, "Come back"},
	{reviewUnanswered, "Not answered"},
	{reviewObjected, "Objected"},
}

// Flag words, shared by the list, the JSON and the tests.
const (
	flagAttention  = "Needs attention"
	flagComeBack   = "Come back to this"
	flagObjected   = "Objected"
	flagPrivileged = "Privileged"
)

// normalizeFilter is a known filter key; anything else is all.
func normalizeFilter(f string) string {
	for _, rf := range reviewFilters {
		if rf.Key == f {
			return f
		}
	}
	return reviewAll
}

// reviewItem is one request in the review list.
type reviewItem struct {
	ID             string   `json:"id"`
	Number         string   `json:"number"`
	ItemType       string   `json:"item_type"`
	Status         string   `json:"status"`
	StatusWord     string   `json:"status_word"`
	NeedsAttention bool     `json:"needs_attention"`
	ComeBack       bool     `json:"come_back"`
	Objected       bool     `json:"objected"`
	Privileged     bool     `json:"privileged"`
	Answered       bool     `json:"answered"`
	HasFirmAnswer  bool     `json:"has_firm_answer"`
	FlagWords      []string `json:"flags"`
	Href           string   `json:"-"`
	Current        bool     `json:"-"`
}

// newReviewItem reads one request's review state. A request needs attention when the
// answer check flagged it, failed, or couldn't run on an answer. It is answered when the
// client gave text or files, or the firm wrote an answer.
func newReviewItem(q questionRow, files int, privileged, firmAnswer bool) reviewItem {
	it := reviewItem{ID: q.ID, Number: q.Number, ItemType: q.ItemType, ComeBack: q.ComeBack,
		Objected: strings.TrimSpace(q.ObjectionText) != "", Privileged: privileged, HasFirmAnswer: firmAnswer}
	clientAnswered := strings.TrimSpace(q.ClientAnswer) != "" || files > zero
	it.Answered = clientAnswered || firmAnswer
	switch q.ValidationStatus {
	case "needs_attention", "fail":
		it.NeedsAttention = true
	case "unchecked":
		it.NeedsAttention = clientAnswered
	}
	switch {
	case it.ComeBack:
		it.Status, it.StatusWord = stAttention, flagComeBack
	case it.NeedsAttention:
		it.Status, it.StatusWord = stAttention, flagAttention
	case it.Answered:
		it.Status, it.StatusWord = stDone, "Answered"
	default:
		it.Status, it.StatusWord = stNone, "Not answered"
	}
	for _, f := range []struct {
		on   bool
		word string
	}{{it.NeedsAttention, flagAttention}, {it.ComeBack, flagComeBack}, {it.Objected, flagObjected}, {it.Privileged, flagPrivileged}} {
		if f.on && f.word != it.StatusWord {
			it.FlagWords = append(it.FlagWords, f.word)
		}
	}
	if it.FlagWords == nil {
		it.FlagWords = []string{}
	}
	return it
}

// matches reports whether the request is in a filter.
func (it reviewItem) matches(filter string) bool {
	switch filter {
	case reviewAttention:
		return it.NeedsAttention
	case reviewComeBack:
		return it.ComeBack
	case reviewUnanswered:
		return !it.Answered
	case reviewObjected:
		return it.Objected
	}
	return true
}

// filterItems is the requests in a filter, in order.
func filterItems(items []reviewItem, filter string) []reviewItem {
	out := make([]reviewItem, zero, len(items))
	for _, it := range items {
		if it.matches(filter) {
			out = append(out, it)
		}
	}
	return out
}

// reviewCounts is how many requests each filter holds.
func reviewCounts(items []reviewItem) map[string]int {
	out := map[string]int{}
	for _, rf := range reviewFilters {
		out[rf.Key] = zero
	}
	for _, it := range items {
		for _, rf := range reviewFilters {
			if it.matches(rf.Key) {
				out[rf.Key]++
			}
		}
	}
	return out
}

// neighbors finds the previous and next requests in the filter around the current one,
// by order in the set. The current request may be outside the filter (staff cleared its
// come back mark, say); the steps still go to the filtered requests on either side of
// it. pos is its place in the filter from 1, or 0 when it is outside the filter.
func neighbors(all []reviewItem, filter, currentID string) (prev, next string, pos, total int) {
	at := -one
	for i, it := range all {
		if it.ID == currentID {
			at = i
			break
		}
	}
	n := zero
	for i, it := range all {
		if !it.matches(filter) {
			continue
		}
		n++
		switch {
		case i < at:
			prev = it.ID
		case i == at:
			pos = n
		case i > at && next == "" && at >= zero:
			next = it.ID
		}
	}
	return prev, next, pos, n
}

// reviewVersion is one saved version of an answer, with the words changed since the
// version before it.
type reviewVersion struct {
	Version int       `json:"version_number"`
	Text    string    `json:"answer_text"`
	SavedBy string    `json:"saved_by"`
	SavedAt time.Time `json:"created_at"`
	Diff    []diffOp  `json:"diff"`
	Added   int       `json:"words_added"`
	Removed int       `json:"words_removed"`
	When    string    `json:"-"`
}

// First reports whether this is the first version, which has no diff to show.
func (rv reviewVersion) First() bool { return rv.Version <= one }

// withDiffs fills each version's diff against the one before and returns the list
// newest first.
func withDiffs(vs []reviewVersion, loc *time.Location) []reviewVersion {
	prev := ""
	for i := range vs {
		if i > zero {
			vs[i].Diff = wordDiff(prev, vs[i].Text)
			vs[i].Added, vs[i].Removed = diffCounts(vs[i].Diff)
		}
		if vs[i].Diff == nil {
			vs[i].Diff = []diffOp{}
		}
		prev = vs[i].Text
		vs[i].When = vs[i].SavedAt.In(loc).Format("Jan 2, 2006 3:04 PM")
	}
	out := make([]reviewVersion, len(vs))
	for i := range vs {
		out[len(vs)-one-i] = vs[i]
	}
	return out
}

// reviewClaim is one privilege claim on a request.
type reviewClaim struct {
	ID            string `json:"id"`
	Description   string `json:"description"`
	Basis         string `json:"basis"`
	ExhibitNumber string `json:"exhibit_number"`
}

// reviewObjection is one library entry filled in for the current request, ready to drop
// into the objection box.
type reviewObjection struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Text  string `json:"text"`
}

// questionReview is everything the review screen shows for one request.
type questionReview struct {
	Question     questionRow       `json:"question"`
	Item         reviewItem        `json:"item"`
	Files        []answerFile      `json:"answer_files"`
	History      []reviewVersion   `json:"history"`
	FirmAnswer   string            `json:"firm_answer"`
	FirmVersions []reviewVersion   `json:"firm_answers"`
	Claims       []reviewClaim     `json:"privilege_claims"`
	Library      []reviewObjection `json:"objection_library"`
	NoObjections bool              `json:"no_objections"`
	PrevID       string            `json:"prev_id"`
	NextID       string            `json:"next_id"`
	Position     int               `json:"position"`
	Total        int               `json:"total"`
	Filter       string            `json:"filter"`
}

// reviewState is a set's review list with the current request read in full.
type reviewState struct {
	Items        []reviewItem
	Counts       map[string]int
	NoObjections bool
	Files        map[string][]answerFile
}

// readReviewState reads a set's requests with their files, privilege claims and firm
// answers, and builds the review list.
func (s *Server) readReviewState(ctx context.Context, set setRow) (reviewState, error) {
	st := reviewState{Files: map[string][]answerFile{}}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT q.id, q.client_answer_files,
       EXISTS (SELECT 1 FROM privilege_entries p WHERE p.question_id = q.id),
       COALESCE((SELECT btrim(f.answer_text) <> '' FROM firm_answers f WHERE f.question_id = q.id
                 ORDER BY f.version_number DESC LIMIT 1), false)
  FROM questions q WHERE q.set_id = $1`, set.ID)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	priv := map[string]bool{}
	firm := map[string]bool{}
	for rows.Next() {
		var id string
		var raw []byte
		var p, f bool
		if err := rows.Scan(&id, &raw, &p, &f); err != nil {
			return st, err
		}
		var files []answerFile
		if len(raw) > zero {
			_ = json.Unmarshal(raw, &files)
		}
		st.Files[id], priv[id], firm[id] = files, p, f
	}
	if err := rows.Err(); err != nil {
		return st, err
	}
	for _, q := range set.Questions {
		st.Items = append(st.Items, newReviewItem(q, len(st.Files[q.ID]), priv[q.ID], firm[q.ID]))
	}
	st.Counts = reviewCounts(st.Items)
	st.NoObjections, err = s.noObjections(ctx, set.ID)
	return st, err
}

// noObjections reads the set's no objections switch. The column comes with the set page
// slice; until it is in the schema the switch reads off.
func (s *Server) noObjections(ctx context.Context, setID string) (bool, error) {
	var has bool
	if err := s.c.DB.QueryRowContext(ctx, `
SELECT EXISTS (SELECT 1 FROM information_schema.columns
 WHERE table_schema = current_schema() AND table_name = 'sets' AND column_name = 'no_objections')`).Scan(&has); err != nil || !has {
		return false, err
	}
	var on sql.NullBool
	if err := s.c.DB.QueryRowContext(ctx, `SELECT no_objections FROM sets WHERE id = $1`, setID).Scan(&on); err != nil {
		return false, err
	}
	return on.Valid && on.Bool, nil
}

// readQuestionReview reads one request in full for the review screen.
func (s *Server) readQuestionReview(ctx context.Context, v viewer, set setRow, st reviewState, q questionRow, filter string) (questionReview, error) {
	out := questionReview{Question: q, Files: st.Files[q.ID], NoObjections: st.NoObjections, Filter: filter}
	if out.Files == nil {
		out.Files = []answerFile{}
	}
	for _, it := range st.Items {
		if it.ID == q.ID {
			out.Item = it
		}
	}
	out.PrevID, out.NextID, out.Position, out.Total = neighbors(st.Items, filter, q.ID)
	loc := s.firmNow(ctx, v.Token).Location()

	hist, err := s.readVersions(ctx, `
SELECT version_number, answer_text, saved_by, created_at FROM answer_history WHERE question_id = $1 ORDER BY version_number`, q.ID)
	if err != nil {
		return out, err
	}
	out.History = withDiffs(hist, loc)
	firm, err := s.readVersions(ctx, `
SELECT version_number, answer_text, authored_by, created_at FROM firm_answers WHERE question_id = $1 ORDER BY version_number`, q.ID)
	if err != nil {
		return out, err
	}
	out.FirmVersions = withDiffs(firm, loc)
	if len(out.FirmVersions) > zero {
		out.FirmAnswer = out.FirmVersions[zero].Text
	}

	rows, err := s.c.DB.QueryContext(ctx, `
SELECT id, description, basis, exhibit_number FROM privilege_entries WHERE question_id = $1 ORDER BY created_at, id`, q.ID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	out.Claims = []reviewClaim{}
	for rows.Next() {
		var c reviewClaim
		if err := rows.Scan(&c.ID, &c.Description, &c.Basis, &c.ExhibitNumber); err != nil {
			return out, err
		}
		out.Claims = append(out.Claims, c)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}

	out.Library = []reviewObjection{}
	if !st.NoObjections {
		s.ensureSeed(ctx)
		lib, err := s.loadObjections(ctx)
		if err != nil {
			return out, err
		}
		party := set.PartyRole
		if party == "" {
			if m, err := s.requireMatter(ctx, v.Token, set.MatterID); err == nil {
				party = partyRoleFromPosition(m.ClientPosition)
			}
		}
		for _, o := range lib {
			out.Library = append(out.Library, reviewObjection{Key: o.Key, Label: o.Label, Text: fillObjection(o.Body, party, q.ItemType)})
		}
	}
	return out, nil
}

func (s *Server) readVersions(ctx context.Context, query, qid string) ([]reviewVersion, error) {
	rows, err := s.c.DB.QueryContext(ctx, query, qid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []reviewVersion
	for rows.Next() {
		var rv reviewVersion
		if err := rows.Scan(&rv.Version, &rv.Text, &rv.SavedBy, &rv.SavedAt); err != nil {
			return nil, err
		}
		out = append(out, rv)
	}
	return out, rows.Err()
}

// findQuestion is the set's request with id, if there is one.
func findQuestion(set setRow, id string) (questionRow, bool) {
	for _, q := range set.Questions {
		if q.ID == id {
			return q, true
		}
	}
	return questionRow{}, false
}

// reviewReturn is the review page for one request and filter, as a form's _return.
func reviewReturn(setID, qid, filter string) string {
	p := "/sets/" + setID + "/review"
	var q []string
	if qid != "" {
		q = append(q, "q="+qid)
	}
	if filter != "" && filter != reviewAll {
		q = append(q, "filter="+filter)
	}
	if len(q) > zero {
		p += "?" + strings.Join(q, "&")
	}
	return p
}

// reviewStage says where the set's review stands, and which of the two marks the
// header offers.
func reviewStage(set setRow, loc *time.Location) (stage string, reviewDone, approve bool) {
	day := func(t sql.NullTime) string { return t.Time.In(loc).Format("Jan 2, 2006") }
	switch {
	case set.AttorneyApprovedAt.Valid:
		return "Firm review done " + day(set.FirmReviewDoneAt) + ". Attorney approved " + day(set.AttorneyApprovedAt) + ".", false, false
	case set.FirmReviewDoneAt.Valid:
		return "Firm review done " + day(set.FirmReviewDoneAt) + ". Waiting for attorney approval.", false, true
	case set.SubmittedAt.Valid:
		return "The client submitted " + day(set.SubmittedAt) + ". Review each answer, then mark firm review done.", true, false
	}
	return "The client hasn't submitted yet. You can review answers as they come in; the review marks open once the client submits.", false, false
}

// reviewPageData is what the review page draws.
type reviewPageData struct {
	SetID      string
	Title      string
	SetHref    string
	Flags      []string
	Stage      string
	Filters    []tab
	FilterWord string
	Items      []reviewItem
	Total      int
	Current    *questionReview
	PrevHref   string
	NextHref   string
	PrevNumber string
	NextNumber string
	Return     string
	AllHref    string
	Position   string
}

func (s *Server) reviewPage(w http.ResponseWriter, r *http.Request, v viewer) {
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
	if set.PartyRole == "" {
		set.PartyRole = partyRoleFromPosition(m.ClientPosition)
	}
	flags, err := s.flagsForMatter(ctx, set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	st, err := s.readReviewState(ctx, set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ctxTok := contextToken(r)
	filter := normalizeFilter(r.URL.Query().Get("filter"))
	filterParam := filter
	if filter == reviewAll {
		filterParam = ""
	}
	pageHref := func(qid, f string) string {
		return pageLink(ctxTok, "/sets/"+set.ID+"/review", "q", qid, "filter", f)
	}
	shown := filterItems(st.Items, filter)
	currentID := r.URL.Query().Get("q")
	if _, ok := findQuestion(set, currentID); !ok {
		currentID = ""
		if len(shown) > zero {
			currentID = shown[zero].ID
		}
	}
	d := reviewPageData{SetID: set.ID, Title: set.Title, Flags: flags, Total: len(st.Items),
		SetHref: pageLink(ctxTok, "/sets/"+set.ID), AllHref: pageHref(currentID, ""),
		Return: reviewReturn(set.ID, currentID, filter)}
	for _, rf := range reviewFilters {
		f := rf.Key
		if f == reviewAll {
			f = ""
		}
		d.Filters = append(d.Filters, tab{Label: rf.Label, Href: pageHref(currentID, f), Current: rf.Key == filter, Count: st.Counts[rf.Key]})
		if rf.Key == filter {
			d.FilterWord = rf.Label
		}
	}
	for _, it := range shown {
		it.Href = pageHref(it.ID, filterParam)
		it.Current = it.ID == currentID
		d.Items = append(d.Items, it)
	}
	loc := s.firmNow(ctx, v.Token).Location()
	stage, canReview, canApprove := reviewStage(set, loc)
	d.Stage = stage
	var actions []action
	if canReview {
		actions = append(actions, action{Label: "Mark firm review done", Kind: "primary", API: "sets/" + set.ID + "/review-done", Return: d.Return})
	}
	if canApprove && v.canApproveSet() {
		actions = append(actions, action{Label: "Mark attorney approved", Kind: "primary", API: "sets/" + set.ID + "/attorney-approve", Return: d.Return})
	}
	if q, ok := findQuestion(set, currentID); ok {
		cur, err := s.readQuestionReview(ctx, v, set, st, q, filter)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		d.Current = &cur
		d.Position = positionText(cur, filter, d.FilterWord)
		if cur.PrevID != "" {
			d.PrevHref = pageHref(cur.PrevID, filterParam)
			pq, _ := findQuestion(set, cur.PrevID)
			d.PrevNumber = pq.Number
		}
		if cur.NextID != "" {
			d.NextHref = pageHref(cur.NextID, filterParam)
			nq, _ := findQuestion(set, cur.NextID)
			d.NextNumber = nq.Number
		}
	}
	s.page(w, r, v, "review", pageHead{Title: "Review: " + set.Title, Subtitle: matterLine(m), Nav: "sets", Actions: actions}, &m, d)
}

// The JSON side. Every action on the screen already had an endpoint in build 1
// (updateQuestionReview, saveFirmAnswer, addPrivilegeClaim, deletePrivilegeClaim,
// getAnswerHistory, markReviewDone, attorneyApproveSet). These add the review list,
// one request's full review, the word diff, and POST forms of the PATCH, PUT and DELETE
// actions, because a page form can only post.

func (s *Server) reviewQueueAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	st, err := s.readReviewState(ctx, set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	flags, err := s.flagsForMatter(ctx, set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	filter := normalizeFilter(r.URL.Query().Get("filter"))
	items := filterItems(st.Items, filter)
	stage, canReview, canApprove := reviewStage(set, s.firmNow(ctx, v.Token).Location())
	out := map[string]any{"set_id": set.ID, "status": set.Status, "filter": filter, "counts": st.Counts, "data": items,
		"flags": flags, "no_objections": st.NoObjections, "stage": stage,
		"can_mark_review_done": canReview, "can_mark_attorney_approved": canApprove && v.canApproveSet()}
	if flags == nil {
		out["flags"] = []string{}
	}
	if set.FirmReviewDoneAt.Valid {
		out["firm_review_done_at"] = set.FirmReviewDoneAt.Time
	}
	if set.AttorneyApprovedAt.Valid {
		out["attorney_approved_at"] = set.AttorneyApprovedAt.Time
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) questionReviewAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, q, err := s.requireQuestion(ctx, v.Token, r.PathValue("id"), r.PathValue("qid"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	st, err := s.readReviewState(ctx, set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.readQuestionReview(ctx, v, set, st, q, normalizeFilter(r.URL.Query().Get("filter")))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// answerDiffAPI is the word diff between two versions of a request's client answer
// (of=client, the default) or firm answer (of=firm). from and to are version numbers;
// to defaults to the newest and from to the one before it.
func (s *Server) answerDiffAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	_, q, err := s.requireQuestion(ctx, v.Token, r.PathValue("id"), r.PathValue("qid"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	query := `SELECT version_number, answer_text, saved_by, created_at FROM answer_history WHERE question_id = $1 ORDER BY version_number`
	of := r.URL.Query().Get("of")
	switch of {
	case "", "client":
		of = "client"
	case "firm":
		query = `SELECT version_number, answer_text, authored_by, created_at FROM firm_answers WHERE question_id = $1 ORDER BY version_number`
	default:
		s.fail(w, r, unprocessable("of must be client or firm", nil))
		return
	}
	vs, err := s.readVersions(ctx, query, q.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(vs) == zero {
		s.fail(w, r, unprocessable("this request has no saved versions to compare", nil))
		return
	}
	version := func(name string, def int) (int, error) {
		raw := r.URL.Query().Get(name)
		if raw == "" {
			return def, nil
		}
		n, err := strconv.Atoi(raw)
		if err != nil {
			return zero, unprocessable(name+" must be a version number", nil)
		}
		return n, nil
	}
	to, err := version("to", vs[len(vs)-one].Version)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	from, err := version("from", to-one)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	text := func(n int) (string, bool) {
		if n == zero {
			return "", true
		}
		for _, rv := range vs {
			if rv.Version == n {
				return rv.Text, true
			}
		}
		return "", false
	}
	before, okFrom := text(from)
	after, okTo := text(to)
	if !okFrom || !okTo {
		s.fail(w, r, unprocessable("no such version", map[string]any{"from": from, "to": to}))
		return
	}
	ops := wordDiff(before, after)
	added, removed := diffCounts(ops)
	if ops == nil {
		ops = []diffOp{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"of": of, "from": from, "to": to, "diff": ops, "words_added": added, "words_removed": removed})
}

// reviewQuestionInput is the body saveQuestionReview reads: updateQuestionReview's
// fields, plus library_key with add_objection to add a library objection to the end of
// the objection text instead of replacing it.
type reviewQuestionInput struct {
	Notes         *string `json:"notes"`
	ComeBack      *bool   `json:"come_back"`
	ObjectionText *string `json:"objection_text"`
	ObjectionKey  *string `json:"objection_key"`
	LibraryKey    string  `json:"library_key"`
	AddObjection  bool    `json:"add_objection"`
}

// readReviewInput reads the body as JSON, or as a form where a field that was sent
// counts and one that wasn't is left alone.
func readReviewInput(r *http.Request) (reviewQuestionInput, error) {
	var in reviewQuestionInput
	if err := bind(r, &in); err != nil {
		return in, err
	}
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct == "application/json" {
		return in, nil
	}
	str := func(name string) *string {
		if vals, ok := r.Form[name]; ok {
			v := vals[len(vals)-one]
			return &v
		}
		return nil
	}
	in.Notes, in.ObjectionText, in.ObjectionKey = str("notes"), str("objection_text"), str("objection_key")
	if cb := str("come_back"); cb != nil {
		b := *cb == "true" || *cb == "on" || *cb == "1"
		in.ComeBack = &b
	}
	return in, nil
}

func (s *Server) saveQuestionReview(w http.ResponseWriter, r *http.Request, v viewer) {
	in, err := readReviewInput(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	set, q, err := s.requireQuestion(ctx, v.Token, r.PathValue("id"), r.PathValue("qid"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if in.AddObjection {
		if off, err := s.noObjections(ctx, set.ID); err != nil || off {
			if err == nil {
				err = conflict("this set is marked no objections")
			}
			s.fail(w, r, err)
			return
		}
		if strings.TrimSpace(in.LibraryKey) == "" {
			s.fail(w, r, unprocessable("choose an objection from the library", nil))
			return
		}
		body, err := s.objectionBody(ctx, v, set, q, in.LibraryKey)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		base := q.ObjectionText
		if in.ObjectionText != nil {
			base = *in.ObjectionText
		}
		joined := appendObjection(base, body)
		in.ObjectionText = &joined
	}
	if err := s.applyReview(ctx, v, set, q, patchReviewInput{Notes: in.Notes, ComeBack: in.ComeBack,
		ObjectionText: in.ObjectionText, ObjectionKey: in.ObjectionKey}); err != nil {
		s.fail(w, r, err)
		return
	}
	var notes, objection string
	var comeBack bool
	if err := s.c.DB.QueryRowContext(ctx, `SELECT review_notes, come_back, objection_text FROM questions WHERE id = $1`, q.ID).Scan(&notes, &comeBack, &objection); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"ok": true, "notes": notes, "come_back": comeBack, "objection_text": objection,
		"saved_at": s.now().Format(time.RFC3339)})
}

// appendObjection adds a library objection after the text already in the box, a blank
// line between them; the same objection twice is added once.
func appendObjection(current, add string) string {
	cur := strings.TrimRight(current, " \t\r\n")
	if strings.TrimSpace(cur) == "" {
		return add
	}
	if strings.Contains(cur, strings.TrimSpace(add)) {
		return cur
	}
	return cur + "\n\n" + add
}

// postFirmAnswerInput is the body postFirmAnswer reads.
type postFirmAnswerInput struct {
	Answer string `json:"answer"`
}

// postFirmAnswer saves a new firm answer version from a form or JSON. A save that
// matches the newest version writes nothing, so leaving the page or stepping to the next
// request never stacks copies of the same answer.
func (s *Server) postFirmAnswer(w http.ResponseWriter, r *http.Request, v viewer) {
	var in postFirmAnswerInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	_, q, err := s.requireQuestion(ctx, v.Token, r.PathValue("id"), r.PathValue("qid"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer tx.Rollback()
	// Lock the question so two saves can't take the same version number.
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM questions WHERE id = $1 FOR UPDATE`, q.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	var latest sql.NullString
	var version int
	if err := tx.QueryRowContext(ctx, `
SELECT (SELECT answer_text FROM firm_answers WHERE question_id = $1 ORDER BY version_number DESC LIMIT 1),
       COALESCE(MAX(version_number), 0) FROM firm_answers WHERE question_id = $1`, q.ID).Scan(&latest, &version); err != nil {
		s.fail(w, r, err)
		return
	}
	changed := !latest.Valid || latest.String != in.Answer
	if !latest.Valid && strings.TrimSpace(in.Answer) == "" {
		changed = false
	}
	if changed {
		version++
		if _, err := tx.ExecContext(ctx, `
INSERT INTO firm_answers (id, question_id, version_number, answer_text, authored_by, created_at) VALUES ($1, $2, $3, $4, $5, $6)`,
			s.id(), q.ID, version, in.Answer, v.UserID, s.now()); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"ok": true, "changed": changed, "version_number": version})
}

// positionText says where the current request sits: "Request 4 of 40", "2 of 5 in
// Needs attention", or that it is outside the filter.
func positionText(cur questionReview, filter, filterWord string) string {
	switch {
	case cur.Position == zero:
		return "Not in " + filterWord + " now"
	case filter == reviewAll:
		return "Request " + strconv.Itoa(cur.Position) + " of " + strconv.Itoa(cur.Total)
	}
	return strconv.Itoa(cur.Position) + " of " + strconv.Itoa(cur.Total) + " in " + filterWord
}
