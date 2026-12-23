package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// Client pages in the client portal (slice D owns this file). A client on a phone
// answers each request, marks one as not applying with a reason, sends documents, asks
// the attorney a question, sees what's left, and sends the answers with a receipt to
// print.

// Plain words for each kind of request, one and many.
var portalTypeWords = map[string]struct{ One, Many string }{
	"interrogatory":          {"Question to answer", "Questions to answer"},
	"request_for_production": {"Documents to send", "Documents to send"},
	"request_for_admission":  {"Statement to agree or disagree with", "Statements to agree or disagree with"},
}

var portalTypeOrder = []string{"interrogatory", "request_for_production", "request_for_admission"}

func portalTypeWord(t string, many bool) string {
	w, ok := portalTypeWords[t]
	switch {
	case !ok:
		return "Question"
	case many:
		return w.Many
	}
	return w.One
}

// portalTime is a stored time as the client pages show it: ISO for <time datetime> (the
// page script shows it in the phone's time), and text in the firm's time zone.
type portalTime struct {
	ISO   string
	Text  string // Dec 19, 2026 at 3:04 PM
	Clock string // 3:04 PM
}

// Set reports whether there is a time.
func (t portalTime) Set() bool { return t.ISO != "" }

func portalStamp(t time.Time, loc *time.Location) portalTime {
	if t.IsZero() {
		return portalTime{}
	}
	if loc == nil {
		loc = time.UTC
	}
	l := t.In(loc)
	return portalTime{ISO: t.UTC().Format(time.RFC3339), Text: l.Format("Jan 2, 2006 at 3:04 PM"), Clock: l.Format("3:04 PM")}
}

// portalUpload is one document a client sent for a request, with when it came in.
type portalUpload struct {
	FileID     string `json:"file_id"`
	Name       string `json:"name"`
	UploadedAt string `json:"uploaded_at"`
	Supplement bool   `json:"supplement"`
	at         time.Time
}

// portalQuestionFields are the client side's additions to a request in getClientSet.
type portalQuestionFields struct {
	NotApplicable       bool           `json:"not_applicable"`
	NotApplicableReason string         `json:"not_applicable_reason"`
	Objected            bool           `json:"objected"`
	ObjectedReason      string         `json:"objected_reason,omitempty"`
	Uploads             []portalUpload `json:"uploads"`
	SavedAt             string         `json:"saved_at,omitempty"`
	Asks                []clientAsk    `json:"asks"`
}

// portalExtras is what the client side keeps beside build 1's question rows.
type portalExtras struct {
	na           map[string]string
	saved        map[string]time.Time
	uploads      map[string][]portalUpload
	asks         map[string][]clientAsk
	supplements  []supplementRow
	noObjections bool
}

func (e portalExtras) fields(q questionRow) portalQuestionFields {
	reason, na := e.na[q.ID]
	f := portalQuestionFields{NotApplicable: na, NotApplicableReason: reason, Objected: portalObjected(q, e.noObjections),
		Uploads: e.uploads[q.ID], Asks: e.asks[q.ID]}
	if f.Objected {
		f.ObjectedReason = objectionReason(q.ObjectionText)
	}
	if f.Uploads == nil {
		f.Uploads = []portalUpload{}
	}
	if f.Asks == nil {
		f.Asks = []clientAsk{}
	}
	if t, ok := e.saved[q.ID]; ok {
		f.SavedAt = t.UTC().Format(time.RFC3339)
	}
	return f
}

