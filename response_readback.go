package discovery

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// The response working copy. Make the response exports the DOCX into the matter and
// records it here with each answer as the document has it. When the copy changes in
// the editor (file.updated), readBackCopy reads the new version, finds each answer by
// its bookmark, and saves the changed ones as new firm answer versions marked as edited
// in the document. A firm answer saved after the file version is never overwritten.

const (
	copyResponse     = "response"
	copySupplemental = "supplemental"
)

// workingCopy is one response_copies row.
type workingCopy struct {
	ID                string     `json:"id"`
	SetID             string     `json:"set_id"`
	FileID            string     `json:"file_id"`
	Kind              string     `json:"kind"`
	VersionID         string     `json:"version_id"`
	VersionNumber     int        `json:"version_number"`
	VersionAt         *time.Time `json:"version_at"`
	FinalPDFFileID    string     `json:"final_pdf_file_id,omitempty"`
	FinalPDFAt        *time.Time `json:"final_pdf_at,omitempty"`
	FinalPDFVersionID string     `json:"final_pdf_version_id,omitempty"`
	ReadStatus        string     `json:"read_status"`
	ReadMessage       string     `json:"read_message,omitempty"`
	LastReadAt        *time.Time `json:"last_read_at"`
	CreatedBy         string     `json:"created_by"`
	CreatedAt         time.Time  `json:"created_at"`
}

// copyAnswer is one answer's read-back result.
type copyAnswer struct {
	QuestionID string `json:"question_id"`
	Number     string `json:"number"`
	DocText    string `json:"doc_text"`
	Result     string `json:"result"`
	Message    string `json:"message,omitempty"`
}

// The results a read leaves on an answer.
const (
	readUnchanged = "unchanged"
	readSaved     = "saved"
	readKept      = "kept_newer"
	readUnread    = "unread"
)

type rowScanner interface{ Scan(...any) error }

const copyColumns = `id, set_id, file_id, kind, version_id, version_number, version_at, COALESCE(final_pdf_file_id, ''),
       final_pdf_at, final_pdf_version_id, read_status, read_message, last_read_at, created_by, created_at`

func scanCopy(r rowScanner) (workingCopy, error) {
	var c workingCopy
	var vAt, pdfAt, readAt sql.NullTime
	if err := r.Scan(&c.ID, &c.SetID, &c.FileID, &c.Kind, &c.VersionID, &c.VersionNumber, &vAt, &c.FinalPDFFileID,
		&pdfAt, &c.FinalPDFVersionID, &c.ReadStatus, &c.ReadMessage, &readAt, &c.CreatedBy, &c.CreatedAt); err != nil {
		return workingCopy{}, err
	}
	c.VersionAt, c.FinalPDFAt, c.LastReadAt = timePtr(vAt), timePtr(pdfAt), timePtr(readAt)
	return c, nil
}

func timePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

// latestCopy is the set's newest copy of a kind; ok is false when there is none.
func (s *Server) latestCopy(ctx context.Context, setID, kind string) (workingCopy, bool, error) {
	c, err := scanCopy(s.c.DB.QueryRowContext(ctx, `SELECT `+copyColumns+` FROM response_copies
 WHERE set_id = $1 AND kind = $2 ORDER BY created_at DESC, id DESC LIMIT 1`, setID, kind))
	if errors.Is(err, sql.ErrNoRows) {
		return workingCopy{}, false, nil
	}
	return c, err == nil, err
}

func (s *Server) copyAnswers(ctx context.Context, copyID string) ([]copyAnswer, error) {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT a.question_id, a.number, a.doc_text, a.result, a.message
  FROM response_copy_answers a JOIN questions q ON q.id = a.question_id
 WHERE a.copy_id = $1 ORDER BY q.sort_order`, copyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []copyAnswer{}
	for rows.Next() {
		var a copyAnswer
		if err := rows.Scan(&a.QuestionID, &a.Number, &a.DocText, &a.Result, &a.Message); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// coreTime reads a core timestamp; a value it can't read is the zero time.
func coreTime(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// trackWorkingCopy records an export as the set's working copy, with each answer as the
// document has it (read from the bytes just made, so a round trip compares like with
// like).
func (s *Server) trackWorkingCopy(ctx context.Context, tok string, set setRow, fileID, kind, userID string, body []byte) (workingCopy, error) {
	read, err := readDOCX(body)
	if err != nil {
		return workingCopy{}, err
	}
	var ver coreVersion
	if vs, err := s.versions(ctx, tok, fileID); err == nil {
		for _, v := range vs {
			if v.Number > ver.Number {
				ver = v
			}
		}
	}
	now := s.now()
	verAt := coreTime(ver.CreatedAt)
	if verAt.IsZero() {
		verAt = now
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return workingCopy{}, err
	}
	defer tx.Rollback()
	id := s.id()
	if _, err := tx.ExecContext(ctx, `
INSERT INTO response_copies (id, set_id, file_id, kind, version_id, version_number, version_at, read_status, created_by, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,'made',$8,$9,$9)`, id, set.ID, fileID, kind, ver.ID, ver.Number, verAt, userID, now); err != nil {
		return workingCopy{}, err
	}
	for _, q := range set.Questions {
		text, ok := read.Bookmarks[answerBookmark(q.Number)]
		if !ok {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO response_copy_answers (copy_id, question_id, number, doc_text, result, updated_at)
VALUES ($1,$2,$3,$4,'unchanged',$5)`, id, q.ID, q.Number, normalAnswer(text), now); err != nil {
			return workingCopy{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return workingCopy{}, err
	}
	c, _, err := s.latestCopy(ctx, set.ID, kind)
	return c, err
}

