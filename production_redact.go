package discovery

import (
	"bytes"
	"context"
	"database/sql"
	"net/http"
	"strings"
	"time"
)

// Redaction before production (slice H). Staff redact in the PDF module, save the result
// as a new file on the matter, and choose that file here as the redacted copy. The
// original is never changed. A production or an exhibit stamp uses the newest copy in
// place of the original, and a file marked Needs redaction never goes out without one.

// needsRedaction reports which of the files are marked Needs redaction. The mark belongs
// to the file, so it holds when the file moves to another matter.
func (s *Server) needsRedaction(ctx context.Context, fileIDs []string) (map[string]bool, error) {
	return s.fileIDSet(ctx, `SELECT file_id FROM redaction_marks WHERE file_id = ANY($1::text[])`, fileIDs)
}

// privilegedFiles reports which of the files are marked Privileged.
func (s *Server) privilegedFiles(ctx context.Context, fileIDs []string) (map[string]bool, error) {
	return s.fileIDSet(ctx, `SELECT file_id FROM file_producibility WHERE status = 'privileged' AND file_id = ANY($1::text[])`, fileIDs)
}

// fileIDSet is the file ids a query over fileIDs returns.
func (s *Server) fileIDSet(ctx context.Context, query string, fileIDs []string) (map[string]bool, error) {
	out := map[string]bool{}
	rows, err := s.c.DB.QueryContext(ctx, query, textArrayValue(fileIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// markNeedsRedaction is POST /api/matters/{matter_id}/files/{file_id}/needs-redaction.
func (s *Server) markNeedsRedaction(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	fileID := r.PathValue("file_id")
	if _, err := s.requireFileOnMatter(ctx, v.Token, r.PathValue("matter_id"), fileID); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.c.DB.ExecContext(ctx, `
INSERT INTO redaction_marks (file_id, marked_by, marked_at) VALUES ($1,$2,$3)
ON CONFLICT (file_id) DO NOTHING`, fileID, v.UserID, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"file_id": fileID, "needs_redaction": true})
}

// clearNeedsRedaction is POST /api/matters/{matter_id}/files/{file_id}/needs-redaction/remove.
func (s *Server) clearNeedsRedaction(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	fileID := r.PathValue("file_id")
	if _, err := s.requireFileOnMatter(ctx, v.Token, r.PathValue("matter_id"), fileID); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.c.DB.ExecContext(ctx, `DELETE FROM redaction_marks WHERE file_id = $1`, fileID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"file_id": fileID, "needs_redaction": false})
}

// chooseRedactedCopyInput is the body chooseRedactedCopy reads.
type chooseRedactedCopyInput struct {
	RedactedFileID string `json:"redacted_file_id"`
}

// pdfHeaderWindow is how far into a file its PDF header may start.
var pdfHeaderWindow = one << 10

func looksLikePDF(b []byte) bool {
	return bytes.Contains(b[:min(len(b), pdfHeaderWindow)], []byte("%PDF-"))
}

// chooseRedactedCopy is POST /api/matters/{matter_id}/files/{file_id}/redacted-copy: the
// person names the file on the same matter that is the redacted copy of file_id. Discovery
// doesn't check how well it was redacted. The Needs redaction mark stays as it is.
func (s *Server) chooseRedactedCopy(w http.ResponseWriter, r *http.Request, v viewer) {
	var in chooseRedactedCopyInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	matterID, fileID := r.PathValue("matter_id"), r.PathValue("file_id")
	original, err := s.requireFileOnMatter(ctx, v.Token, matterID, fileID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	copyID := strings.TrimSpace(in.RedactedFileID)
	if copyID == "" {
		s.fail(w, r, unprocessable("choose the redacted copy", nil))
		return
	}
	if copyID == fileID {
		s.fail(w, r, unprocessable("The redacted copy must be a different file from the original.", nil))
		return
	}
	cp, err := s.requireFileOnMatter(ctx, v.Token, matterID, copyID)
	if err != nil {
		s.fail(w, r, unprocessable("Choose a file on this matter that you can open.", nil))
		return
	}
	if cp.TrashedAt != nil {
		s.fail(w, r, unprocessable("That file is in the trash. Restore it or choose another.", nil))
		return
	}
	privileged, err := s.privilegedFiles(ctx, []string{fileID, copyID})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if privileged[fileID] {
		s.fail(w, r, unprocessable("This file is marked Privileged, so it doesn't go out and takes no redacted copy.", nil))
		return
	}
	if privileged[copyID] {
		s.fail(w, r, unprocessable("That file is marked Privileged, so it can't go out as a redacted copy.", nil))
		return
	}
	data, err := s.downloadFileBytes(ctx, v.Token, copyID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !looksLikePDF(data) {
		s.fail(w, r, unprocessable("The redacted copy must be a PDF.", nil))
		return
	}
	id := s.id()
	if _, err := s.c.DB.ExecContext(ctx, `
INSERT INTO redacted_copies (id, matter_id, file_id, redacted_file_id, request_id, created_by, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, matterID, fileID, copyID, s.id(), v.UserID, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.writeEvent(ctx, v.Token, "discovery.file_redacted", matterID, "Chose the redacted copy of "+original.Name); err != nil {
		s.c.Log.Printf("discovery: writeEvent file_redacted: %v", err)
	}
	s.done(w, r, http.StatusCreated, map[string]any{"id": id, "file_id": fileID, "redacted_file_id": copyID, "name": cp.Name})
}

// copyChooser is the form that picks one file's redacted copy.
type copyChooser struct {
	FileID  string
	Name    string
	Choices []fileChoice
}

// newCopyChooser is the chooser for fileID when it is one of the listed files and isn't
// privileged, or nil. It offers the matter's other PDFs, without the privileged ones.
func (s *Server) newCopyChooser(ctx context.Context, listed []producedFile, fileID string, choices []fileChoice) (*copyChooser, error) {
	var ch *copyChooser
	for _, f := range listed {
		if f.FileID == fileID && f.Producibility != "privileged" {
			ch = &copyChooser{FileID: f.FileID, Name: f.Name}
			break
		}
	}
	if ch == nil {
		return nil, nil
	}
	ids := make([]string, zero, len(choices))
	for _, c := range choices {
		ids = append(ids, c.ID)
	}
	privileged, err := s.privilegedFiles(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, c := range choices {
		if c.ID != fileID && !privileged[c.ID] && strings.HasSuffix(strings.ToLower(c.Name), ".pdf") {
			ch.Choices = append(ch.Choices, c)
		}
	}
	return ch, nil
}

// What a production sends for a file.
const (
	outOriginal = "original"
	outRedacted = "redacted_copy"
	outBlocked  = "needs_redaction"
)

// setGoesOut fills what a production would send for f, by the rules productionSources
// applies. A chosen copy that is gone blocks the file, so it asks for a copy again. A
// privileged file is withheld, so it gets nothing.
func (ff fileFacts) setGoesOut(ctx context.Context, cache *fileCache, matterID string, f *producedFile) {
	f.NeedsRedaction = ff.needsRedaction[f.FileID]
	if f.Producibility == "privileged" {
		return
	}
	c, chosen := ff.redacted[f.FileID]
	switch {
	case chosen:
		f.GoesOut = outBlocked
		if cf, ok := cache.get(ctx, matterID, c.RedactedFileID); ok && ff.marks[c.RedactedFileID] != "privileged" {
			f.GoesOut, f.RedactedFileName = outRedacted, cf.Name
		}
	case f.NeedsRedaction:
		f.GoesOut = outBlocked
	default:
		f.GoesOut = outOriginal
	}
}

// GoesOutWord is what a production would send, in words.
func (f producedFile) GoesOutWord() string {
	switch f.GoesOut {
	case outRedacted:
		return "Redacted copy goes out: " + f.RedactedFileName
	case outBlocked:
		return "Needs redaction: choose the redacted copy"
	case outOriginal:
		return "Original goes out"
	}
	return ""
}

// redactedCopy is one chosen redacted copy.
type redactedCopy struct {
	ID             string `json:"id"`
	FileID         string `json:"file_id"`
	RedactedFileID string `json:"redacted_file_id"`
	CreatedAt      string `json:"created_at"`
}

// newestRedactions is each file's newest redacted copy on the matter, by original id.
func (s *Server) newestRedactions(ctx context.Context, matterID string) (map[string]redactedCopy, error) {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT DISTINCT ON (file_id) id, file_id, redacted_file_id, created_at
  FROM redacted_copies WHERE matter_id = $1 ORDER BY file_id, created_at DESC, id DESC`, matterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]redactedCopy{}
	for rows.Next() {
		var c redactedCopy
		var at sql.NullTime
		if err := rows.Scan(&c.ID, &c.FileID, &c.RedactedFileID, &at); err != nil {
			return nil, err
		}
		if at.Valid {
			c.CreatedAt = at.Time.UTC().Format(time.RFC3339)
		}
		out[c.FileID] = c
	}
	return out, rows.Err()
}

// listRedactedCopies is GET /api/matters/{matter_id}/redacted-copies: every copy, newest first.
func (s *Server) listRedactedCopies(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if _, err := s.requireMatter(r.Context(), v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	page := parseListPage(r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
	rows, err := s.c.DB.QueryContext(r.Context(), `
SELECT id, file_id, redacted_file_id, created_at FROM redacted_copies WHERE matter_id = $1
 ORDER BY created_at DESC, id DESC LIMIT $2 OFFSET $3`, matterID, page.Limit, page.Offset)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer rows.Close()
	out := []redactedCopy{}
	for rows.Next() {
		var c redactedCopy
		var at sql.NullTime
		if err := rows.Scan(&c.ID, &c.FileID, &c.RedactedFileID, &at); err != nil {
			s.fail(w, r, err)
			return
		}
		if at.Valid {
			c.CreatedAt = at.Time.UTC().Format(time.RFC3339)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

// fileName is a file's name for a refusal, as the viewer may see it.
func (s *Server) fileName(ctx context.Context, tok, fileID string) string {
	f, err := s.getFile(ctx, tok, fileID)
	if err != nil {
		return "a file you can't open"
	}
	return f.Name
}

// productionSources maps each file to the file that is stamped and sent: its newest
// redacted copy, or the file itself. Productions and exhibits both use it. It refuses all
// the files when any is marked Needs redaction and has no copy, naming each one, and when
// a copy was trashed, moved off the matter or marked Privileged, so an unredacted original
// never goes out without anyone knowing. It also reports which chosen redacted copies are
// attorney-only so stamped copies keep it.
func (s *Server) productionSources(ctx context.Context, tok, matterID string, fileIDs []string) (map[string]string, map[string]bool, error) {
	copies, err := s.newestRedactions(ctx, matterID)
	if err != nil {
		return nil, nil, err
	}
	marked, err := s.needsRedaction(ctx, fileIDs)
	if err != nil {
		return nil, nil, err
	}
	var names, copyIDs []string
	var blocked []map[string]string
	for _, fid := range uniqueIDs(fileIDs) {
		if c, ok := copies[fid]; ok {
			copyIDs = append(copyIDs, c.RedactedFileID)
			continue
		}
		if !marked[fid] {
			continue
		}
		name := s.fileName(ctx, tok, fid)
		names = append(names, name)
		blocked = append(blocked, map[string]string{"file_id": fid, "name": name})
	}
	if len(blocked) > zero {
		return nil, nil, unprocessable("Marked Needs redaction with no redacted copy: "+strings.Join(names, ", ")+". Choose the redacted copy of each file, then try again.",
			map[string]any{"files": blocked})
	}
	privileged, err := s.privilegedFiles(ctx, copyIDs)
	if err != nil {
		return nil, nil, err
	}
	out := make(map[string]string, len(fileIDs))
	restricted := make(map[string]bool, len(fileIDs))
	for _, fid := range fileIDs {
		c, ok := copies[fid]
		if !ok {
			out[fid] = fid
			continue
		}
		f, err := s.getFile(ctx, tok, c.RedactedFileID)
		if err != nil || f.TrashedAt != nil || f.matter() != matterID {
			return nil, nil, unprocessable("The redacted copy of "+s.fileName(ctx, tok, fid)+" is gone. Choose its redacted copy again.", map[string]any{"file_id": fid})
		}
		if privileged[c.RedactedFileID] {
			return nil, nil, unprocessable("The redacted copy of "+s.fileName(ctx, tok, fid)+" is marked Privileged. Choose another redacted copy.", map[string]any{"file_id": fid})
		}
		out[fid] = c.RedactedFileID
		if f.AttorneyOnly {
			restricted[fid] = true
		}
	}
	return out, restricted, nil
}
