package discovery

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"time"
)

// Redaction before production (slice H). The PDF module (togavsu-pdf) makes the redacted
// copy through the core-brokered contract pdf.redact.v1 (docs/contracts/pdf.redact.v1.md).
// The copy is a new core file; the original is never changed. Discovery records the copy
// and a production stamps the newest copy in place of the original.

// redactContract is the contract discovery consumes for redaction.
const redactContract = "pdf.redact.v1"

// redactUnavailableText is what staff read when no PDF module is linked.
const redactUnavailableText = "Redaction needs the PDF module (togavsu-pdf) installed and linked to Discovery. An admin can install it and link it on the Modules page."

func redactUnavailable() error {
	return &inputError{Status: http.StatusConflict, Code: "redaction_unavailable", Msg: redactUnavailableText}
}

// redactionUnavailable reports whether a core answer means no provider can be reached:
// none linked, the contracts:call scope not approved, or a provider without the
// operation.
func redactionUnavailable(err error) bool {
	var ce *coreError
	if !errors.As(err, &ce) {
		return false
	}
	switch ce.Code {
	case "contract_unlinked", "scope_denied":
		return true
	}
	return ce.Status == http.StatusForbidden || ce.Status == http.StatusNotFound
}

// redactionAvailable asks the core whether a provider of pdf.redact.v1 is linked to
// Discovery. Any refusal reads as not available.
func (s *Server) redactionAvailable(ctx context.Context) bool {
	var out struct {
		Data []string `json:"data"`
	}
	if err := s.call(ctx, http.MethodGet, "/api/v1/modules/contracts/"+url.PathEscape(redactContract)+"/providers", "", nil, &out); err != nil {
		return false
	}
	return len(out.Data) > zero
}

// contractReply is the shared contract envelope (docs/contracts/README.md).
type contractReply struct {
	OK     bool `json:"ok"`
	Result struct {
		FileID string `json:"file_id"`
	} `json:"result"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// requestRedaction calls pdf.redact.v1 redact for one file with the viewer's context
// token and returns the redacted copy's file id.
func (s *Server) requestRedaction(ctx context.Context, tok, requestID, matterID, fileID string) (string, error) {
	body := map[string]any{"request_id": requestID, "input": map[string]any{"file_id": fileID, "matter_id": matterID}}
	var out contractReply
	err := s.call(ctx, http.MethodPost, "/api/v1/modules/contracts/"+url.PathEscape(redactContract)+"/redact", tok, body, &out)
	if redactionUnavailable(err) {
		return "", redactUnavailable()
	}
	if err != nil {
		return "", err
	}
	if !out.OK {
		msg := out.Error.Message
		if msg == "" {
			msg = "The PDF module could not make a redacted copy."
		}
		return "", &inputError{Status: http.StatusUnprocessableEntity, Code: "redaction_failed", Msg: msg, Extra: map[string]any{"provider_code": out.Error.Code}}
	}
	if out.Result.FileID == "" || out.Result.FileID == fileID {
		return "", &inputError{Status: http.StatusBadGateway, Code: "redaction_failed", Msg: "The PDF module did not return a new redacted copy."}
	}
	return out.Result.FileID, nil
}

// redactFile is POST /api/matters/{matter_id}/files/{file_id}/redact.
func (s *Server) redactFile(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	matterID, fileID := r.PathValue("matter_id"), r.PathValue("file_id")
	if _, err := s.requireFileOnMatter(ctx, v.Token, matterID, fileID); err != nil {
		s.fail(w, r, err)
		return
	}
	requestID := s.id()
	copyID, err := s.requestRedaction(ctx, v.Token, requestID, matterID, fileID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The copy must be a live file on the same matter that this viewer can open.
	f, err := s.requireFileOnMatter(ctx, v.Token, matterID, copyID)
	if err != nil || f.TrashedAt != nil {
		s.fail(w, r, &inputError{Status: http.StatusBadGateway, Code: "redaction_failed", Msg: "The redacted copy is not on this matter."})
		return
	}
	id := s.id()
	if _, err := s.c.DB.ExecContext(ctx, `
INSERT INTO redacted_copies (id, matter_id, file_id, redacted_file_id, request_id, created_by, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, matterID, fileID, copyID, requestID, v.UserID, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.writeEvent(ctx, v.Token, "discovery.file_redacted", matterID, "Made a redacted copy of "+f.Name); err != nil {
		s.c.Log.Printf("discovery: writeEvent file_redacted: %v", err)
	}
	s.done(w, r, http.StatusCreated, map[string]any{"id": id, "file_id": fileID, "redacted_file_id": copyID, "name": f.Name})
}

// redactionStatus is GET /api/matters/{matter_id}/redaction.
func (s *Server) redactionStatus(w http.ResponseWriter, r *http.Request, v viewer) {
	if _, err := s.requireMatter(r.Context(), v.Token, r.PathValue("matter_id")); err != nil {
		s.fail(w, r, err)
		return
	}
	ok := s.redactionAvailable(r.Context())
	out := map[string]any{"available": ok, "contract": redactContract}
	if !ok {
		out["message"] = redactUnavailableText
	}
	writeJSON(w, http.StatusOK, out)
}

// redactedCopy is one copy the PDF module made.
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

// productionSources maps each file to the file a production stamps: its newest redacted
// copy, or the file itself. A copy that was trashed or moved off the matter is refused,
// so a production never falls back to the unredacted original without anyone knowing. It
// also reports which chosen redacted copies are attorney-only so stamped copies keep it.
func (s *Server) productionSources(ctx context.Context, tok, matterID string, fileIDs []string) (map[string]string, map[string]bool, error) {
	copies, err := s.newestRedactions(ctx, matterID)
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
			return nil, nil, unprocessable("the redacted copy of a file is gone; redact the file again before producing it", map[string]any{"file_id": fid})
		}
		out[fid] = c.RedactedFileID
		if f.AttorneyOnly {
			restricted[fid] = true
		}
	}
	return out, restricted, nil
}
