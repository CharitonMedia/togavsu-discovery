package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// saveAnswerInput is the body saveAnswer reads.
type saveAnswerInput struct {
	Answer string          `json:"answer"`
	Files  json.RawMessage `json:"files" items:"string"`
}

func (s *Server) saveAnswer(w http.ResponseWriter, r *http.Request, v viewer) {
	var in saveAnswerInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	setID := r.PathValue("id")
	qid := r.PathValue("qid")
	set, _, err := s.requireQuestion(ctx, v.Token, setID, qid)
	if err == nil {
		err = clientMay(v, set)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	files := in.Files
	if len(files) > zero && string(files) != "null" {
		list, err := parseAnswerFiles(files)
		if err == nil {
			list, err = s.checkAnswerFiles(ctx, v.Token, set.MatterID, list)
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if list == nil {
			list = []answerFile{}
		}
		files, _ = json.Marshal(list)
	} else {
		files = nil
	}
	out, err := s.saveClientAnswer(ctx, setID, qid, in.Answer, files, v.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if out.NeedsCheck {
		status, msg, missing := s.checkAnswer(ctx, v.Token, setID, qid, in.Answer)
		if err := s.writeValidationIfCurrent(ctx, qid, in.Answer, status, msg, missing); err != nil {
			s.c.Log.Printf("discovery: writeValidation: %v", err)
		}
		out.ValidationStatus = status
		out.ValidationMessage = msg
		out.ValidationMissing = missing
	}
	s.done(w, r, http.StatusOK, out)
}

type saveAnswerResult struct {
	Found             bool   `json:"found"`
	Changed           bool   `json:"changed"`
	NeedsCheck        bool   `json:"needs_check"`
	ValidationStatus  string `json:"validation_status,omitempty"`
	ValidationMessage string `json:"validation_message,omitempty"`
	ValidationMissing string `json:"validation_missing,omitempty"`
}

func (s *Server) saveClientAnswer(ctx context.Context, setID, qid, answer string, files json.RawMessage, savedBy string) (saveAnswerResult, error) {
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return saveAnswerResult{}, err
	}
	defer tx.Rollback()
	var prev string
	var prevFiles []byte
	var prevStatus sql.NullString
	var answerState string
	err = tx.QueryRowContext(ctx, `SELECT client_answer, client_answer_files, validation_status, answer_state FROM questions WHERE id = $1 AND set_id = $2 FOR UPDATE`,
		qid, setID).Scan(&prev, &prevFiles, &prevStatus, &answerState)
	if err == sql.ErrNoRows {
		return saveAnswerResult{Found: false}, notFound()
	}
	if err != nil {
		return saveAnswerResult{}, err
	}
	if answerState == "locked" {
		return saveAnswerResult{}, conflict("the answer is locked and cannot be changed")
	}
	filesChanged := files != nil && string(files) != string(prevFiles)
	changed := prev != answer || filesChanged
	hasText := strings.TrimSpace(answer) != ""
	if !changed {
		return saveAnswerResult{Found: true, Changed: false, NeedsCheck: hasText && !prevStatus.Valid}, tx.Commit()
	}
	fileArg := prevFiles
	if files != nil {
		fileArg = files
	}
	now := s.now()
	if _, err := tx.ExecContext(ctx, `
UPDATE questions SET client_answer = $2, client_answer_files = $3, answer_state = 'draft',
  validation_status = NULL, validation_message = '', validation_missing = '', updated_at = $4 WHERE id = $1`,
		qid, answer, fileArg, now); err != nil {
		return saveAnswerResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO answer_history (id, question_id, version_number, answer_text, answer_files, saved_by, created_at)
SELECT $1, $2, COALESCE(MAX(h.version_number), 0) + 1, $3, $4, $5, $6
  FROM answer_history h WHERE h.question_id = $2`, s.id(), qid, answer, fileArg, savedBy, now); err != nil {
		return saveAnswerResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sets SET status = 'in_progress', updated_at = $2 WHERE id = $1 AND status IN ('shared','ready','in_progress')`, setID, now); err != nil {
		return saveAnswerResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return saveAnswerResult{}, err
	}
	return saveAnswerResult{Found: true, Changed: true, NeedsCheck: hasText}, nil
}

func (s *Server) checkAnswer(ctx context.Context, tok, setID, qid, answer string) (status, message, missing string) {
	var exact, defs, ins, hint, answerType, matterID string
	var subParts []byte
	err := s.c.DB.QueryRowContext(ctx, `
SELECT q.exact_text, COALESCE(t.definitions,''), COALESCE(t.instructions,''), q.validation_hint, q.answer_type, q.sub_parts, s.matter_id
  FROM questions q JOIN sets s ON s.id = q.set_id LEFT JOIN set_texts t ON t.set_id = q.set_id
 WHERE q.id = $1 AND q.set_id = $2`, qid, setID).Scan(&exact, &defs, &ins, &hint, &answerType, &subParts, &matterID)
	if err != nil {
		return "unchecked", "The checker could not run.", ""
	}
	prompt := contextBlock(defs, ins) + "<question>\n" + exact + "\n</question>\n\n"
	if hint != "" {
		prompt += "<what_a_complete_answer_needs>\n" + hint + "\n</what_a_complete_answer_needs>\n\n"
	}
	prompt += "<answer_type>" + answerType + "</answer_type>\n\n<client_answer>\n" + answer + "\n</client_answer>"
	var v struct {
		Status  string     `json:"status"`
		Message string     `json:"message"`
		Missing flexString `json:"missing"`
	}
	if aiErr := s.aiJSON(ctx, tok, aiTaskValidate, matterID, systemPrompt(aiTaskValidate, nil), prompt, &v); aiErr != nil {
		// AI error → unchecked, never pass. Local rules may surface needs_attention/fail
		// details as messages but cannot upgrade the result to pass.
		status, message, missing := localCheck(exact, defs, hint, answer)
		if status == "pass" || status == "" {
			return "unchecked", "The checker could not run.", ""
		}
		return status, message, missing
	}
	switch v.Status {
	case "pass":
		return "pass", v.Message, ""
	case "needs_attention", "fail":
		return v.Status, v.Message, oneMissingLine(v.Missing.String())
	}
	// AI returned an invalid status → unchecked, never pass.
	return "unchecked", "The checker could not interpret the result.", ""
}

// oneMissingLine keeps the checker's gap to one short line without its "Missing:"
// label; the screens print the label (SPEC 8.2: one "Missing:" line).
func oneMissingLine(s string) string {
	s = strings.TrimSpace(strings.Split(strings.TrimSpace(s), "\n")[zero])
	if len(s) >= len("missing:") && strings.EqualFold(s[:len("missing:")], "missing:") {
		s = strings.TrimSpace(s[len("missing:"):])
	}
	return s
}

func localCheck(exact, defs, hint, answer string) (status, message, missing string) {
	ans := strings.TrimSpace(answer)
	if ans == "" {
		return "needs_attention", "The answer is empty.", "a complete response"
	}
	lowQ := strings.ToLower(exact)
	needsIdentify := strings.Contains(lowQ, "identify") && strings.Contains(strings.ToLower(defs), "identify")
	if needsIdentify {
		var miss []string
		if !strings.Contains(ans, "@") && !containsAny(ans, "Street", "St.", "Ave", "Road", "Rd", "Drive", "Lane", "Missouri", "MO") {
			miss = append(miss, "address")
		}
		if !containsDigit(ans) {
			miss = append(miss, "telephone number")
		}
		words := strings.Fields(ans)
		if len(words) < one+one+one {
			miss = append(miss, "full name and relationship")
		}
		if len(miss) > 0 {
			return "needs_attention", "The answer does not cover every element the question calls for.", strings.Join(miss, ", ")
		}
	}
	if len(ans) < (2+2+one) && len(strings.Fields(exact)) > (2*5) {
		return "needs_attention", "The answer looks too short for this question.", "a fuller response"
	}
	return "pass", "The answer covers the question.", ""
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

func containsDigit(s string) bool {
	for _, r := range s {
		if r >= '0' && r <= '9' {
			return true
		}
	}
	return false
}

func (s *Server) writeValidationIfCurrent(ctx context.Context, qid, text, status, message, missing string) error {
	res, err := s.c.DB.ExecContext(ctx, `
UPDATE questions SET validation_status = $3, validation_message = $4, validation_missing = $5, updated_at = $6
 WHERE id = $1 AND client_answer = $2`, qid, text, status, message, missing, s.now())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == int64(0) {
		return nil
	}
	_, err = s.c.DB.ExecContext(ctx, `
UPDATE answer_history SET validation_status = $3, validation_message = $4
 WHERE id = (SELECT id FROM answer_history WHERE question_id = $1 AND answer_text = $2 ORDER BY version_number DESC LIMIT 1)`,
		qid, text, status, message)
	return err
}

func (s *Server) answerHistory(w http.ResponseWriter, r *http.Request, v viewer) {
	setID := r.PathValue("id")
	qid := r.PathValue("qid")
	if _, _, err := s.requireQuestion(r.Context(), v.Token, setID, qid); err != nil {
		s.fail(w, r, err)
		return
	}
	rows, err := s.c.DB.QueryContext(r.Context(), `
SELECT id, version_number, answer_text, saved_by, COALESCE(validation_status,''), validation_message, created_at
  FROM answer_history WHERE question_id = $1 ORDER BY version_number`, qid)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var id, text, by, vs, vm string
		var ver int
		var at any
		if err := rows.Scan(&id, &ver, &text, &by, &vs, &vm, &at); err != nil {
			s.fail(w, r, err)
			return
		}
		out = append(out, map[string]any{"id": id, "version_number": ver, "answer_text": text, "saved_by": by,
			"validation_status": vs, "validation_message": vm, "created_at": at})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

// saveFirmAnswerInput is the body saveFirmAnswer reads.
type saveFirmAnswerInput struct {
	Answer string `json:"answer"`
}

func (s *Server) saveFirmAnswer(w http.ResponseWriter, r *http.Request, v viewer) {
	var in saveFirmAnswerInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	setID := r.PathValue("id")
	qid := r.PathValue("qid")
	if _, _, err := s.requireQuestion(r.Context(), v.Token, setID, qid); err != nil {
		s.fail(w, r, err)
		return
	}
	now := s.now()
	_, err := s.c.DB.ExecContext(r.Context(), `
INSERT INTO firm_answers (id, question_id, version_number, answer_text, authored_by, created_at)
SELECT $1, $2, COALESCE(MAX(version_number),0)+1, $3, $4, $5 FROM firm_answers WHERE question_id = $2`,
		s.id(), qid, in.Answer, v.UserID, now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"ok": true})
}

// patchReviewInput is the body patchReview reads.
type patchReviewInput struct {
	Notes         *string `json:"notes"`
	ComeBack      *bool   `json:"come_back"`
	ObjectionText *string `json:"objection_text"`
	ObjectionKey  *string `json:"objection_key"`
}

func (s *Server) patchReview(w http.ResponseWriter, r *http.Request, v viewer) {
	var in patchReviewInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	set, q, err := s.requireQuestion(ctx, v.Token, r.PathValue("id"), r.PathValue("qid"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.applyReview(ctx, v, set, q, in); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"ok": true})
}

// applyReview writes a review patch to one question: notes, come back, and the
// objection text (objection_key replaces it with the library entry, filled in).
func (s *Server) applyReview(ctx context.Context, v viewer, set setRow, q questionRow, in patchReviewInput) error {
	qid := q.ID
	if in.ObjectionKey != nil && *in.ObjectionKey != "" {
		body, err := s.objectionBody(ctx, v, set, q, *in.ObjectionKey)
		if err != nil {
			return err
		}
		in.ObjectionText = &body
	}
	if in.Notes != nil {
		if _, err := s.c.DB.ExecContext(ctx, `UPDATE questions SET review_notes = $2, updated_at = $3 WHERE id = $1`, qid, *in.Notes, s.now()); err != nil {
			return err
		}
	}
	if in.ComeBack != nil {
		if _, err := s.c.DB.ExecContext(ctx, `UPDATE questions SET come_back = $2, updated_at = $3 WHERE id = $1`, qid, *in.ComeBack, s.now()); err != nil {
			return err
		}
	}
	if in.ObjectionText != nil {
		if _, err := s.c.DB.ExecContext(ctx, `UPDATE questions SET objection_text = $2, updated_at = $3 WHERE id = $1`, qid, *in.ObjectionText, s.now()); err != nil {
			return err
		}
	}
	return nil
}

// objectionBody is one library objection's text filled in for this question: the
// client's caption role and the request's kind.
func (s *Server) objectionBody(ctx context.Context, v viewer, set setRow, q questionRow, key string) (string, error) {
	s.ensureSeed(ctx)
	var body string
	if err := s.c.DB.QueryRowContext(ctx, `SELECT body FROM objections WHERE key = $1`, key).Scan(&body); err != nil {
		return "", unprocessable("unknown objection key", map[string]any{"objection_key": key})
	}
	party := set.PartyRole
	if party == "" {
		if m, err := s.requireMatter(ctx, v.Token, set.MatterID); err == nil {
			party = partyRoleFromPosition(m.ClientPosition)
		}
	}
	return fillObjection(body, party, q.ItemType), nil
}

// addPrivilegeInput is the body addPrivilege reads.
type addPrivilegeInput struct {
	Description string `json:"description"`
	Basis       string `json:"basis"`
}

func (s *Server) addPrivilege(w http.ResponseWriter, r *http.Request, v viewer) {
	var in addPrivilegeInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	setID := r.PathValue("id")
	qid := r.PathValue("qid")
	if _, _, err := s.requireQuestion(ctx, v.Token, setID, qid); err != nil {
		s.fail(w, r, err)
		return
	}
	var matterID string
	if err := s.c.DB.QueryRowContext(ctx, `SELECT matter_id FROM sets WHERE id = $1`, setID).Scan(&matterID); err != nil {
		s.fail(w, r, notFound())
		return
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer tx.Rollback()
	// The claim is an entry on the matter's one privilege log, under its exhibit number.
	num, ord, err := s.tryPrivilegeLogNumber(ctx, tx, v.Token, matterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	id := s.id()
	if _, err := tx.ExecContext(ctx, `
INSERT INTO privilege_entries (id, matter_id, set_id, question_id, description, basis, exhibit_number, exhibit_ordinal, created_by, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,0),$9,$10,$10)`, id, matterID, setID, qid, in.Description, in.Basis, num, ord, v.UserID, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := tx.Commit(); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusCreated, map[string]any{"id": id, "exhibit_number": num})
}

func (s *Server) deletePrivilege(w http.ResponseWriter, r *http.Request, v viewer) {
	setID := r.PathValue("id")
	qid := r.PathValue("qid")
	if _, _, err := s.requireQuestion(r.Context(), v.Token, setID, qid); err != nil {
		s.fail(w, r, err)
		return
	}
	_, err := s.c.DB.ExecContext(r.Context(), `DELETE FROM privilege_entries WHERE id = $1 AND question_id = $2`,
		r.PathValue("pid"), qid)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) addContact(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	var name, kind string
	var contactID sql.NullString
	var setID string
	err := s.c.DB.QueryRowContext(ctx, `SELECT name, kind, contact_id, set_id FROM people_found WHERE id = $1`, r.PathValue("id")).Scan(&name, &kind, &contactID, &setID)
	if err == sql.ErrNoRows {
		s.fail(w, r, notFound())
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	set, err := s.requireSet(ctx, v.Token, setID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if contactID.Valid {
		writeJSON(w, http.StatusOK, map[string]any{"contact_id": contactID.String, "duplicate": true})
		return
	}
	// Duplicate name check against existing contacts before create.
	existing, err := listAll[coreContact](ctx, s, "/api/v1/contacts", url.Values{"q": {name}}, v.Token)
	if err == nil {
		for _, c := range existing {
			if strings.EqualFold(strings.TrimSpace(c.FullName), strings.TrimSpace(name)) {
				if _, err := s.c.DB.ExecContext(ctx, `UPDATE people_found SET contact_id = $2 WHERE id = $1`, r.PathValue("id"), c.ID); err != nil {
					s.c.Log.Printf("discovery: link duplicate contact: %v", err)
				}
				writeJSON(w, http.StatusOK, map[string]any{"contact_id": c.ID, "duplicate": true})
				return
			}
		}
	}
	body := map[string]any{"kind": kind, "full_name": name}
	if kind == "person" {
		parts := strings.Fields(name)
		if len(parts) >= one+one {
			body = map[string]any{"kind": "person", "given_name": parts[0], "family_name": strings.Join(parts[one:], " ")}
		}
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := s.call(ctx, http.MethodPost, "/api/v1/contacts", v.Token, body, &out); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.call(ctx, http.MethodPost, "/api/v1/matter-parties", v.Token, map[string]any{
		"matter_id": set.MatterID, "contact_id": out.ID, "role": "witness",
	}, nil); err != nil {
		s.c.Log.Printf("discovery: witness party: %v", err)
	}
	if _, err := s.c.DB.ExecContext(ctx, `UPDATE people_found SET contact_id = $2 WHERE id = $1`, r.PathValue("id"), out.ID); err != nil {
		s.c.Log.Printf("discovery: link contact: %v", err)
	}
	s.done(w, r, http.StatusCreated, map[string]any{"contact_id": out.ID})
}

// fillObjection fills a library objection's {{party}} with the client's caption role
// and {{request_noun}} with the item's own kind.
func fillObjection(body, party, itemType string) string {
	if party == "" {
		party = "Responding Party"
	}
	noun := "Request"
	if itemType == "interrogatory" {
		noun = "Interrogatory"
	}
	return strings.NewReplacer("{{party}}", party, "{{request_noun}}", noun).Replace(body)
}