// readBackFile reads back every working copy of a file; file.updated calls it. A file
// that is no working copy is left alone.
func (s *Server) readBackFile(ctx context.Context, fileID string) error {
	if fileID == "" || s.c.DB == nil {
		return nil
	}
	var id string
	err := s.c.DB.QueryRowContext(ctx, `SELECT id FROM response_copies WHERE file_id = $1`, fileID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = s.readBackCopy(ctx, "", id, false)
	return err
}

// readBackSummary is what one read did.
type readBackSummary struct {
	CopyID    string       `json:"working_copy_id"`
	Read      bool         `json:"read"`
	VersionID string       `json:"version_id"`
	Saved     int          `json:"saved"`
	Kept      int          `json:"kept_newer"`
	Unread    int          `json:"unread"`
	Answers   []copyAnswer `json:"answers"`
}

// readBackCopy reads the copy's current file version. Unless force is set, a version
// already read is skipped, so a share or category change reads nothing. tok is the
// viewer's token, or empty for the module's service principal (events).
func (s *Server) readBackCopy(ctx context.Context, tok, copyID string, force bool) (readBackSummary, error) {
	sum := readBackSummary{CopyID: copyID}
	var fileID, known string
	if err := s.c.DB.QueryRowContext(ctx, `SELECT file_id, version_id FROM response_copies WHERE id = $1`, copyID).Scan(&fileID, &known); err != nil {
		return sum, err
	}
	f, err := s.getFile(ctx, tok, fileID)
	if err != nil {
		return sum, err
	}
	if f.TrashedAt != nil {
		return sum, nil
	}
	ver, data, err := s.currentVersion(ctx, tok, fileID)
	if err != nil {
		return sum, err
	}
	sum.VersionID = ver.ID
	if ver.ID == known && !force {
		return sum, nil
	}
	now := s.now()
	verAt := coreTime(ver.CreatedAt)
	if verAt.IsZero() {
		verAt = now
	}
	read, perr := readDOCX(data)

	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return sum, err
	}
	defer tx.Rollback()
	c, err := scanCopy(tx.QueryRowContext(ctx, `SELECT `+copyColumns+` FROM response_copies WHERE id = $1 FOR UPDATE`, copyID))
	if err != nil {
		return sum, err
	}
	if !force && (c.VersionID == ver.ID || (c.VersionNumber > zero && ver.Number > zero && ver.Number < c.VersionNumber)) {
		return sum, tx.Commit() // another delivery read this or a newer version first
	}
	if perr != nil {
		failMsg := "This version isn't a DOCX Discovery can read."
		if _, err := tx.ExecContext(ctx, `
UPDATE response_copy_answers SET result = 'unread', message = $2, updated_at = $3 WHERE copy_id = $1`, c.ID, failMsg, now); err != nil {
			return sum, err
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE response_copies SET version_id = $2, version_number = $3, version_at = $4, read_status = 'failed', read_message = $5,
       final_pdf_file_id = CASE WHEN final_pdf_version_id <> '' THEN CASE WHEN final_pdf_version_id = $2 THEN final_pdf_file_id ELSE NULL END WHEN version_id <> $2 THEN NULL ELSE final_pdf_file_id END,
       final_pdf_at = CASE WHEN final_pdf_version_id <> '' THEN CASE WHEN final_pdf_version_id = $2 THEN final_pdf_at ELSE NULL END WHEN version_id <> $2 THEN NULL ELSE final_pdf_at END,
       final_pdf_version_id = CASE WHEN final_pdf_version_id <> '' THEN CASE WHEN final_pdf_version_id = $2 THEN final_pdf_version_id ELSE '' END WHEN version_id <> $2 THEN '' ELSE final_pdf_version_id END,
       last_read_at = $6, updated_at = $6 WHERE id = $1`, c.ID, ver.ID, ver.Number, verAt, failMsg, now); err != nil {
			return sum, err
		}
		return sum, tx.Commit()
	}
	set, err := s.loadSet(ctx, c.SetID)
	if err != nil {
		return sum, err
	}
	prev := map[string]copyAnswer{}
	rows, err := tx.QueryContext(ctx, `SELECT question_id, number, doc_text, result, message FROM response_copy_answers WHERE copy_id = $1`, c.ID)
	if err != nil {
		return sum, err
	}
	for rows.Next() {
		var a copyAnswer
		if err := rows.Scan(&a.QuestionID, &a.Number, &a.DocText, &a.Result, &a.Message); err != nil {
			rows.Close()
			return sum, err
		}
		prev[a.QuestionID] = a
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return sum, err
	}
	editor := ver.SavedBy
	for _, q := range set.Questions {
		a := copyAnswer{QuestionID: q.ID, Number: q.Number}
		old, had := prev[q.ID]
		if c.Kind == copySupplemental && !had {
			continue
		}
		text, found := read.Bookmarks[answerBookmark(q.Number)]
		switch {
		case !found:
			a.DocText, a.Result = old.DocText, readUnread
			a.Message = "Couldn't read back: the answer's place in the document was removed or changed. Copy any edit to the firm answer by hand."
			sum.Unread++
		case had && normalAnswer(text) == old.DocText:
			a.DocText, a.Result = old.DocText, readUnchanged
			if old.Result == readSaved || old.Result == readKept {
				a.Result, a.Message = old.Result, old.Message
			}
		default:
			a.DocText = normalAnswer(text)
			res, msg, err := s.applyDocumentEdit(ctx, tx, c, q, a.DocText, ver, verAt, editor)
			if err != nil {
				return sum, err
			}
			a.Result, a.Message = res, msg
			if res == readSaved {
				sum.Saved++
			} else if res == readKept {
				sum.Kept++
			}
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO response_copy_answers (copy_id, question_id, number, doc_text, result, message, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT (copy_id, question_id) DO UPDATE SET number = $3, doc_text = $4, result = $5, message = $6, updated_at = $7`,
			c.ID, q.ID, q.Number, a.DocText, a.Result, a.Message, now); err != nil {
			return sum, err
		}
		sum.Answers = append(sum.Answers, a)
	}
	msg := ""
	if sum.Unread > zero {
		msg = "Some answers couldn't be read back."
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE response_copies SET version_id = $2, version_number = $3, version_at = $4, read_status = 'read', read_message = $5,
       final_pdf_file_id = CASE WHEN final_pdf_version_id <> '' THEN CASE WHEN final_pdf_version_id = $2 THEN final_pdf_file_id ELSE NULL END WHEN version_id <> $2 THEN NULL ELSE final_pdf_file_id END,
       final_pdf_at = CASE WHEN final_pdf_version_id <> '' THEN CASE WHEN final_pdf_version_id = $2 THEN final_pdf_at ELSE NULL END WHEN version_id <> $2 THEN NULL ELSE final_pdf_at END,
       final_pdf_version_id = CASE WHEN final_pdf_version_id <> '' THEN CASE WHEN final_pdf_version_id = $2 THEN final_pdf_version_id ELSE '' END WHEN version_id <> $2 THEN '' ELSE final_pdf_version_id END,
       last_read_at = $6, updated_at = $6 WHERE id = $1`, c.ID, ver.ID, ver.Number, verAt, msg, now); err != nil {
		return sum, err
	}
	sum.Read = true
	return sum, tx.Commit()
}

// applyDocumentEdit saves one changed answer from the document. A firm answer saved
// after the file version stands, and the edit is reported instead. Earlier read-backs
// of this same working copy do not block a newer version of the document, even if the
// earlier read-back finished after the newer version was saved.
func (s *Server) applyDocumentEdit(ctx context.Context, tx *sql.Tx, c workingCopy, q questionRow, text string, ver coreVersion, verAt time.Time, editor string) (string, string, error) {
	if c.Kind == copySupplemental {
		return s.applySupplementEdit(ctx, tx, c, q, text, verAt)
	}
	// Lock the question row (the same lock postFirmAnswer and saveFirmAnswer take) so
	// reading the latest answer and inserting the next version serialize with manual edits.
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM questions WHERE id = $1 FOR UPDATE`, q.ID); err != nil {
		return "", "", err
	}
	var latest, srcKind, srcFileID string
	var srcVerNum int
	var latestAt sql.NullTime
	err := tx.QueryRowContext(ctx, `
SELECT f.answer_text, f.created_at,
       COALESCE(s.source, ''), COALESCE(s.file_id, ''), COALESCE(s.file_version_number, 0)
  FROM firm_answers f
  LEFT JOIN response_answer_sources s ON s.firm_answer_id = f.id
 WHERE f.question_id = $1
 ORDER BY f.version_number DESC LIMIT 1`, q.ID).Scan(&latest, &latestAt, &srcKind, &srcFileID, &srcVerNum)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", "", err
	}
	fromSameDoc := srcKind == "document" && srcFileID == c.FileID
	if latestAt.Valid {
		if fromSameDoc {
			if srcVerNum > zero && ver.Number > zero && srcVerNum > ver.Number {
				return readKept, "A firm answer was saved after this version of the document, so the document's edit was not loaded.", nil
			}
		} else if latestAt.Time.After(verAt) {
			return readKept, "A firm answer was saved after this version of the document, so the document's edit was not loaded.", nil
		}
	}
	if latestAt.Valid && normalAnswer(latest) == text {
		return readUnchanged, "", nil
	}
	id, err := s.insertFirmAnswer(ctx, tx, q.ID, text, editor, c.CreatedBy)
	if err != nil {
		return "", "", err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO response_answer_sources (firm_answer_id, source, file_id, file_version_id, file_version_number, edited_by, created_at)
VALUES ($1,'document',$2,$3,$4,$5,$6)`, id, c.FileID, ver.ID, ver.Number, editor, s.now()); err != nil {
		return "", "", err
	}
	return readSaved, "Saved as a new firm answer, edited in the document.", nil
}

// applySupplementEdit puts an edit to a supplemental copy into the firm's version of the
// question's supplement. A manual edit saved after the file version stands, and a
// question with several supplements is left for review.
func (s *Server) applySupplementEdit(ctx context.Context, tx *sql.Tx, c workingCopy, q questionRow, text string, verAt time.Time) (string, string, error) {
	type supRow struct {
		id        string
		firmText  sql.NullString
		updatedAt sql.NullTime
	}
	var sups []supRow
	rows, err := tx.QueryContext(ctx, `
SELECT id, firm_text, firm_text_updated_at
  FROM supplements WHERE set_id = $1 AND question_id = $2 FOR UPDATE`, c.SetID, q.ID)
	if err != nil {
		return "", "", err
	}
	for rows.Next() {
		var sr supRow
		if err := rows.Scan(&sr.id, &sr.firmText, &sr.updatedAt); err != nil {
			rows.Close()
			return "", "", err
		}
		sups = append(sups, sr)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", "", err
	}
	if len(sups) != one {
		return readUnread, "Couldn't read back: this request has more than one supplement. Edit each one on the supplements list.", nil
	}
	sr := sups[zero]
	if sr.updatedAt.Valid && sr.updatedAt.Time.After(verAt) {
		return readKept, "A firm supplement edit was saved after this version of the document, so the document's edit was not loaded.", nil
	}
	if sr.firmText.Valid && normalAnswer(sr.firmText.String) == text {
		return readUnchanged, "", nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE supplements SET firm_text = $2 WHERE id = $1`, sr.id, text); err != nil {
		return "", "", err
	}
	return readSaved, "Saved as the firm's version of the supplement, edited in the document.", nil
}

