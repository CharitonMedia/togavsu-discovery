package discovery

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Slice D (portal): Ask your attorney. A client asks about one request; the question
// lands in the firm's inbox (/questions) grouped by matter and set and notifies the
// set's notify list; staff reply (the client sees the reply on the request) and mark it
// done, which takes it out of the open list.

// clientAsk is one question from a client about a request.
type clientAsk struct {
	ID           string  `json:"id"`
	SetID        string  `json:"set_id"`
	SetTitle     string  `json:"set_title"`
	QuestionID   string  `json:"question_id"`
	Number       string  `json:"number"`
	QuestionText string  `json:"question_text"`
	MatterID     string  `json:"matter_id"`
	Text         string  `json:"client_text"`
	CreatedAt    string  `json:"created_at"`
	Reply        *string `json:"reply_text"`
	RepliedBy    *string `json:"replied_by,omitempty"`
	RepliedAt    *string `json:"replied_at"`
	DoneBy       *string `json:"done_by,omitempty"`
	DoneAt       *string `json:"done_at"`

	created, replied, done time.Time
}

// askFilter picks questions: one id, one set, or some matters; open only unless All or
// Done.
type askFilter struct {
	ID        string
	SetID     string
	MatterIDs []string
	All       bool
	Done      bool
}

func (s *Server) loadAsks(ctx context.Context, f askFilter) ([]clientAsk, error) {
	var where []string
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	switch {
	case f.ID != "":
		add("a.id = ?", f.ID)
	case f.SetID != "":
		add("a.set_id = ?", f.SetID)
	default:
		add("a.matter_id = ANY(?::text[])", textArrayValue(f.MatterIDs))
	}
	switch {
	case f.Done:
		where = append(where, "a.done_at IS NOT NULL")
	case !f.All && f.ID == "":
		where = append(where, "a.done_at IS NULL")
	}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT a.id, a.set_id, s.title, a.question_id, q.number, CASE WHEN q.plain_text <> '' THEN q.plain_text ELSE q.exact_text END,
       a.matter_id, a.client_text, a.created_at, a.reply_text, a.replied_by, a.replied_at, a.done_by, a.done_at
  FROM client_questions a JOIN questions q ON q.id = a.question_id JOIN sets s ON s.id = a.set_id
 WHERE `+strings.Join(where, " AND ")+`
 ORDER BY a.matter_id, s.created_at, s.id, q.sort_order, a.created_at, a.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []clientAsk{}
	for rows.Next() {
		var a clientAsk
		var reply, repliedBy, doneBy sql.NullString
		var replied, done sql.NullTime
		if err := rows.Scan(&a.ID, &a.SetID, &a.SetTitle, &a.QuestionID, &a.Number, &a.QuestionText, &a.MatterID, &a.Text, &a.created,
			&reply, &repliedBy, &replied, &doneBy, &done); err != nil {
			return nil, err
		}
		a.QuestionText = portalFirstLine(a.QuestionText)
		a.CreatedAt = a.created.UTC().Format(time.RFC3339)
		if reply.Valid {
			a.Reply = &reply.String
		}
		if repliedBy.Valid {
			a.RepliedBy = &repliedBy.String
		}
		if replied.Valid {
			a.replied = replied.Time
			at := replied.Time.UTC().Format(time.RFC3339)
			a.RepliedAt = &at
		}
		if doneBy.Valid {
			a.DoneBy = &doneBy.String
		}
		if done.Valid {
			a.done = done.Time
			at := done.Time.UTC().Format(time.RFC3339)
			a.DoneAt = &at
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// forClient leaves out who at the firm replied or closed a question.
func forClient(v viewer, asks []clientAsk) []clientAsk {
	if v.firm() {
		return asks
	}
	for i := range asks {
		asks[i].RepliedBy, asks[i].DoneBy = nil, nil
	}
	return asks
}

// askInput is the body askAttorney reads.
type askInput struct {
	Text string `json:"text"`
}

// askAttorney records a client's question about one request and notifies the set's
// notify list.
func (s *Server) askAttorney(w http.ResponseWriter, r *http.Request, v viewer) {
	var in askInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	set, q, err := s.requireQuestion(ctx, v.Token, r.PathValue("id"), r.PathValue("qid"))
	if err == nil {
		err = clientMay(v, set)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		s.fail(w, r, unprocessable("Write your question first.", map[string]any{"field": "text"}))
		return
	}
	id := s.id()
	if _, err := s.c.DB.ExecContext(ctx, `
INSERT INTO client_questions (id, set_id, question_id, matter_id, client_text, asked_by, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, set.ID, q.ID, set.MatterID, text, v.UserID, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.notifySet(ctx, set.MatterID, set.ID, ".client_question", "A client asked a question about discovery"); err != nil {
		s.logf("discovery: notify client question: %v", err)
	}
	asks, err := s.loadAsks(ctx, askFilter{ID: id})
	if err != nil || len(asks) != one {
		s.fail(w, r, notFound())
		return
	}
	s.done(w, r, http.StatusCreated, forClient(v, asks)[zero])
}

// listSetAsks is every question asked about a set, with replies.
func (s *Server) listSetAsks(w http.ResponseWriter, r *http.Request, v viewer) {
	set, err := s.requireClientSet(r.Context(), v, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	asks, err := s.loadAsks(r.Context(), askFilter{SetID: set.ID, All: true})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": forClient(v, asks)})
}

// inboxAsks is the firm's questions: one matter when matter_id is given (when the
// viewer may see it), else every matter the viewer can see. status is open (the default),
// done or all.
func (s *Server) inboxAsks(ctx context.Context, v viewer, matterID, status string) ([]clientAsk, map[string]coreMatter, error) {
	matters := map[string]coreMatter{}
	if matterID != "" {
		m, err := s.requireMatter(ctx, v.Token, matterID)
		if err != nil {
			return nil, nil, err
		}
		matters[m.ID] = m
	} else {
		ms, err := s.visibleMatters(ctx, v.Token)
		if err != nil {
			return nil, nil, err
		}
		matters = ms
	}
	ids := make([]string, zero, len(matters))
	for id := range matters {
		ids = append(ids, id)
	}
	f := askFilter{MatterIDs: ids}
	switch status {
	case "done":
		f.Done = true
	case "all":
		f.All = true
	}
	asks, err := s.loadAsks(ctx, f)
	return asks, matters, err
}

func (s *Server) listClientQuestions(w http.ResponseWriter, r *http.Request, v viewer) {
	q := r.URL.Query()
	asks, _, err := s.inboxAsks(r.Context(), v, q.Get("matter_id"), q.Get("status"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": asks})
}

// requireAsk loads one question and confirms the viewer can see its matter.
func (s *Server) requireAsk(ctx context.Context, v viewer, id string) (clientAsk, error) {
	asks, err := s.loadAsks(ctx, askFilter{ID: id})
	if err != nil {
		return clientAsk{}, err
	}
	if len(asks) != one {
		return clientAsk{}, notFound()
	}
	if _, err := s.requireMatter(ctx, v.Token, asks[zero].MatterID); err != nil {
		return clientAsk{}, err
	}
	return asks[zero], nil
}

// replyInput is the body replyClientQuestion reads.
type replyInput struct {
	Reply string `json:"reply"`
}

// replyClientQuestion saves the firm's reply; the client sees it on the request.
func (s *Server) replyClientQuestion(w http.ResponseWriter, r *http.Request, v viewer) {
	var in replyInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	a, err := s.requireAsk(ctx, v, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply := strings.TrimSpace(in.Reply)
	if reply == "" {
		s.fail(w, r, unprocessable("Write the reply first.", map[string]any{"field": "reply"}))
		return
	}
	if _, err := s.c.DB.ExecContext(ctx, `
UPDATE client_questions SET reply_text = $2, replied_by = $3, replied_at = $4 WHERE id = $1`, a.ID, reply, v.UserID, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.requireAsk(ctx, v, a.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, out)
}

// markClientQuestionDone takes a question out of the open list.
func (s *Server) markClientQuestionDone(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	a, err := s.requireAsk(ctx, v, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.c.DB.ExecContext(ctx, `
UPDATE client_questions SET done_by = COALESCE(done_by, $2), done_at = COALESCE(done_at, $3) WHERE id = $1`, a.ID, v.UserID, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.requireAsk(ctx, v, a.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, out)
}

// The firm's inbox page.

type inboxItem struct {
	clientAsk
	Asked, Replied, Closed portalTime
	ReplyText              string
	Request                string
}

type inboxSet struct {
	ID, Title, Href string
	Items           []inboxItem
}

type inboxMatter struct {
	ID, Name string
	Sets     []inboxSet
}

// inboxData groups questions by matter and set for the inbox and its print view.
func (s *Server) inboxData(r *http.Request, v viewer) (map[string]any, *coreMatter, error) {
	ctx := r.Context()
	q := r.URL.Query()
	matterID, status := q.Get("matter_id"), q.Get("status")
	if status != "done" && status != "all" {
		status = "open"
	}
	asks, matters, err := s.inboxAsks(ctx, v, matterID, status)
	if err != nil {
		return nil, nil, err
	}
	loc := s.firmNow(ctx, v.Token).Location()
	ctxTok := contextToken(r)
	var groups []inboxMatter
	for _, a := range asks {
		if len(groups) == zero || groups[len(groups)-one].ID != a.MatterID {
			groups = append(groups, inboxMatter{ID: a.MatterID, Name: matterLine(matters[a.MatterID])})
		}
		g := &groups[len(groups)-one]
		if len(g.Sets) == zero || g.Sets[len(g.Sets)-one].ID != a.SetID {
			g.Sets = append(g.Sets, inboxSet{ID: a.SetID, Title: a.SetTitle, Href: pageLink(ctxTok, "/sets/"+a.SetID)})
		}
		it := inboxItem{clientAsk: a, Asked: portalStamp(a.created, loc), Replied: portalStamp(a.replied, loc), Closed: portalStamp(a.done, loc),
			Request: a.QuestionText}
		if a.Reply != nil {
			it.ReplyText = *a.Reply
		}
		set := &g.Sets[len(g.Sets)-one]
		set.Items = append(set.Items, it)
	}
	tabFor := func(label, key string) tab {
		return tab{Label: label, Href: pageLink(ctxTok, "/questions", "matter_id", matterID, "status", key), Current: key == status}
	}
	ret := url.Values{"status": {status}}
	if matterID != "" {
		ret.Set("matter_id", matterID)
	}
	var m *coreMatter
	if matterID != "" {
		mm := matters[matterID]
		m = &mm
	}
	return map[string]any{
		"Groups": groups, "Status": status, "Count": len(asks), "MatterID": matterID,
		"Tabs":      []tab{tabFor("Open", "open"), tabFor("Done", "done"), tabFor("All", "all")},
		"PrintHref": pageLink(ctxTok, "/questions/print", "matter_id", matterID, "status", status),
		"Return":    "/questions?" + ret.Encode(),
	}, m, nil
}

func (s *Server) questionsPage(w http.ResponseWriter, r *http.Request, v viewer) {
	data, m, err := s.inboxData(r, v)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	head := pageHead{Title: "Questions from clients", Nav: "questions",
		Actions: []action{{Label: "Print this list", Href: data["PrintHref"].(string)}}}
	if m != nil {
		head.Subtitle = matterLine(*m)
	}
	s.page(w, r, v, "portal-questions", head, m, data)
}

func (s *Server) questionsPrint(w http.ResponseWriter, r *http.Request, v viewer) {
	data, m, err := s.inboxData(r, v)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	title := "Questions from clients"
	if m != nil {
		title += ": " + matterLine(*m)
	}
	s.page(w, r, v, "portal-questions-print", pageHead{Title: title}, m, data)
}
