package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Firm checklists (PRD-2 section 9). An admin drops a .txt or .ts file on the admin
// screen; Discovery reads it as data (never runs it), shows a preview, and keeps the
// checklist once the preview is saved. Staff put any saved checklist on a matter: it
// becomes a set of type checklist whose requests are the items, shared with the client
// and answered like served requests.

// checklistRow is one stored checklist.
type checklistRow struct {
	ID         string          `json:"id"`
	Title      string          `json:"title"`
	Items      []checklistItem `json:"items"`
	SourceName string          `json:"source_name"`
	SourceKind string          `json:"source_kind"`
	State      string          `json:"state"` // draft or saved
	ReplacesID string          `json:"replaces_id,omitempty"`
	UpdatedAt  string          `json:"updated_at"`
}

// Count is how many items the checklist has.
func (c checklistRow) Count() int { return len(c.Items) }

// Draft reports whether the checklist waits for its preview to be saved.
func (c checklistRow) Draft() bool { return c.State == "draft" }

// KindWord is the file kind as people read it.
func (c checklistRow) KindWord() string {
	if c.SourceKind == "ts" {
		return ".ts file"
	}
	return ".txt file"
}

const checklistCols = `id, title, items, source_name, source_kind, state, COALESCE(replaces_id, ''),
       to_char(updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`

func scanChecklist(sc interface{ Scan(...any) error }) (checklistRow, error) {
	var c checklistRow
	var items []byte
	if err := sc.Scan(&c.ID, &c.Title, &items, &c.SourceName, &c.SourceKind, &c.State, &c.ReplacesID, &c.UpdatedAt); err != nil {
		return checklistRow{}, err
	}
	if err := json.Unmarshal(items, &c.Items); err != nil {
		return checklistRow{}, err
	}
	return c, nil
}