// insertFirmAnswer adds the next firm answer version. by is who saved it; when by isn't
// a firm user the core knows (a service save), fallback is recorded instead.
func (s *Server) insertFirmAnswer(ctx context.Context, tx *sql.Tx, qid, text, by, fallback string) (string, error) {
	id := s.id()
	if by == "" {
		by = fallback
	}
	insert := func(author string) error {
		if _, err := tx.ExecContext(ctx, `SAVEPOINT firm_answer`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO firm_answers (id, question_id, version_number, answer_text, authored_by, created_at)
SELECT $1, $2, COALESCE(MAX(version_number),0)+1, $3, $4, $5 FROM firm_answers WHERE question_id = $2`, id, qid, text, author, s.now())
		if err != nil {
			_, _ = tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT firm_answer`)
			return err
		}
		_, err = tx.ExecContext(ctx, `RELEASE SAVEPOINT firm_answer`)
		return err
	}
	err := insert(by)
	var pg *pgconn.PgError
	if err != nil && by != fallback && errors.As(err, &pg) && pg.Code == foreignKeyViolation {
		err = insert(fallback)
	}
	return id, err
}

// foreignKeyViolation is Postgres's SQLSTATE for a reference to a missing row.
const foreignKeyViolation = "23503"

// sourceLabel is how the history names where a firm answer version came from.
func sourceLabel(source string) string {
	switch source {
	case "document":
		return "Edited in the document"
	case "imported":
		return "Imported from a prior response"
	}
	return "Saved in firm review"
}
