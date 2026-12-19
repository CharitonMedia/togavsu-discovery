package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

// clientMay keeps a client to the sets that are theirs to answer: requests received that
// the firm has shared. Anything else reads as not found, so nothing leaks.
func clientMay(v viewer, set setRow) error {
	if v.firm() {
		return nil
	}
	if set.Direction != "requests_received" || !set.SharedAt.Valid {
		return notFound()
	}
	return nil
}

// requireClientSet is requireSet plus clientMay.
func (s *Server) requireClientSet(ctx context.Context, v viewer, setID string) (setRow, error) {
	set, err := s.requireSet(ctx, v.Token, setID)
	if err != nil {
		return setRow{}, err
	}
	if err := clientMay(v, set); err != nil {
		return setRow{}, err
	}
	return set, nil
}

// canSupplement: the duty to supplement opens once the client submitted and the firm
// marked the response served. A supplement never touches the original answer.
func canSupplement(set setRow) bool {
	return set.Direction == "requests_received" && set.SubmittedAt.Valid && set.ServedAt.Valid
}

// answerFile is one document attached to an answer or a supplement.
type answerFile struct {
	FileID string `json:"file_id"`
	Name   string `json:"name"`
}

// parseAnswerFiles reads an answer's file list: file ids, or objects with file_id.
func parseAnswerFiles(raw json.RawMessage) ([]answerFile, error) {
	if len(raw) == zero || string(raw) == "null" {
		return nil, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, unprocessable("files must be a list of file ids", nil)
	}
	out := make([]answerFile, zero, len(items))
	seen := map[string]bool{}
	for _, it := range items {
		var f answerFile
		var id string
		if json.Unmarshal(it, &id) == nil {
			f.FileID = id
		} else if err := json.Unmarshal(it, &f); err != nil {
			return nil, unprocessable("files must be a list of file ids", nil)
		}
		f.FileID = strings.TrimSpace(f.FileID)
		if f.FileID == "" {
			return nil, unprocessable("each file needs a file_id", nil)
		}
		if !seen[f.FileID] {
			seen[f.FileID] = true
			out = append(out, f)
		}
	}
	return out, nil
}