// loadPortalExtras reads Not applicable reasons, last save times, documents, supplements
// and questions to the attorney for every request in a set.
func (s *Server) loadPortalExtras(ctx context.Context, v viewer, set setRow) (portalExtras, error) {
	e := portalExtras{na: map[string]string{}, saved: map[string]time.Time{}, uploads: map[string][]portalUpload{}, asks: map[string][]clientAsk{}}
	noObjections, err := s.noObjections(ctx, set.ID)
	if err != nil {
		return e, err
	}
	e.noObjections = noObjections
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT q.id, q.not_applicable_reason, q.client_answer_files, (SELECT MAX(h.created_at) FROM answer_history h WHERE h.question_id = q.id)
  FROM questions q WHERE q.set_id = $1 ORDER BY q.sort_order`, set.ID)
	if err != nil {
		return e, err
	}
	var order []string
	onAnswer := map[string][]answerFile{}
	for rows.Next() {
		var id string
		var reason sql.NullString
		var files []byte
		var saved sql.NullTime
		if err := rows.Scan(&id, &reason, &files, &saved); err != nil {
			rows.Close()
			return e, err
		}
		if reason.Valid {
			e.na[id] = reason.String
		}
		if saved.Valid {
			e.saved[id] = saved.Time
		}
		var list []answerFile
		_ = json.Unmarshal(files, &list)
		onAnswer[id] = list
		order = append(order, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return e, err
	}
	rows, err = s.c.DB.QueryContext(ctx, `
SELECT u.file_id, u.question_id, u.name, u.supplement AND EXISTS (
  SELECT 1 FROM supplements s WHERE s.set_id = u.set_id AND s.question_id = u.question_id
    AND s.answer_files @> jsonb_build_array(jsonb_build_object('file_id', u.file_id))
), u.uploaded_at
FROM client_uploads u WHERE u.set_id = $1 ORDER BY u.uploaded_at, u.file_id`, set.ID)
	if err != nil {
		return e, err
	}
	type questionFile struct{ questionID, fileID string }
	listed := map[questionFile]bool{}
	for rows.Next() {
		var u portalUpload
		var qid string
		if err := rows.Scan(&u.FileID, &qid, &u.Name, &u.Supplement, &u.at); err != nil {
			rows.Close()
			return e, err
		}
		kept := u.Supplement
		for _, f := range onAnswer[qid] {
			if f.FileID == u.FileID {
				kept = true
				if u.Name == "" {
					u.Name = f.Name
				}
			}
		}
		if !kept {
			continue
		}
		listed[questionFile{qid, u.FileID}] = true
		u.UploadedAt = u.at.UTC().Format(time.RFC3339)
		e.uploads[qid] = append(e.uploads[qid], u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return e, err
	}
	// A file put on an answer before uploads were listed shows without a time.
	for _, qid := range order {
		for _, f := range onAnswer[qid] {
			key := questionFile{qid, f.FileID}
			if listed[key] {
				continue
			}
			listed[key] = true
			e.uploads[qid] = append(e.uploads[qid], portalUpload{FileID: f.FileID, Name: f.Name})
		}
	}
	e.supplements, err = s.loadSupplements(ctx, set.ID, false)
	if err != nil {
		return e, err
	}
	// A supplement can attach an existing matter file without a separate upload.
	for _, sp := range e.supplements {
		at, _ := time.Parse(time.RFC3339, sp.CreatedAt)
		for _, f := range sp.Files {
			key := questionFile{sp.QuestionID, f.FileID}
			if listed[key] {
				continue
			}
			listed[key] = true
			e.uploads[sp.QuestionID] = append(e.uploads[sp.QuestionID], portalUpload{
				FileID: f.FileID, Name: f.Name, Supplement: true, UploadedAt: sp.CreatedAt, at: at,
			})
		}
	}
	asks, err := s.loadAsks(ctx, askFilter{SetID: set.ID, All: true})
	if err != nil {
		return e, err
	}
	for _, a := range forClient(v, asks) {
		e.asks[a.QuestionID] = append(e.asks[a.QuestionID], a)
	}
	return e, nil
}

// Page views.

type portalFileView struct {
	Name       string
	At         portalTime
	Supplement bool
}

type portalAskView struct {
	Text    string
	Asked   portalTime
	Reply   string
	Replied portalTime
}

type portalSupplementView struct {
	Text string
	At   portalTime
}

// portalRequestView is one request card on the client's page and receipt.
type portalRequestView struct {
	Q              questionRow
	Anchor         string
	Title          string
	TypeWord       string
	Status, Word   string
	NA             bool
	NAReason       string
	Objected       bool
	ObjectionPlain string
	Locked         bool
	CanAnswer      bool
	CanUpload      bool
	Supplement     bool
	Files          []portalFileView
	Asks           []portalAskView
	Supplements    []portalSupplementView
	Saved          portalTime
	CheckTone      string
	CheckMessage   string
	CheckMissing   string
	Prev, Next     string
	Return         string
	UploadURL      string
	SupplementURL  string
}

// portalView is the client page for one set.
type portalView struct {
	ID            string
	Title         string
	Submitted     bool
	SubmittedAt   portalTime
	CanSupplement bool
	Status, Word  string
	Due           deadline
	Strip         strip
	Types         []progressBar
	Todo          []chip
	Instructions  string
	Requests      []portalRequestView
	SetsHref      string
	ReceiptHref   string
	PageHref      string
}

// buildPortalView reads a shared set into the client's page: each request with its
// answer, Not applicable reason, files, questions to the attorney and answer check,
// and the overview counts by type with what's left.
func (s *Server) buildPortalView(ctx context.Context, v viewer, ctxTok string, set setRow) (portalView, error) {
	e, err := s.loadPortalExtras(ctx, v, set)
	if err != nil {
		return portalView{}, err
	}
	now := s.firmNow(ctx, v.Token)
	loc := now.Location()
	pv := portalView{ID: set.ID, Title: set.Title, Submitted: set.SubmittedAt.Valid, CanSupplement: canSupplement(set),
		Instructions: set.Instructions,
		PageHref:     pageLink(ctxTok, "/client/sets/"+set.ID),
		ReceiptHref:  pageLink(ctxTok, "/client/sets/"+set.ID+"/receipt"),
		SetsHref:     pageLink(ctxTok, "/client/sets")}
	if set.SubmittedAt.Valid {
		pv.SubmittedAt = portalStamp(set.SubmittedAt.Time, loc)
	}
	due, err := s.clientDueDate(ctx, set.ID)
	if err != nil {
		return portalView{}, err
	}
	if due == "" && set.ResponseDeadline.Valid {
		due = set.ResponseDeadline.Time.Format(time.DateOnly)
	}
	pv.Due = newDeadline(due, now)
	if pv.Submitted {
		pv.Due.Overdue = false
	}
	qs := make([]questionRow, len(set.Questions))
	for i, q := range set.Questions {
		q.ComeBack = false // staff marks stay off the client's page
		qs[i] = q
	}
	type count struct{ done, total int }
	byType := map[string]*count{}
	var cells []stripCell
	for i, q := range qs {
		f := e.fields(q)
		rv := portalRequestView{Q: q, Anchor: questionAnchor(q.Number), TypeWord: portalTypeWord(q.ItemType, false),
			NA: f.NotApplicable, NAReason: f.NotApplicableReason, Objected: f.Objected, ObjectionPlain: f.ObjectedReason,
			Locked: q.AnswerState == "locked", Supplement: pv.CanSupplement}
		rv.Title = q.PlainText
		if rv.Title == "" {
			rv.Title = "Question " + q.Number
		}
		rv.Status = questionStatus(q)
		rv.Word = statusWord(rv.Status)
		if rv.Objected {
			rv.Status, rv.Word = stDone, "Your lawyer's office has this one"
		}
		rv.CanAnswer = !rv.Locked && !rv.Objected
		rv.CanUpload = !rv.Objected && (!rv.Locked || pv.CanSupplement)
		rv.UploadURL = apiLink(ctxTok, "/sets/"+set.ID+"/questions/"+q.ID+"/files", rv.Locked)
		rv.SupplementURL = apiLink(ctxTok, "/sets/"+set.ID+"/supplements", false)
		rv.Return = "/client/sets/" + set.ID + "#" + rv.Anchor
		if t, ok := e.saved[q.ID]; ok {
			rv.Saved = portalStamp(t, loc)
		}
		for _, u := range f.Uploads {
			rv.Files = append(rv.Files, portalFileView{Name: u.Name, At: portalStamp(u.at, loc), Supplement: u.Supplement})
		}
		for _, a := range f.Asks {
			av := portalAskView{Text: a.Text, Asked: portalStamp(a.created, loc)}
			if a.Reply != nil {
				av.Reply = *a.Reply
				av.Replied = portalStamp(a.replied, loc)
			}
			rv.Asks = append(rv.Asks, av)
		}
		for _, sp := range e.supplements {
			if sp.QuestionID == q.ID && sp.Text != "" {
				at, _ := time.Parse(time.RFC3339, sp.CreatedAt)
				rv.Supplements = append(rv.Supplements, portalSupplementView{Text: sp.Text, At: portalStamp(at, loc)})
			}
		}
		rv.CheckTone, rv.CheckMessage, rv.CheckMissing = portalCheck(q, rv.NA)
		if i > zero {
			rv.Prev = "#" + questionAnchor(qs[i-one].Number)
		}
		if i+one < len(qs) {
			rv.Next = "#" + questionAnchor(qs[i+one].Number)
		} else if !pv.Submitted {
			rv.Next = "#portal-send"
		}
		c := byType[q.ItemType]
		if c == nil {
			c = &count{}
			byType[q.ItemType] = c
		}
		c.total++
		if rv.Status == stDone {
			c.done++
		}
		cell := stripCell{Number: q.Number, Status: rv.Status, Href: "#" + rv.Anchor}
		if pv.Due.Overdue && cell.Status != stDone {
			cell.Status = stOverdue
		}
		cells = append(cells, cell)
		if rv.Status != stDone {
			pv.Todo = append(pv.Todo, chip{Label: "Question " + q.Number, Href: "#" + rv.Anchor, Status: cell.Status})
		}
		pv.Requests = append(pv.Requests, rv)
	}
	pv.Strip = newStrip("Your answers", cells, true).Called("Question")
	for i, rv := range pv.Requests {
		if rv.Objected {
			pv.Strip.Cells[i].Label = "Question " + rv.Q.Number + ": your lawyer's office has this one"
		}
	}
	for _, t := range portalTypeOrder {
		if c := byType[t]; c != nil {
			pv.Types = append(pv.Types, progressBar{Value: c.done, Max: c.total, Label: portalTypeWord(t, true)})
		}
	}
	switch {
	case pv.Submitted:
		pv.Status, pv.Word = stDone, "Sent to your lawyer's office"
	case pv.Due.Overdue:
		pv.Status, pv.Word = stOverdue, statusWords[stOverdue]
	case pv.Strip.Total > zero && pv.Strip.Done == pv.Strip.Total:
		pv.Status, pv.Word = stAttention, "Ready to send"
	case pv.Strip.Done > zero || len(e.saved) > zero:
		pv.Status, pv.Word = stProgress, statusWords[stProgress]
	default:
		pv.Status, pv.Word = stNone, statusWords[stNone]
	}
	return pv, nil
}

// apiLink is a module API address with the context token, for the page script's
// uploads and supplements (a multipart post carries the context in the address).
func apiLink(ctxTok, p string, supplement bool) string {
	if supplement {
		return pageLink(ctxTok, "/api"+p, "supplement", "1")
	}
	return pageLink(ctxTok, "/api"+p)
}

// portalCheck is the answer check for a client in plain words: the tone, the message
// and what's missing.
func portalCheck(q questionRow, na bool) (tone, message, missing string) {
	switch {
	case na:
		return stDone, "You said this one does not apply to you.", ""
	case q.ValidationStatus == "pass":
		return stDone, q.ValidationMessage, ""
	case q.ValidationStatus == "needs_attention", q.ValidationStatus == "fail":
		return stAttention, q.ValidationMessage, q.ValidationMissing
	case q.ValidationStatus == "unchecked":
		return "info", "We could not check this answer just now. Your lawyer's office will look at it.", ""
	}
	return "", "", ""
}

// clientPage is one set in the client portal.
func (s *Server) clientPage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireClientSet(ctx, v, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pv, err := s.buildPortalView(ctx, v, contextToken(r), set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, v, "client", pageHead{Title: set.Title}, nil, pv)
}

// clientReceipt is the printable receipt after the client sends the answers: every
// request, the answer or the reason it does not apply, the files with times, and when
// the answers were sent.
func (s *Server) clientReceipt(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireClientSet(ctx, v, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pv, err := s.buildPortalView(ctx, v, contextToken(r), set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, v, "portal-receipt", pageHead{Title: "Your answers: " + set.Title}, nil, pv)
}

// receiptItem is one request on the receipt as JSON.
type receiptItem struct {
	QuestionID          string         `json:"question_id"`
	Number              string         `json:"number"`
	PlainText           string         `json:"plain_text"`
	ExactText           string         `json:"exact_text"`
	Answer              string         `json:"answer"`
	NotApplicable       bool           `json:"not_applicable"`
	NotApplicableReason string         `json:"not_applicable_reason"`
	Objected            bool           `json:"objected"`
	Files               []portalUpload `json:"files"`
}

// receiptAPI is the receipt as JSON.
func (s *Server) receiptAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireClientSet(ctx, v, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	e, err := s.loadPortalExtras(ctx, v, set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items := make([]receiptItem, zero, len(set.Questions))
	for _, q := range set.Questions {
		f := e.fields(q)
		items = append(items, receiptItem{QuestionID: q.ID, Number: q.Number, PlainText: q.PlainText, ExactText: q.ExactText,
			Answer: q.ClientAnswer, NotApplicable: f.NotApplicable, NotApplicableReason: f.NotApplicableReason,
			Objected: f.Objected, Files: f.Uploads})
	}
	out := map[string]any{"id": set.ID, "title": set.Title, "submitted": set.SubmittedAt.Valid, "submitted_at": nil, "requests": items}
	if set.SubmittedAt.Valid {
		out["submitted_at"] = set.SubmittedAt.Time.UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, out)
}

// The client's list of sets.

// portalSetRow is one shared set on the client's list.
type portalSetRow struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	MatterID string   `json:"matter_id"`
	Status   string   `json:"status"`
	Word     string   `json:"status_word"`
	Due      string   `json:"due_date"`
	Overdue  bool     `json:"overdue"`
	Done     int      `json:"done"`
	Total    int      `json:"total"`
	Left     int      `json:"left"`
	Sent     bool     `json:"submitted"`
	Href     string   `json:"-"`
	Deadline deadline `json:"-"`
	Strip    strip    `json:"-"`
}

// clientSets lists the sets shared with the client: on a matter_id asked for, the
// matter in the context, or every matter the client can see.
func (s *Server) clientSets(ctx context.Context, v viewer, ctxTok, matterID string) ([]portalSetRow, error) {
	var ids []string
	switch {
	case matterID != "":
		if _, err := s.requireMatter(ctx, v.Token, matterID); err != nil {
			return nil, err
		}
		ids = []string{matterID}
	case v.MatterID != "":
		ids = []string{v.MatterID}
	default:
		ms, err := s.visibleMatters(ctx, v.Token)
		if err != nil {
			return nil, err
		}
		for id := range ms {
			ids = append(ids, id)
		}
	}
	out := []portalSetRow{}
	if len(ids) == zero {
		return out, nil
	}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT id FROM sets WHERE matter_id = ANY($1::text[]) AND direction = 'requests_received' AND shared_at IS NOT NULL
 ORDER BY response_deadline NULLS LAST, created_at`, textArrayValue(ids))
	if err != nil {
		return nil, err
	}
	var setIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		setIDs = append(setIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range setIDs {
		set, err := s.requireClientSet(ctx, v, id)
		if err != nil {
			continue
		}
		pv, err := s.buildPortalView(ctx, v, ctxTok, set)
		if err != nil {
			return nil, err
		}
		st := pv.Strip
		st.Cells = append([]stripCell(nil), st.Cells...)
		for i := range st.Cells {
			st.Cells[i].Href = pv.PageHref + st.Cells[i].Href
		}
		out = append(out, portalSetRow{ID: set.ID, Title: set.Title, MatterID: set.MatterID, Status: pv.Status, Word: pv.Word,
			Due: pv.Due.Date, Overdue: pv.Due.Overdue, Done: pv.Strip.Done, Total: pv.Strip.Total, Left: pv.Strip.Total - pv.Strip.Done,
			Sent: pv.Submitted, Href: pv.PageHref, Deadline: pv.Due, Strip: st})
	}
	return out, nil
}

func (s *Server) clientSetsPage(w http.ResponseWriter, r *http.Request, v viewer) {
	list, err := s.clientSets(r.Context(), v, contextToken(r), r.URL.Query().Get("matter_id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, v, "portal-sets", pageHead{Title: "Your discovery questions"}, nil, map[string]any{"Sets": list})
}

func (s *Server) clientSetsAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	list, err := s.clientSets(r.Context(), v, contextToken(r), r.URL.Query().Get("matter_id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": list})
}

// portalFirstLine is a text's first line, cut to a short preview.
func portalFirstLine(s string) string {
	s = strings.TrimSpace(strings.Split(strings.TrimSpace(s), "\n")[zero])
	if len(s) > plainTextMax {
		s = s[:plainTextEllipsis] + "..."
	}
	return s
}
