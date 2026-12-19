package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/forms"
)

// Slice D (portal): how a client's answer is saved. One path saves text, Not applicable
// and files, so every changed save writes one history row (MOD-DSC-07) whichever
// screen or endpoint it came from.

// naCheckMessage is what the answer check says about a request marked not applicable:
// it counts as answered.
const naCheckMessage = "Marked as not applying, with a reason."

// portalSave is one save of a client's answer. A nil field keeps what is stored.
type portalSave struct {
	Answer *string
	// NA marks (true) or clears (false) Not applicable. When nil, the mark stays unless the
	// answer text changes: typing a new answer means the request applies.
	NA     *bool
	Reason string
	Files  json.RawMessage
}

// savePortalAnswer saves one client answer in a transaction: a locked answer is refused,
// an unchanged save writes nothing, and a changed one writes one history row and moves
// the set to in progress. Not applicable needs a short reason and passes the answer
// check; any other change clears the check so it runs again.
func (s *Server) savePortalAnswer(ctx context.Context, setID, qid string, in portalSave, savedBy string) (saveAnswerResult, error) {
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return saveAnswerResult{}, err
	}
	defer tx.Rollback()
	var prev, answerState string
	var prevFiles []byte
	var prevStatus, prevReason sql.NullString
	err = tx.QueryRowContext(ctx, `
SELECT client_answer, client_answer_files, validation_status, answer_state, not_applicable_reason
  FROM questions WHERE id = $1 AND set_id = $2 FOR UPDATE`, qid, setID).Scan(&prev, &prevFiles, &prevStatus, &answerState, &prevReason)
	if err == sql.ErrNoRows {
		return saveAnswerResult{Found: false}, notFound()
	}
	if err != nil {
		return saveAnswerResult{}, err
	}
	if answerState == "locked" {
		return saveAnswerResult{}, conflict("the answer is locked and cannot be changed")
	}
	answer := prev
	if in.Answer != nil {
		answer = *in.Answer
	}
	reason := prevReason
	switch {
	case in.NA != nil && *in.NA:
		r := strings.TrimSpace(in.Reason)
		if r == "" {
			return saveAnswerResult{}, unprocessable("Say in a few words why this does not apply.", map[string]any{"field": "not_applicable_reason"})
		}
		reason = sql.NullString{String: r, Valid: true}
	case in.NA != nil, answer != prev:
		reason = sql.NullString{}
	}
	files := prevFiles
	if in.Files != nil {
		files = in.Files
	}
	changed := prev != answer || (in.Files != nil && string(in.Files) != string(prevFiles)) || reason != prevReason
	hasText := strings.TrimSpace(answer) != ""
	if !changed {
		return saveAnswerResult{Found: true, Changed: false, NeedsCheck: hasText && !reason.Valid && !prevStatus.Valid}, tx.Commit()
	}
	status, message := sql.NullString{}, ""
	if reason.Valid {
		status, message = sql.NullString{String: "pass", Valid: true}, naCheckMessage
	}
	now := s.now()
	if _, err := tx.ExecContext(ctx, `
UPDATE questions SET client_answer = $2, client_answer_files = $3, not_applicable_reason = $4, answer_state = 'draft',
  validation_status = $5, validation_message = $6, validation_missing = '', updated_at = $7 WHERE id = $1`,
		qid, answer, files, reason, status, message, now); err != nil {
		return saveAnswerResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO answer_history (id, question_id, version_number, answer_text, answer_files, not_applicable_reason, validation_status, validation_message, saved_by, created_at)
SELECT $1, $2, COALESCE(MAX(h.version_number), 0) + 1, $3, $4, $5, $6, $7, $8, $9
  FROM answer_history h WHERE h.question_id = $2`, s.id(), qid, answer, files, reason, status, message, savedBy, now); err != nil {
		return saveAnswerResult{}, err
	}
	if in.Files != nil {
		if err := recordAttachedFiles(ctx, tx, setID, qid, in.Files, savedBy, now); err != nil {
			return saveAnswerResult{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sets SET status = 'in_progress', updated_at = $2 WHERE id = $1 AND status IN ('shared','ready','in_progress')`, setID, now); err != nil {
		return saveAnswerResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return saveAnswerResult{}, err
	}
	out := saveAnswerResult{Found: true, Changed: true, NeedsCheck: hasText && !reason.Valid}
	if reason.Valid {
		out.ValidationStatus, out.ValidationMessage = "pass", naCheckMessage
	}
	return out, nil
}