func (s *Server) listChecklistRows(ctx context.Context, drafts bool) ([]checklistRow, error) {
	q := `SELECT ` + checklistCols + ` FROM checklists WHERE state = 'saved' ORDER BY lower(title), created_at`
	if drafts {
		q = `SELECT ` + checklistCols + ` FROM checklists ORDER BY state DESC, lower(title), created_at`
	}
	rows, err := s.c.DB.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []checklistRow{}
	for rows.Next() {
		c, err := scanChecklist(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Server) loadChecklist(ctx context.Context, id string) (checklistRow, error) {
	c, err := scanChecklist(s.c.DB.QueryRowContext(ctx, `SELECT `+checklistCols+` FROM checklists WHERE id = $1`, id))
	if err == sql.ErrNoRows {
		return checklistRow{}, notFound()
	}
	return c, err
}

// Reading uploads.

// formOrQuery reads a form field, or the query parameter of the same name for a raw
// upload.
func formOrQuery(r *http.Request, key string) string {
	if r.MultipartForm != nil || r.PostForm != nil {
		if v := r.FormValue(key); v != "" {
			return v
		}
	}
	return r.URL.Query().Get(key)
}

// readFormFile reads one uploaded file: the "file" part of a multipart form (the frame
// may already have parsed it to read the context field), or the raw body named by
// ?name=. A file over limit bytes is refused.
func readFormFile(w http.ResponseWriter, r *http.Request, limit int64) (name, media string, data []byte, err error) {
	tooBig := &inputError{Status: http.StatusRequestEntityTooLarge, Code: "too_large", Msg: "The file is too large."}
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct == "multipart/form-data" {
		if r.MultipartForm == nil {
			r.Body = http.MaxBytesReader(w, r.Body, limit+int64(one<<20))
		}
		if err := parseForm(r); err != nil {
			var mb *http.MaxBytesError
			if errors.As(err, &mb) {
				return "", "", nil, tooBig
			}
			return "", "", nil, unprocessable("the form could not be read", nil)
		}
		fhs := r.MultipartForm.File["file"]
		if len(fhs) == zero {
			return "", "", nil, unprocessable("Choose a file first.", map[string]any{"field": "file"})
		}
		fh := fhs[zero]
		if fh.Size > limit {
			return "", "", nil, tooBig
		}
		f, err := fh.Open()
		if err != nil {
			return "", "", nil, err
		}
		defer f.Close()
		if data, err = io.ReadAll(io.LimitReader(f, limit+int64(one))); err != nil {
			return "", "", nil, err
		}
		name = fh.Filename
		media, _, _ = mime.ParseMediaType(fh.Header.Get("Content-Type"))
	} else {
		name, media = r.URL.Query().Get("name"), ct
		if data, err = io.ReadAll(io.LimitReader(r.Body, limit+int64(one))); err != nil {
			return "", "", nil, err
		}
	}
	if int64(len(data)) > limit {
		return "", "", nil, tooBig
	}
	name = path.Base(strings.TrimSpace(strings.ReplaceAll(name, "\\", "/")))
	if name == "" || name == "." || name == "/" {
		return "", "", nil, unprocessable("The file needs a name.", map[string]any{"field": "file"})
	}
	if len(data) == zero {
		return "", "", nil, unprocessable("The file is empty.", map[string]any{"field": "file"})
	}
	if media == "" || media == "application/json" || media == "application/octet-stream" || strings.HasPrefix(media, "multipart/") {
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

// doneAt answers a successful write: a form post goes to page (a module page path),
// anything else gets JSON.
func (s *Server) doneAt(w http.ResponseWriter, r *http.Request, status int, v any, page string) {
	if wantsPage(r) == "" {
		writeJSON(w, status, v)
		return
	}
	u, err := url.Parse(page)
	if err != nil {
		writeJSON(w, status, v)
		return
	}
	q := u.Query()
	q.Set("context", contextToken(r))
	if msg := r.FormValue("_message"); msg != "" && utf8.RuneCountInString(msg) <= checklistTitleMax {
		q.Set("message", msg)
	}
	u.RawQuery = q.Encode()
	http.Redirect(w, r, Prefix+u.String(), http.StatusSeeOther)
}

// checklistRefusal turns a parse error into the answer: 422 with the line it names.
func checklistRefusal(err error) error {
	var ce *checklistError
	if errors.As(err, &ce) {
		extra := map[string]any{"field": "file"}
		if ce.Line > zero {
			extra["line"] = ce.Line
		}
		return unprocessable(ce.Error(), extra)
	}
	return err
}

// Handlers.

func (s *Server) listChecklists(w http.ResponseWriter, r *http.Request, v viewer) {
	list, err := s.listChecklistRows(r.Context(), r.URL.Query().Get("drafts") == "1")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": list})
}

func (s *Server) getChecklist(w http.ResponseWriter, r *http.Request, v viewer) {
	c, err := s.loadChecklist(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// uploadLimitBytes reads an upload limit setting in megabytes, falling back to
// fallbackMB when the setting can't be read or isn't positive.
func (s *Server) uploadLimitBytes(ctx context.Context, key string, fallbackMB int) int64 {
	mb, err := s.intSetting(ctx, key)
	if err != nil || mb < one {
		mb = fallbackMB
	}
	return int64(mb) << megabyteShift
}

// previewChecklist reads a checklist file and answers what it holds, keeping nothing.
func (s *Server) previewChecklist(w http.ResponseWriter, r *http.Request, v viewer) {
	limit := s.uploadLimitBytes(r.Context(), "checklist_upload_max_mb", fallbackChecklistUploadMB)
	name, _, data, err := readFormFile(w, r, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	c, err := parseChecklistFile(name, data, limit)
	if err != nil {
		s.fail(w, r, checklistRefusal(err))
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// uploadChecklist reads a dropped checklist file and keeps it as a draft for its
// preview. With replaces (a saved checklist's id), saving the draft replaces that
// checklist's title and items.
func (s *Server) uploadChecklist(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	limit := s.uploadLimitBytes(ctx, "checklist_upload_max_mb", fallbackChecklistUploadMB)
	name, _, data, err := readFormFile(w, r, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	parsed, err := parseChecklistFile(name, data, limit)
	if err != nil {
		s.fail(w, r, checklistRefusal(err))
		return
	}
	var replaces any
	if id := strings.TrimSpace(formOrQuery(r, "replaces")); id != "" {
		old, err := s.loadChecklist(ctx, id)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if old.Draft() {
			s.fail(w, r, conflict("a draft can't be replaced; save it or remove it first"))
			return
		}
		replaces = old.ID
	}
	items, _ := json.Marshal(parsed.Items)
	id, now := s.id(), s.now()
	if _, err := s.c.DB.ExecContext(ctx, `INSERT INTO checklists (id, title, items, source_name, source_kind, state, replaces_id, created_by, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,'draft',$6,$7,$8,$8)`, id, parsed.Title, items, name, parsed.Kind, replaces, v.UserID, now); err != nil {
		s.fail(w, r, err)
		return
	}
	c, err := s.loadChecklist(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.doneAt(w, r, http.StatusCreated, c, "/admin/checklists/"+id)
}

// saveChecklist keeps a draft after its preview. A draft that replaces a checklist
// moves its title and items onto that checklist, which keeps its id.
func (s *Server) saveChecklist(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	c, err := s.loadChecklist(ctx, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !c.Draft() {
		s.doneAt(w, r, http.StatusOK, c, "/admin/checklists/"+c.ID)
		return
	}
	now := s.now()
	keep := c.ID
	if c.ReplacesID != "" {
		tx, err := s.c.DB.BeginTx(ctx, nil)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		defer tx.Rollback()
		items, _ := json.Marshal(c.Items)
		res, err := tx.ExecContext(ctx, `UPDATE checklists SET title = $2, items = $3, source_name = $4, source_kind = $5, updated_at = $6
 WHERE id = $1 AND state = 'saved'`, c.ReplacesID, c.Title, items, c.SourceName, c.SourceKind, now)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if n, _ := res.RowsAffected(); n == int64(zero) {
			s.fail(w, r, conflict("the checklist this replaces was removed"))
			return
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM checklists WHERE id = $1`, c.ID); err != nil {
			s.fail(w, r, err)
			return
		}
		if err := tx.Commit(); err != nil {
			s.fail(w, r, err)
			return
		}
		keep = c.ReplacesID
	} else if _, err := s.c.DB.ExecContext(ctx, `UPDATE checklists SET state = 'saved', updated_at = $2 WHERE id = $1`, c.ID, now); err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.loadChecklist(ctx, keep)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.doneAt(w, r, http.StatusOK, out, "/admin/checklists/"+keep)
}

// renameChecklistInput is the body renameChecklist reads.
type renameChecklistInput struct {
	Title string `json:"title"`
}

func (s *Server) renameChecklist(w http.ResponseWriter, r *http.Request, v viewer) {
	var in renameChecklistInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		s.fail(w, r, unprocessable("Give the checklist a name.", map[string]any{"field": "title"}))
		return
	}
	if utf8.RuneCountInString(title) > checklistTitleMax {
		s.fail(w, r, unprocessable("The name is too long.", map[string]any{"field": "title"}))
		return
	}
	ctx := r.Context()
	res, err := s.c.DB.ExecContext(ctx, `UPDATE checklists SET title = $2, updated_at = $3 WHERE id = $1`, r.PathValue("id"), title, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == int64(zero) {
		s.fail(w, r, notFound())
		return
	}
	c, err := s.loadChecklist(ctx, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.doneAt(w, r, http.StatusOK, c, "/admin/checklists/"+c.ID)
}

// removeChecklist removes a checklist (or discards a draft). Sets already put on a
// matter keep their requests.
func (s *Server) removeChecklist(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	c, err := s.loadChecklist(ctx, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.c.DB.ExecContext(ctx, `DELETE FROM checklists WHERE id = $1`, c.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	back := "/admin/checklists"
	if c.ReplacesID != "" {
		back += "/" + c.ReplacesID
	}
	s.doneAt(w, r, http.StatusOK, map[string]any{"ok": true, "id": c.ID}, back)
}

// applyChecklistInput is the body applyChecklist reads.
type applyChecklistInput struct {
	MatterID string `json:"matter_id"`
}

// applyChecklist puts a saved checklist on a matter: a set of type checklist with no
// source file, whose requests are the items (exact text the item, plain version the
// item's plain text or the item). Nothing is read from a document, so the set starts
// ready to send to the client.
func (s *Server) applyChecklist(w http.ResponseWriter, r *http.Request, v viewer) {
	var in applyChecklistInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	if in.MatterID == "" {
		s.fail(w, r, unprocessable("matter_id is required", map[string]any{"field": "matter_id"}))
		return
	}
	if _, err := s.requireMatter(ctx, v.Token, in.MatterID); err != nil {
		s.fail(w, r, err)
		return
	}
	c, err := s.loadChecklist(ctx, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if c.Draft() {
		s.fail(w, r, conflict("save the checklist's preview before putting it on a matter"))
		return
	}
	setID, err := s.checklistSet(ctx, in.MatterID, v.UserID, c)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.writeEvent(ctx, v.Token, "discovery.set_started", in.MatterID, "Put a firm checklist on the matter"); err != nil {
		s.logf("discovery: writeEvent set_started: %v", err)
	}
	set, err := s.loadSet(ctx, setID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.doneAt(w, r, http.StatusCreated, setJSON(set), "/sets/"+setID)
}

// checklistSet writes the set and its requests in one transaction.
func (s *Server) checklistSet(ctx context.Context, matterID, userID string, c checklistRow) (string, error) {
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	id, now := s.id(), s.now()
	if _, err := tx.ExecContext(ctx, `
INSERT INTO sets (id, matter_id, source_file_id, direction, set_type, status, title, checklist_id, created_by, created_at, updated_at)
VALUES ($1,$2,NULL,'requests_received','checklist','ready',$3,$4,$5,$6,$6)`, id, matterID, c.Title, c.ID, userID, now); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO set_texts (set_id, definitions, instructions, markdown_body, updated_at) VALUES ($1,'','','',$2)`, id, now); err != nil {
		return "", err
	}
	for i, it := range c.Items {
		plain := it.Plain
		if plain == "" {
			plain = it.Text
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO questions (id, set_id, number, sort_order, item_type, exact_text, plain_text, answer_type, origin, created_at, updated_at)
VALUES ($1,$2,$3,$4,'checklist_item',$5,$6,'text','staff',$7,$7)`, s.id(), id, strconv.Itoa(i+one), i+one, it.Text, plain, now); err != nil {
			return "", err
		}
	}
	return id, tx.Commit()
}

// Pages.

func (s *Server) checklistsAdminPage(w http.ResponseWriter, r *http.Request, v viewer) {
	list, err := s.listChecklistRows(r.Context(), v.admin())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var saved, drafts []checklistRow
	for _, c := range list {
		if c.Draft() {
			drafts = append(drafts, c)
		} else {
			saved = append(saved, c)
		}
	}
	s.page(w, r, v, "checklists-admin", pageHead{Title: "Firm checklists", Subtitle: "Checklists staff can put on a matter for the client to answer", Nav: "setup"}, nil,
		map[string]any{"Saved": saved, "Drafts": drafts, "Admin": v.admin()})
}

func (s *Server) checklistPage(w http.ResponseWriter, r *http.Request, v viewer) {
	c, err := s.loadChecklist(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if c.Draft() && !v.admin() {
		s.fail(w, r, notFound())
		return
	}
	title := c.Title
	sub := "Firm checklist: " + strconv.Itoa(c.Count()) + " items"
	if c.Draft() {
		sub = "Preview of " + c.SourceName + ": check it, then save it"
	}
	var replaces checklistRow
	if c.ReplacesID != "" {
		replaces, _ = s.loadChecklist(r.Context(), c.ReplacesID)
	}
	s.page(w, r, v, "checklists-item", pageHead{Title: title, Subtitle: sub, Nav: "setup"}, nil,
		map[string]any{"C": c, "Replaces": replaces, "Admin": v.admin(), "Back": pageLink(contextToken(r), "/admin/checklists")})
}

// matterChecklistsPage lists the firm's checklists with Put on this matter, the
// checklist sets already on the matter, and the Local rules panel for its court.
func (s *Server) matterChecklistsPage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	m, err := s.pageMatter(r, v)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list, err := s.listChecklistRows(ctx, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	on, err := s.checklistSetsOn(ctx, m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, err := s.summarizeSets(ctx, on, s.firmNow(ctx, v.Token))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	panel, err := s.localRulesFor(ctx, v.Token, m.ID, r.URL.Query().Get(localRuleSearch))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	panel = panel.forPage("/checklists", contextToken(r), v.admin())
	s.page(w, r, v, "checklists-matter", pageHead{Title: "Firm checklists", Subtitle: matterLine(m), Nav: "sets"}, &m,
		map[string]any{"MatterID": m.ID, "Checklists": list, "Sets": rows, "Rules": panel, "Admin": v.admin(),
			"Back": pageLink(contextToken(r), "/matter", "matter_id", m.ID)})
}

// checklistSetsOn lists the checklist sets on a matter.
func (s *Server) checklistSetsOn(ctx context.Context, matterID string) ([]setListItem, error) {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT id, title, status, COALESCE(to_char(response_deadline, 'YYYY-MM-DD'), ''), matter_id
  FROM sets WHERE matter_id = $1 AND set_type = 'checklist' ORDER BY created_at`, matterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []setListItem
	for rows.Next() {
		var it setListItem
		if err := rows.Scan(&it.ID, &it.Title, &it.Status, &it.Deadline, &it.MatterID); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}