// checkAnswerFiles confirms each file is on the set's matter and visible to the viewer,
// takes its name from the core, and enters it for producibility review as unreviewed.
func (s *Server) checkAnswerFiles(ctx context.Context, tok, matterID string, files []answerFile) ([]answerFile, error) {
	for i, f := range files {
		cf, err := s.requireFileOnMatter(ctx, tok, matterID, f.FileID)
		if err != nil {
			return nil, unprocessable("a file is not on this matter", map[string]any{"file_id": f.FileID})
		}
		files[i].Name = cf.Name
		if err := s.enterUnreviewed(ctx, matterID, f.FileID); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// enterUnreviewed lists a client's upload for review without changing a mark staff made.
func (s *Server) enterUnreviewed(ctx context.Context, matterID, fileID string) error {
	_, err := s.c.DB.ExecContext(ctx, `
INSERT INTO file_producibility (file_id, matter_id, status, updated_at)
VALUES ($1,$2,'unreviewed',$3) ON CONFLICT (file_id) DO NOTHING`, fileID, matterID, s.now())
	return err
}

// uploadAnswerFile takes one document for a question, publishes it on the matter as the
// viewer (a client's upload stays shared with them), and lists it for review. Before
// submit it joins the answer; after service it waits for a supplement.
func (s *Server) uploadAnswerFile(w http.ResponseWriter, r *http.Request, v viewer) {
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
	supplement := r.URL.Query().Get("supplement") == "1"
	if supplement && !canSupplement(set) {
		s.fail(w, r, conflict("supplements open after the answers are submitted and the response is served"))
		return
	}
	if !supplement && q.AnswerState == "locked" {
		s.fail(w, r, conflict("the answer is locked and cannot be changed"))
		return
	}
	mb, err := s.intSetting(ctx, "upload_max_mb")
	if err != nil || mb < one {
		mb = fallbackUploadMB
	}
	name, media, data, err := readUpload(w, r, int64(mb)<<megabyteShift)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			err = &inputError{Status: http.StatusRequestEntityTooLarge, Code: "too_large",
				Msg: "The file is larger than the upload limit.", Extra: map[string]any{"limit_mb": mb}}
		}
		s.fail(w, r, err)
		return
	}
	f, err := s.publishAnswerUpload(ctx, v.Token, set.MatterID, name, media, data)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.enterUnreviewed(ctx, set.MatterID, f.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	at, err := s.recordClientUpload(ctx, set.ID, q.ID, f.ID, f.Name, supplement, v.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := map[string]any{"file_id": f.ID, "name": f.Name, "uploaded_at": at.UTC().Format(time.RFC3339)}
	if !supplement {
		files, err := s.answerFiles(ctx, q.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		files = append(files, answerFile{FileID: f.ID, Name: f.Name})
		raw, _ := json.Marshal(files)
		res, err := s.saveClientAnswer(ctx, set.ID, q.ID, q.ClientAnswer, raw, v.UserID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		out["changed"] = res.Changed
	}
	s.done(w, r, http.StatusCreated, out)
}

// readUpload reads one file: the "file" part of a multipart form, or the raw body
// named by ?name=. It reads at most limit bytes.
func readUpload(w http.ResponseWriter, r *http.Request, limit int64) (name, media string, data []byte, err error) {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct == "multipart/form-data" {
		mr, err := r.MultipartReader()
		if err != nil {
			return "", "", nil, unprocessable("the form could not be read", nil)
		}
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				return "", "", nil, unprocessable("the form has no file", nil)
			}
			if err != nil {
				return "", "", nil, err
			}
			if part.FormName() != "file" {
				continue
			}
			name = part.FileName()
			media, _, _ = mime.ParseMediaType(part.Header.Get("Content-Type"))
			data, err = io.ReadAll(part)
			if err != nil {
				return "", "", nil, err
			}
			break
		}
	} else {
		name, media = r.URL.Query().Get("name"), ct
		if data, err = io.ReadAll(r.Body); err != nil {
			return "", "", nil, err
		}
	}
	name = path.Base(strings.TrimSpace(strings.ReplaceAll(name, "\\", "/")))
	if name == "" || name == "." || name == "/" {
		return "", "", nil, unprocessable("the file needs a name", nil)
	}
	if len(data) == zero {
		return "", "", nil, unprocessable("the file is empty", nil)
	}
	if media == "" || media == "application/json" || strings.HasPrefix(media, "multipart/") {
		media = mime.TypeByExtension(path.Ext(name))
		if i := strings.IndexByte(media, ';'); i >= zero {
			media = media[:i]
		}
		if media == "" {
			media = "application/octet-stream"
		}
	}
	return name, media, data, nil
}

// publishAnswerUpload publishes a client document on the matter. It is never
// attorney-only, so the client keeps seeing what they sent.
func (s *Server) publishAnswerUpload(ctx context.Context, tok, matterID, name, media string, data []byte) (coreFile, error) {
	up, err := s.stageUpload(ctx, tok, name, media, matterID, false, data)
	if err != nil {
		return coreFile{}, err
	}
	var f coreFile
	err = s.call(ctx, http.MethodPost, "/api/v1/files", tok, map[string]any{"upload_id": up, "name": name, "matter_id": matterID}, &f)
	return f, err
}

func (s *Server) answerFiles(ctx context.Context, qid string) ([]answerFile, error) {
	var raw []byte
	if err := s.c.DB.QueryRowContext(ctx, `SELECT client_answer_files FROM questions WHERE id = $1`, qid).Scan(&raw); err != nil {
		return nil, err
	}
	var files []answerFile
	if len(raw) > zero {
		_ = json.Unmarshal(raw, &files)
	}
	return files, nil
}

type supplementRow struct {
	ID         string       `json:"id"`
	QuestionID string       `json:"question_id"`
	Number     string       `json:"number"`
	Text       string       `json:"answer_text"`
	Files      []answerFile `json:"answer_files"`
	FirmText   *string      `json:"firm_text"`
	FirmNotes  string       `json:"firm_notes,omitempty"`
	ReviewedAt *string      `json:"reviewed_at"`
	CreatedAt  string       `json:"created_at"`
}

func (s *Server) loadSupplements(ctx context.Context, setID string, firm bool) ([]supplementRow, error) {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT sp.id, sp.question_id, q.number, sp.answer_text, sp.answer_files, sp.firm_text, sp.firm_notes, sp.reviewed_at, sp.created_at
  FROM supplements sp JOIN questions q ON q.id = sp.question_id
 WHERE sp.set_id = $1 ORDER BY q.sort_order, sp.created_at`, setID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []supplementRow{}
	for rows.Next() {
		var sp supplementRow
		var files []byte
		var firmText sql.NullString
		var reviewed sql.NullTime
		var created sql.NullTime
		if err := rows.Scan(&sp.ID, &sp.QuestionID, &sp.Number, &sp.Text, &files, &firmText, &sp.FirmNotes, &reviewed, &created); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(files, &sp.Files)
		if firm {
			if firmText.Valid {
				sp.FirmText = &firmText.String
			}
			if reviewed.Valid {
				at := reviewed.Time.UTC().Format("2006-01-02T15:04:05Z")
				sp.ReviewedAt = &at
			}
		} else {
			sp.FirmNotes = ""
		}
		sp.CreatedAt = created.Time.UTC().Format("2006-01-02T15:04:05Z")
		out = append(out, sp)
	}
	return out, rows.Err()
}

func (s *Server) listSupplements(w http.ResponseWriter, r *http.Request, v viewer) {
	set, err := s.requireClientSet(r.Context(), v, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.loadSupplements(r.Context(), set.ID, v.firm())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out, "can_supplement": canSupplement(set)})
}

// addSupplementInput is the body addSupplement reads.
type addSupplementInput struct {
	QuestionID string          `json:"question_id"`
	Text       string          `json:"answer_text"`
	Files      json.RawMessage `json:"files" items:"string"`
}

// addSupplement records a client's supplemental answer to one question, flags it for
// review and notifies the list. The original answer is never changed.
func (s *Server) addSupplement(w http.ResponseWriter, r *http.Request, v viewer) {
	var in addSupplementInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	set, q, err := s.requireQuestion(ctx, v.Token, r.PathValue("id"), in.QuestionID)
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
	if !canSupplement(set) {
		s.fail(w, r, conflict("supplements open after the answers are submitted and the response is served"))
		return
	}
	files, err := parseAnswerFiles(in.Files)
	if err == nil {
		files, err = s.checkAnswerFiles(ctx, v.Token, set.MatterID, files)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	text := strings.TrimSpace(in.Text)
	if text == "" && len(files) == zero {
		s.fail(w, r, unprocessable("a supplement needs text or a file", nil))
		return
	}
	if files == nil {
		files = []answerFile{}
	}
	raw, _ := json.Marshal(files)
	id := s.id()
	by := v.UserID
	if by == "" {
		by = "client"
	}
	if _, err := s.c.DB.ExecContext(ctx, `
INSERT INTO supplements (id, set_id, question_id, answer_text, answer_files, created_by, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, set.ID, q.ID, text, raw, by, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.notifySet(ctx, set.MatterID, set.ID, ".client_supplement", "Client supplemented a discovery answer"); err != nil {
		s.logf("discovery: notify supplement: %v", err)
	}
	s.done(w, r, http.StatusCreated, map[string]any{"id": id, "question_id": q.ID, "answer_text": text, "answer_files": files})
}

// patchSupplementInput is the body patchSupplement reads.
type patchSupplementInput struct {
	FirmText  *string `json:"firm_text"`
	FirmNotes *string `json:"firm_notes"`
	Reviewed  bool    `json:"reviewed"`
}

// patchSupplement is the firm's review: notes, the firm's version, and Mark reviewed,
// which clears the supplement flag. The client's text is never changed.
func (s *Server) patchSupplement(w http.ResponseWriter, r *http.Request, v viewer) {
	var in patchSupplementInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if in.FirmText == nil && in.FirmNotes == nil && !in.Reviewed {
		s.fail(w, r, unprocessable("nothing to change", nil))
		return
	}
	now := s.now()
	res, err := s.c.DB.ExecContext(ctx, `
UPDATE supplements SET
  firm_text = CASE WHEN $3 THEN NULLIF(btrim($4), '') ELSE firm_text END,
  firm_notes = CASE WHEN $5 THEN $6 ELSE firm_notes END,
  reviewed_at = CASE WHEN $7 THEN COALESCE(reviewed_at, $8) ELSE reviewed_at END,
  reviewed_by = CASE WHEN $7 THEN COALESCE(reviewed_by, $9) ELSE reviewed_by END
 WHERE id = $1 AND set_id = $2`,
		r.PathValue("sid"), set.ID, in.FirmText != nil, deref(in.FirmText), in.FirmNotes != nil, deref(in.FirmNotes), in.Reviewed, now, v.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == int64(zero) {
		s.fail(w, r, notFound())
		return
	}
	out, err := s.loadSupplements(ctx, set.ID, true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, sp := range out {
		if sp.ID == r.PathValue("sid") {
			s.done(w, r, http.StatusOK, sp)
			return
		}
	}
	s.fail(w, r, notFound())
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// filesProduced is the answer line for an upload-only answer.
func filesProduced(files []answerFile) string {
	var names []string
	for _, f := range files {
		if n := strings.TrimSpace(f.Name); n != "" {
			names = append(names, n)
		}
	}
	if len(names) == zero {
		return ""
	}
	return "Documents produced: " + strings.Join(names, ", ") + "."
}

// clientQuestion is one question as the client answer flow shows it: the question text,
// the client's answer and files, and the answer check. Firm review notes, objections and
// hints stay out.
type clientQuestion struct {
	ID                string       `json:"id"`
	Number            string       `json:"number"`
	ExactText         string       `json:"exact_text"`
	PlainText         string       `json:"plain_text"`
	SubParts          []string     `json:"sub_parts"`
	AnswerType        string       `json:"answer_type"`
	Answer            string       `json:"answer"`
	AnswerFiles       []answerFile `json:"answer_files"`
	AnswerState       string       `json:"answer_state"`
	ValidationStatus  string       `json:"validation_status"`
	ValidationMessage string       `json:"validation_message"`
	ValidationMissing string       `json:"validation_missing"`
	portalQuestionFields
}

// clientSetView is the client answer flow page as JSON, so a client's agent reads the
// same questions the client page shows before it saves answers and submits.
func (s *Server) clientSetView(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireClientSet(ctx, v, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	extra, err := s.loadPortalExtras(ctx, set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	qs := make([]clientQuestion, zero, len(set.Questions))
	for _, q := range set.Questions {
		files, err := s.answerFiles(ctx, q.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if files == nil {
			files = []answerFile{}
		}
		sub := q.SubParts
		if sub == nil {
			sub = []string{}
		}
		qs = append(qs, clientQuestion{ID: q.ID, Number: q.Number, ExactText: q.ExactText, PlainText: q.PlainText, SubParts: sub,
			AnswerType: q.AnswerType, Answer: q.ClientAnswer, AnswerFiles: files, AnswerState: q.AnswerState,
			ValidationStatus: q.ValidationStatus, ValidationMessage: q.ValidationMessage, ValidationMissing: q.ValidationMissing,
			portalQuestionFields: extra.fields(q)})
	}
	out := map[string]any{"id": set.ID, "title": set.Title, "status": set.Status, "submitted": set.SubmittedAt.Valid,
		"can_supplement": canSupplement(set), "questions": qs}
	if set.ResponseDeadline.Valid {
		out["response_deadline"] = set.ResponseDeadline.Time.Format("2006-01-02")
	}
	due, err := s.clientDueDate(ctx, set.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if due != "" {
		out["client_due_date"] = due
	}
	writeJSON(w, http.StatusOK, out)
}