// recordAttachedFiles lists files put on an answer by id (not through the upload
// endpoint) with the time they were attached, so the client sees when each came in.
func recordAttachedFiles(ctx context.Context, tx *sql.Tx, setID, qid string, raw json.RawMessage, by string, at time.Time) error {
	var files []answerFile
	if err := json.Unmarshal(raw, &files); err != nil {
		return nil
	}
	for _, f := range files {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO client_uploads (file_id, set_id, question_id, name, supplement, uploaded_by, uploaded_at)
VALUES ($1,$2,$3,$4,false,$5,$6) ON CONFLICT (file_id) DO NOTHING`, f.FileID, setID, qid, f.Name, by, at); err != nil {
			return err
		}
	}
	return nil
}

// recordClientUpload lists one upload for a request with its name and the time it came
// in. A file listed before keeps its first time.
func (s *Server) recordClientUpload(ctx context.Context, setID, qid, fileID, name string, supplement bool, by string) (time.Time, error) {
	var at time.Time
	err := s.c.DB.QueryRowContext(ctx, `
INSERT INTO client_uploads (file_id, set_id, question_id, name, supplement, uploaded_by, uploaded_at)
VALUES ($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT (file_id) DO UPDATE SET name = EXCLUDED.name
RETURNING uploaded_at`, fileID, setID, qid, name, supplement, by, s.now()).Scan(&at)
	return at, err
}

// Objected requests. A request the firm objected to in review is the firm's to handle:
// the client sees why in plain words and can't answer or upload there.

// portalObjected reports whether the firm put an objection on a request. Slice E (firm
// review) owns objections; this reads the objection text it saves.
// noObj is the set's No objections needed switch (slice B): with it on, firm review
// hides the objection picker and the response leaves objection text out, so nothing
// locks.
func portalObjected(q questionRow, noObj bool) bool {
	return !noObj && strings.TrimSpace(q.ObjectionText) != ""
}

// portalClientLock refuses a client's change to an objected request. Firm users are
// never refused here.
func (s *Server) portalClientLock(ctx context.Context, v viewer, set setRow, q questionRow) error {
	if v.firm() || !portalObjected(q, false) {
		return nil
	}
	noObj, err := s.noObjections(ctx, set.ID)
	if err != nil {
		return err
	}
	return portalLock(v, q, noObj)
}

// portalLock is the lock itself: a client on a request the firm objected to.
func portalLock(v viewer, q questionRow, noObj bool) error {
	if v.firm() || !portalObjected(q, noObj) {
		return nil
	}
	return conflict("Your lawyer's office will handle this question.")
}

// objectionWords turns the kinds of objection the firm's text names into plain words.
// These are explanations for a client, not legal text; an objection the list doesn't
// know reads as the plain sentence alone.
var objectionWords = []struct {
	match []string
	plain string
}{
	{[]string{"overbroad", "overly broad"}, "It asks for more than the case needs."},
	{[]string{"vague", "ambiguous"}, "It is not clear enough to answer."},
	{[]string{"compound"}, "It asks several things at once."},
	{[]string{"privilege"}, "It asks about things the law keeps private, such as talks with your lawyer."},
	{[]string{"relevan"}, "It asks about things that don't matter to this case."},
	{[]string{"burdensome", "undue burden"}, "Answering it would take more work than the case calls for."},
	{[]string{"assumes facts"}, "It takes for granted things nobody has shown."},
	{[]string{"legal conclusion"}, "It asks for a legal opinion, which is your lawyer's job."},
}

// objectionReason is an objection in plain words for the client, never the legal text.
func objectionReason(text string) string {
	low := strings.ToLower(text)
	out := []string{"Your lawyer is objecting to this question."}
	for _, w := range objectionWords {
		for _, m := range w.match {
			if strings.Contains(low, m) {
				out = append(out, w.plain)
				break
			}
		}
	}
	return strings.Join(out, " ")
}

// Due dates. The client's due date is slice A's second deadline, "Client answers due".
// A set without one (answers received, a checklist) counts from the firm due date.

// portalClientDue is the set's client due date (YYYY-MM-DD), or "" when it has none.
func (s *Server) portalClientDue(ctx context.Context, set setRow) (string, error) {
	return s.clientDueDate(ctx, set.ID)
}

// portalDue is the date the client pages count from: the client due date, else the
// set's firm due date.
func (s *Server) portalDue(ctx context.Context, set setRow) (string, error) {
	d, err := s.portalClientDue(ctx, set)
	if err != nil || d != "" {
		return d, err
	}
	if set.ResponseDeadline.Valid {
		return set.ResponseDeadline.Time.Format(time.DateOnly), nil
	}
	return "", nil
}

// Autosave.

// portalAnswerForm is the client's answer as a kit form, so autosave posts are read by
// the kit's whole-form parser (forms.ParseFormAnswers) and its JSON shape
// (forms.DecodeAutosave), the same way the offline queue replays them.
var portalAnswerForm = forms.Form{ID: "discovery-answer", Tracks: []forms.Track{{ID: "answer", Screens: []forms.Screen{{ID: "answer", Fields: []forms.Field{
	{ID: "answer", Type: forms.TypeTextarea, Label: "Your answer"},
	{ID: "not_applicable", Type: forms.TypeBoolean, Label: "This does not apply to me"},
	{ID: "not_applicable_reason", Type: forms.TypeText, Label: "Why it does not apply"},
}}}}}}

// portalAutosaveInput is the autosave body: the answer fields, or the kit's autosave
// shape {"answers": {"answer": {"value": "..."}}}. A field left out keeps what is saved.
type portalAutosaveInput struct {
	Answer              *string                 `json:"answer"`
	NotApplicable       *bool                   `json:"not_applicable"`
	NotApplicableReason *string                 `json:"not_applicable_reason"`
	Answers             map[string]forms.Answer `json:"answers"`
}

// readPortalAutosave reads an autosave post: a whole-form urlencoded post (the page and
// the offline queue), the kit's JSON shape, or the plain answer fields.
func readPortalAutosave(r *http.Request) (portalSave, error) {
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var ans forms.Answers
	if ct == "application/json" {
		body, err := io.ReadAll(io.LimitReader(r.Body, int64(maxJSONBody)))
		if err != nil {
			return portalSave{}, err
		}
		var flat portalAutosaveInput
		if err := json.Unmarshal(body, &flat); err != nil {
			return portalSave{}, unprocessable("the request body is not valid JSON", nil)
		}
		if p, err := forms.DecodeAutosave(strings.NewReader(string(body)), int64(maxJSONBody)); err == nil && (len(p.Answers) > zero || p.Field != "") {
			ans = forms.Answers{}
			p.Apply(&ans)
		} else {
			ans = forms.Answers{}
			if flat.Answer != nil {
				ans.Set("answer", forms.Answer{Value: *flat.Answer})
			}
			if flat.NotApplicable != nil {
				ans.Set("not_applicable", forms.Answer{Value: *flat.NotApplicable})
			}
			if flat.NotApplicableReason != nil {
				ans.Set("not_applicable_reason", forms.Answer{Value: *flat.NotApplicableReason})
			}
		}
	} else {
		if err := parseForm(r); err != nil {
			return portalSave{}, unprocessable("the form could not be read", nil)
		}
		ans = forms.ParseFormAnswers(portalAnswerForm, r.Form)
	}
	var in portalSave
	if a, ok := ans["answer"]; ok {
		text, _ := a.Value.(string)
		in.Answer = &text
	}
	if a, ok := ans["not_applicable"]; ok {
		na := false
		switch v := a.Value.(type) {
		case bool:
			na = v
		case string:
			na = v == "true" || v == "1" || v == "on"
		}
		in.NA = &na
	}
	if a, ok := ans["not_applicable_reason"]; ok {
		in.Reason, _ = a.Value.(string)
	}
	if in.NA == nil && strings.TrimSpace(in.Reason) != "" {
		yes := true
		in.NA = &yes
	}
	return in, nil
}

// portalSaveOut is what an autosave answers: the save, its time, the request's status
// on the client's strip and the answer check in plain words.
type portalSaveOut struct {
	saveAnswerResult
	SavedAt             string `json:"saved_at"`
	NotApplicable       bool   `json:"not_applicable"`
	NotApplicableReason string `json:"not_applicable_reason"`
	Status              string `json:"status"`
	StatusWord          string `json:"status_word"`
	CheckText           string `json:"check_text"`
}

// autosaveAnswer saves a client's answer on blur, Next, Back and leaving the page. The
// page posts the whole answer form; an agent can post JSON. A form post without
// JavaScript comes back to the request on the page.
func (s *Server) autosaveAnswer(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, q, err := s.requireQuestion(ctx, v.Token, r.PathValue("id"), r.PathValue("qid"))
	if err == nil {
		err = clientMay(v, set)
	}
	if err == nil {
		err = s.portalClientLock(ctx, v, set, q)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	in, err := readPortalAutosave(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.portalSaveAndCheck(w, r, v, set, q, in)
}

// notApplicableInput is the body markNotApplicable reads.
type notApplicableInput struct {
	NotApplicable bool   `json:"not_applicable"`
	Reason        string `json:"reason"`
}

// markNotApplicable marks a request as not applying to the client, with a short reason,
// or clears the mark.
func (s *Server) markNotApplicable(w http.ResponseWriter, r *http.Request, v viewer) {
	var body notApplicableInput
	if err := bind(r, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	set, q, err := s.requireQuestion(ctx, v.Token, r.PathValue("id"), r.PathValue("qid"))
	if err == nil {
		err = clientMay(v, set)
	}
	if err == nil {
		err = s.portalClientLock(ctx, v, set, q)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.portalSaveAndCheck(w, r, v, set, q, portalSave{NA: &body.NotApplicable, Reason: body.Reason})
}

// portalSaveAndCheck saves, runs the answer check when the text needs one, and answers
// with the saved time and the request's status.
func (s *Server) portalSaveAndCheck(w http.ResponseWriter, r *http.Request, v viewer, set setRow, q questionRow, in portalSave) {
	ctx := r.Context()
	res, err := s.savePortalAnswer(ctx, set.ID, q.ID, in, v.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	answer := q.ClientAnswer
	if in.Answer != nil {
		answer = *in.Answer
	}
	if res.NeedsCheck {
		status, msg, missing := s.checkAnswer(ctx, v.Token, set.ID, q.ID, answer)
		if err := s.writeValidationIfCurrent(ctx, q.ID, answer, status, msg, missing); err != nil {
			s.logf("discovery: writeValidation: %v", err)
		}
		res.ValidationStatus, res.ValidationMessage, res.ValidationMissing = status, msg, missing
	}
	cur, err := s.loadQuestions(ctx, set.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := portalSaveOut{saveAnswerResult: res, SavedAt: s.now().Format(time.RFC3339)}
	for _, c := range cur {
		if c.ID != q.ID {
			continue
		}
		var reason sql.NullString
		if err := s.c.DB.QueryRowContext(ctx, `SELECT not_applicable_reason FROM questions WHERE id = $1`, q.ID).Scan(&reason); err != nil {
			s.fail(w, r, err)
			return
		}
		c.ComeBack = false
		out.NotApplicable, out.NotApplicableReason = reason.Valid, reason.String
		out.Status = questionStatus(c)
		out.StatusWord = statusWord(out.Status)
		out.CheckText = c.CheckText()
		out.ValidationStatus, out.ValidationMessage, out.ValidationMissing = c.ValidationStatus, c.ValidationMessage, c.ValidationMissing
		var at time.Time
		if err := s.c.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(created_at), $2) FROM answer_history WHERE question_id = $1`, q.ID, s.now()).Scan(&at); err == nil {
			out.SavedAt = at.UTC().Format(time.RFC3339)
		}
	}
	s.done(w, r, http.StatusOK, out)
}

// offlineQueueScript is the kit's offline autosave queue (forms.OfflineQueueJS), served
// beside the page scripts so a save made with no signal is kept and sent once the phone
// is back online. The client pages load it from pages/portal.js.
const offlineQueueScript = "forms-offline.js"
