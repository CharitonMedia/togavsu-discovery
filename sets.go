package discovery

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
)

func (s *Server) listSets(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.URL.Query().Get("matter_id")
	page := parseListPage(r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
	var (
		sets []setListItem
		err  error
	)
	if matterID != "" {
		if _, err := s.requireMatter(r.Context(), v.Token, matterID); err != nil {
			s.fail(w, r, err)
			return
		}
		sets, err = s.setsForMatter(r.Context(), matterID, page)
	} else {
		sets, err = s.openSets(r.Context(), v.Token, page)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": sets})
}

// createSetInput is the body createSet reads. Type is what staff picked on the ROGs /
// RFP menu: a request type, or answers_received. With a type, direction may be left out.
type createSetInput struct {
	MatterID  string `json:"matter_id"`
	FileID    string `json:"file_id"`
	Direction string `json:"direction" enum:"requests_received,answers_received"`
	Type      string `json:"type" enum:"interrogatories,requests_for_production,requests_for_admission,mixed,answers_received"`
}

func (s *Server) createSet(w http.ResponseWriter, r *http.Request, v viewer) {
	var in createSetInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if in.MatterID == "" || in.FileID == "" {
		s.fail(w, r, unprocessable("matter_id and file_id are required", nil))
		return
	}
	override, err := startType(&in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	if _, err := s.requireMatter(ctx, v.Token, in.MatterID); err != nil {
		s.fail(w, r, err)
		return
	}
	f, err := s.requireFileOnMatter(ctx, v.Token, in.MatterID, in.FileID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if existing, err := s.setForFile(ctx, in.FileID, in.Direction); err != nil || existing != "" {
		if err != nil {
			s.fail(w, r, err)
			return
		}
		s.refuseSecondSet(w, r, existing)
		return
	}
	md, err := s.markdownRendition(ctx, v.Token, in.FileID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	id := s.id()
	// A file never starts two sets of the same direction. The check and the insert hold
	// one lock per file and direction, so two starts at once can't both get through.
	var existing string
	err = s.withFileStartLock(ctx, in.FileID, in.Direction, func(ctx context.Context) error {
		var err error
		if existing, err = s.setForFile(ctx, in.FileID, in.Direction); err != nil || existing != "" {
			return err
		}
		return s.insertStartedSet(ctx, v, id, in, override, f, md)
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if existing != "" {
		s.refuseSecondSet(w, r, existing)
		return
	}
	if err := s.writeEvent(ctx, v.Token, "discovery.set_started", in.MatterID, "Started discovery set from file"); err != nil {
		s.c.Log.Printf("discovery: writeEvent set_started: %v", err)
	}
	if s.c.ProcessSync {
		if err := s.runProcessing(ctx, "", id); err != nil {
			s.c.Log.Printf("discovery: process %s: %v", id, err)
		}
	} else {
		go func() {
			if err := s.runProcessing(context.Background(), "", id); err != nil {
				s.c.Log.Printf("discovery: process %s: %v", id, err)
			}
		}()
	}
	set, err := s.loadSet(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusCreated, setJSON(set))
}

func (s *Server) createDeadline(ctx context.Context, tok, matterID, title, due, responsible, key string) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	body, err := json.Marshal(map[string]string{"matter_id": matterID, "title": title, "due_on": due, "responsible_user_id": responsible})
	if err != nil {
		return "", err
	}
	resp, err := s.request(ctx, http.MethodPost, "/api/v1/deadlines", tok, map[string]string{
		"Content-Type": "application/json", "Idempotency-Key": key,
	}, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	return out.ID, nil
}

func (s *Server) getSet(w http.ResponseWriter, r *http.Request, v viewer) {
	set, err := s.requireSet(r.Context(), v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, setJSON(set))
}

// patchSetInput is the body patchSet reads.
type patchSetInput struct {
	TypeOverride *string `json:"type_override"`
	Title        *string `json:"title"`
	PartyRole    *string `json:"party_role"`
}

func (s *Server) patchSet(w http.ResponseWriter, r *http.Request, v viewer) {
	var in patchSetInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	if _, err := s.requireSet(ctx, v.Token, id); err != nil {
		s.fail(w, r, err)
		return
	}
	if in.TypeOverride != nil {
		_, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET type_override = $2, updated_at = $3 WHERE id = $1`, id, *in.TypeOverride, s.now())
		if err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if in.Title != nil {
		if _, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET title = $2, updated_at = $3 WHERE id = $1`, id, *in.Title, s.now()); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if in.PartyRole != nil {
		if _, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET party_role = $2, client_position_asked = true, updated_at = $3 WHERE id = $1`, id, *in.PartyRole, s.now()); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	set, err := s.loadSet(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, setJSON(set))
}

func (s *Server) processSet(w http.ResponseWriter, r *http.Request, v viewer) {
	id := r.PathValue("id")
	if _, err := s.requireSet(r.Context(), v.Token, id); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.runProcessing(r.Context(), v.Token, id); err != nil {
		s.fail(w, r, err)
		return
	}
	set, err := s.loadSet(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.doneMessage(w, r, http.StatusOK, setJSON(set), "Processing finished. Each pass shows how it went.")
}

func (s *Server) retryPass(w http.ResponseWriter, r *http.Request, v viewer) {
	id := r.PathValue("id")
	if _, err := s.requireSet(r.Context(), v.Token, id); err != nil {
		s.fail(w, r, err)
		return
	}
	pass := r.PathValue("pass")
	if pass != "metadata" && pass != "questions" && !slices.Contains(answerPasses, pass) {
		s.fail(w, r, notFound())
		return
	}
	var runErr error
	lockErr := s.withSetProcLock(r.Context(), id, func(ctx context.Context) error {
		runErr = s.runOnePass(ctx, v.Token, id, pass)
		if slices.Contains(answerPasses, pass) {
			return s.refreshAnalysisStatus(ctx, id)
		}
		return nil
	})
	if lockErr != nil {
		s.fail(w, r, lockErr)
		return
	}
	out := map[string]any{"ok": runErr == nil, "pass": pass, "retry": runErr != nil}
	msg := passLabel(pass) + " finished."
	if runErr != nil {
		out["error"] = runErr.Error()
		msg = passLabel(pass) + " did not finish. Its tab says what went wrong; retry when that is fixed."
	}
	s.doneMessage(w, r, http.StatusOK, out, msg)
}

func (s *Server) shareSet(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	id := r.PathValue("id")
	set, err := s.requireSet(ctx, v.Token, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// C01: an empty or unreviewed partial parse never reaches the client as an
	// assignment: correct the document, or review the requests first.
	if err := requestsGuard(set); err != nil {
		s.fail(w, r, err)
		return
	}
	now := s.now()
	res, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET status = 'shared', shared_at = $2, updated_at = $2 WHERE id = $1 AND status IN ('ready','shared','in_progress')`, id, now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == int64(0) {
		s.fail(w, r, conflict("the set is not ready to share"))
		return
	}

	if err := s.writeEvent(ctx, v.Token, "discovery.shared", set.MatterID, "Shared discovery set with client"); err != nil {
		s.c.Log.Printf("discovery: writeEvent shared: %v", err)
	}
	set, err = s.loadSet(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, setJSON(set))
}

func (s *Server) submitSet(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	id := r.PathValue("id")
	if _, err := s.requireClientSet(ctx, v, id); err != nil {
		s.fail(w, r, err)
		return
	}
	now := s.now()
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer tx.Rollback()
	var matterID, status string
	var sharedAt sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT matter_id, status, shared_at FROM sets WHERE id = $1 FOR UPDATE`, id).Scan(&matterID, &status, &sharedAt)
	if err == sql.ErrNoRows {
		s.fail(w, r, notFound())
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !sharedAt.Valid {
		s.fail(w, r, conflict("the set has not been shared with the client"))
		return
	}
	if status != "shared" && status != "in_progress" {
		s.fail(w, r, conflict("the set cannot be submitted in its current status"))
		return
	}
	if _, err := tx.ExecContext(ctx, `UPDATE questions SET answer_state = 'locked' WHERE set_id = $1`, id); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sets SET status = 'submitted', submitted_at = $2, updated_at = $2 WHERE id = $1`, id, now); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := tx.Commit(); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.notifySubmit(ctx, "", matterID, id); err != nil {
		s.c.Log.Printf("discovery: notifySubmit: %v", err)
	}
	if err := s.writeEvent(ctx, "", "discovery.client_submitted", matterID, "Client submitted discovery answers"); err != nil {
		s.c.Log.Printf("discovery: writeEvent client_submitted: %v", err)
	}
	flags, err := s.flagsForMatter(ctx, matterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	set, err := s.loadSet(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := setJSON(set)
	out["flags"] = flags
	s.done(w, r, http.StatusOK, out)
}

func (s *Server) reviewDone(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	id := r.PathValue("id")
	set, err := s.requireSet(ctx, v.Token, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	now := s.now()
	res, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET status = 'firm_reviewed', firm_review_done_at = $2, updated_at = $2 WHERE id = $1 AND submitted_at IS NOT NULL`, id, now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == int64(0) {
		s.fail(w, r, conflict("firm review requires a submitted set"))
		return
	}
	if err := s.writeEvent(ctx, v.Token, "discovery.firm_reviewed", set.MatterID, "Firm review done"); err != nil {
		s.c.Log.Printf("discovery: writeEvent firm_reviewed: %v", err)
	}
	flags, err := s.flagsForMatter(ctx, set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	set, err = s.loadSet(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := setJSON(set)
	out["flags"] = flags
	s.done(w, r, http.StatusOK, out)
}

// canApproveSet: attorneys, staff and admins approve the same way.
func (v viewer) canApproveSet() bool {
	return v.firm()
}

func (s *Server) attorneyApprove(w http.ResponseWriter, r *http.Request, v viewer) {
	if !v.canApproveSet() {
		s.fail(w, r, forbidden("only the firm's attorneys, staff and admins may approve"))
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	set, err := s.requireSet(ctx, v.Token, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	now := s.now()
	res, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET status = 'attorney_approved', attorney_approved_at = $2, updated_at = $2 WHERE id = $1 AND firm_review_done_at IS NOT NULL`, id, now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == int64(0) {
		s.fail(w, r, conflict("attorney approval requires firm review done"))
		return
	}
	if err := s.writeEvent(ctx, v.Token, "discovery.attorney_approved", set.MatterID, "Attorney approved discovery responses"); err != nil {
		s.c.Log.Printf("discovery: writeEvent attorney_approved: %v", err)
	}
	flags, err := s.flagsForMatter(ctx, set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	set, err = s.loadSet(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := setJSON(set)
	out["flags"] = flags
	s.done(w, r, http.StatusOK, out)
}

func (s *Server) serveSet(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	id := r.PathValue("id")
	set, err := s.requireSet(ctx, v.Token, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// C01: an empty or unreviewed partial parse cannot be marked served.
	if err := requestsGuard(set); err != nil {
		s.fail(w, r, err)
		return
	}
	now := s.now()
	res, err := s.c.DB.ExecContext(ctx, `
UPDATE sets SET status = 'served', served_at = $2, updated_at = $2
 WHERE id = $1 AND status IN ('attorney_approved','firm_reviewed','submitted','served')`, id, now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == int64(0) {
		s.fail(w, r, conflict("the set is not ready to mark served"))
		return
	}
	if err := s.writeEvent(ctx, v.Token, "discovery.served", set.MatterID, "Served discovery response"); err != nil {
		s.c.Log.Printf("discovery: writeEvent served: %v", err)
	}
	set, err = s.loadSet(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, setJSON(set))
}

func setJSON(set setRow) map[string]any {
	typ := set.EffectiveType()
	out := map[string]any{
		"id": set.ID, "matter_id": set.MatterID, "source_file_id": set.SourceFileID, "direction": set.Direction,
		"set_type": set.SetType, "type": typ, "status": set.Status, "title": set.Title, "serving_party": set.ServingParty,
		"definitions": set.Definitions, "instructions": set.Instructions, "questions": set.Questions,
		"party_role": set.PartyRole, "client_position_asked": set.ClientPositionAsked,
		"parse_flag": set.ParseFlag, "parse_missed": set.ParseMissed, "requests_reviewed": set.ParseReviewedAt.Valid,
	}
	if set.TypeOverride.Valid {
		out["type_override"] = set.TypeOverride.String
	}
	if set.DeadlineID.Valid {
		out["deadline_id"] = set.DeadlineID.String
	}
	if set.ResponseDeadline.Valid {
		out["response_deadline"] = set.ResponseDeadline.Time.Format(time.DateOnly)
	}
	if set.DateServed.Valid {
		out["date_served"] = set.DateServed.Time.Format(time.DateOnly)
	}
	return out
}

func (s *Server) listQuestions(w http.ResponseWriter, r *http.Request, v viewer) {
	if _, err := s.requireSet(r.Context(), v.Token, r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	qs, err := s.loadQuestions(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": qs})
}

func (s *Server) listAnalyses(w http.ResponseWriter, r *http.Request, v viewer) {
	if _, err := s.requireSet(r.Context(), v.Token, r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	rows, err := s.c.DB.QueryContext(r.Context(), `
SELECT pass, status, result, error_message, started_at, finished_at FROM analyses WHERE set_id = $1 ORDER BY started_at`, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var pass, status, errMsg string
		var result []byte
		var started time.Time
		var finished sql.NullTime
		if err := rows.Scan(&pass, &status, &result, &errMsg, &started, &finished); err != nil {
			s.fail(w, r, err)
			return
		}
		item := map[string]any{"pass": pass, "status": status, "error_message": errMsg, "started_at": started}
		var parsed any
		_ = json.Unmarshal(result, &parsed)
		item["result"] = parsed
		if status == "failed" {
			item["retry"] = true
		}
		if finished.Valid {
			item["finished_at"] = finished.Time
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) listObjections(w http.ResponseWriter, r *http.Request, v viewer) {
	s.ensureSeed(r.Context())
	objs, err := s.loadObjections(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": objs})
}

// putObjectionInput is the body putObjection reads.
type putObjectionInput struct {
	Label string `json:"label"`
	Body  string `json:"body"`
}

func (s *Server) putObjection(w http.ResponseWriter, r *http.Request, v viewer) {
	var in putObjectionInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	_, err := s.c.DB.ExecContext(r.Context(), `UPDATE objections SET label = COALESCE(NULLIF($2,''), label), body = COALESCE(NULLIF($3,''), body), updated_at = $4 WHERE key = $1`,
		r.PathValue("key"), in.Label, in.Body, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) widgetAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	days, err := s.intSetting(r.Context(), "widget_due_days")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if days < one {
		s.fail(w, r, unprocessable("widget_due_days must be at least 1", nil))
		return
	}
	page := parseListPage(r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
	sets, err := s.dueSets(r.Context(), v.Token, days, page)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": sets, "days": days})
}

func setLockedForEdit(status string) bool {
	switch status {
	case "submitted", "firm_reviewed", "attorney_approved", "served", "source_trashed":
		return true
	default:
		return false
	}
}

// splitQuestionInput is the body splitQuestion reads.
type splitQuestionInput struct {
	QuestionID string `json:"question_id"`
}

func (s *Server) splitQuestion(w http.ResponseWriter, r *http.Request, v viewer) {
	var in splitQuestionInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	setID := r.PathValue("id")
	set, err := s.requireSet(ctx, v.Token, setID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if setLockedForEdit(set.Status) {
		s.fail(w, r, conflict("split is refused after the set is submitted"))
		return
	}
	if in.QuestionID == "" {
		s.fail(w, r, unprocessable("question_id is required", nil))
		return
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer tx.Rollback()
	var number, exact, plain, itemType, answerType, hint, clientAns, ansState string
	var sortOrder int
	var sub, flags []byte
	err = tx.QueryRowContext(ctx, `
SELECT number, sort_order, item_type, exact_text, plain_text, sub_parts, objection_flags, answer_type, validation_hint,
       client_answer, answer_state
  FROM questions WHERE id = $1 AND set_id = $2 FOR UPDATE`, in.QuestionID, setID).Scan(
		&number, &sortOrder, &itemType, &exact, &plain, &sub, &flags, &answerType, &hint, &clientAns, &ansState)
	if err == sql.ErrNoRows {
		s.fail(w, r, notFound())
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	base := strings.TrimRightFunc(number, unicode.IsLetter)
	if base == "" {
		base = number
	}
	aNum, bNum := base+"a", base+"b"
	now := s.now()
	parts := strings.SplitN(exact, "\n", one+one)
	textA, textB := exact, exact
	if len(parts) > one {
		textA, textB = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[one])
	}
	// Keep the original row as the first half so answer_history, firm_answers and
	// privilege_entries stay attached; insert the second half as a new question.
	idA := in.QuestionID
	idB := s.id()
	_, err = tx.ExecContext(ctx, `
UPDATE questions SET number = $3, exact_text = $4, plain_text = $5, origin = 'staff', updated_at = $6
 WHERE id = $1 AND set_id = $2`, idA, setID, aNum, textA, textA, now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO questions (id, set_id, number, sort_order, item_type, exact_text, plain_text, sub_parts, objection_flags, answer_type, validation_hint, client_answer, answer_state, origin, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'','draft','staff',$12,$12)`,
		idB, setID, bNum, sortOrder+one, itemType, textB, textB, sub, flags, answerType, hint, now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := tx.ExecContext(ctx, `UPDATE questions SET sort_order = sort_order + 1 WHERE set_id = $1 AND sort_order > $2 AND id <> $3 AND id <> $4`,
		setID, sortOrder, idA, idB); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := tx.Commit(); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"ids": []string{idA, idB}, "numbers": []string{aNum, bNum}})
}

// mergeQuestionsInput is the body mergeQuestions reads.
type mergeQuestionsInput struct {
	QuestionIDs []string `json:"question_ids"`
}

func (s *Server) mergeQuestions(w http.ResponseWriter, r *http.Request, v viewer) {
	var in mergeQuestionsInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	setID := r.PathValue("id")
	set, err := s.requireSet(ctx, v.Token, setID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if setLockedForEdit(set.Status) {
		s.fail(w, r, conflict("merge is refused after the set is submitted"))
		return
	}
	if len(in.QuestionIDs) < one+one {
		s.fail(w, r, unprocessable("at least two question_ids are required", nil))
		return
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer tx.Rollback()
	type qrow struct {
		id, number, exact, itemType, answerType, hint, clientAns, ansState string
		notApplicableReason                                                string
		sort                                                               int
		sub, flags                                                         []byte
	}
	var rows []qrow
	for _, qid := range in.QuestionIDs {
		var q qrow
		err := tx.QueryRowContext(ctx, `
SELECT id, number, sort_order, item_type, exact_text, sub_parts, objection_flags, answer_type, validation_hint,
       client_answer, answer_state, COALESCE(not_applicable_reason, '')
  FROM questions WHERE id = $1 AND set_id = $2 FOR UPDATE`, qid, setID).Scan(
			&q.id, &q.number, &q.sort, &q.itemType, &q.exact, &q.sub, &q.flags, &q.answerType, &q.hint,
			&q.clientAns, &q.ansState, &q.notApplicableReason)
		if err == sql.ErrNoRows {
			s.fail(w, r, notFound())
			return
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		rows = append(rows, q)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].sort < rows[j].sort })
	first, last := rows[0].number, rows[len(rows)-1].number
	mergedNum := first + " to " + last
	var texts, answers []string
	state := "draft"
	for _, q := range rows {
		texts = append(texts, q.exact)
		// A reason applies to this source request, not the whole merged request.
		if q.notApplicableReason != "" {
			answers = append(answers, "Not applicable: "+q.notApplicableReason)
		} else if strings.TrimSpace(q.clientAns) != "" {
			answers = append(answers, q.clientAns)
		}
		if q.ansState == "locked" {
			state = "locked"
		}
	}
	mergedExact := strings.Join(texts, "\n\n")
	mergedAns := strings.Join(answers, "\n\n")
	if mergedAns == "" {
		state = "empty"
		if len(answers) == 0 && rows[0].ansState != "empty" {
			state = rows[0].ansState
		}
	}
	now := s.now()
	newID := s.id()
	_, err = tx.ExecContext(ctx, `
INSERT INTO questions (id, set_id, number, sort_order, item_type, exact_text, plain_text, sub_parts, objection_flags, answer_type, validation_hint, client_answer, answer_state, origin, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,'staff',$14,$14)`,
		newID, setID, mergedNum, rows[0].sort, rows[0].itemType, mergedExact, mergedExact, rows[0].sub, rows[0].flags, rows[0].answerType, rows[0].hint, mergedAns, state, now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Re-point history, firm answers, privilege, supplements and client Q&A before deleting rows.
	// Bump version_number by a per-source offset first so UNIQUE (question_id, version_number)
	// does not collide while rows from several questions land on newID.
	for i, q := range rows {
		off := (i + one) * listPageSize * listPageSize // large, stable gap
		if _, err := tx.ExecContext(ctx, `UPDATE answer_history SET question_id = $2, version_number = version_number + $3 WHERE question_id = $1`, q.id, newID, off); err != nil {
			s.fail(w, r, err)
			return
		}
		if _, err := tx.ExecContext(ctx, `UPDATE firm_answers SET question_id = $2, version_number = version_number + $3 WHERE question_id = $1`, q.id, newID, off); err != nil {
			s.fail(w, r, err)
			return
		}
		if _, err := tx.ExecContext(ctx, `UPDATE privilege_entries SET question_id = $2 WHERE question_id = $1`, q.id, newID); err != nil {
			s.fail(w, r, err)
			return
		}
		if _, err := tx.ExecContext(ctx, `UPDATE supplements SET question_id = $2 WHERE question_id = $1`, q.id, newID); err != nil {
			s.fail(w, r, err)
			return
		}
		if _, err := tx.ExecContext(ctx, `UPDATE client_questions SET question_id = $2 WHERE question_id = $1`, q.id, newID); err != nil {
			s.fail(w, r, err)
			return
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO request_files (question_id, file_id, matter_id, attached_by, attached_at)
SELECT $2, file_id, matter_id, attached_by, attached_at
  FROM request_files WHERE question_id = $1
ON CONFLICT (question_id, file_id) DO NOTHING`, q.id, newID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	// Renumber history versions so UNIQUE (question_id, version_number) holds after merge.
	if _, err := tx.ExecContext(ctx, `
WITH ordered AS (
  SELECT id, ROW_NUMBER() OVER (ORDER BY created_at, version_number, id) AS rn
    FROM answer_history WHERE question_id = $1
)
UPDATE answer_history h SET version_number = o.rn FROM ordered o WHERE h.id = o.id`, newID); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := tx.ExecContext(ctx, `
WITH ordered AS (
  SELECT id, ROW_NUMBER() OVER (ORDER BY created_at, version_number, id) AS rn
    FROM firm_answers WHERE question_id = $1
)
UPDATE firm_answers f SET version_number = o.rn FROM ordered o WHERE f.id = o.id`, newID); err != nil {
		s.fail(w, r, err)
		return
	}
	for _, q := range rows {
		if _, err := tx.ExecContext(ctx, `DELETE FROM questions WHERE id = $1`, q.id); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"id": newID, "number": mergedNum})
}

func hintFromDefs(exact, defs string) string {
	lower := strings.ToLower(exact)
	defsLow := strings.ToLower(defs)
	var parts []string
	if strings.Contains(lower, "identify") && strings.Contains(defsLow, "identify") {
		parts = append(parts, `Apply the document's definition of "Identify" (name, address, telephone, relationship).`)
	}
	if strings.Contains(lower, "document") && strings.Contains(defsLow, "document") {
		parts = append(parts, `Apply the document's definition of "Document".`)
	}
	return strings.Join(parts, " ")
}
