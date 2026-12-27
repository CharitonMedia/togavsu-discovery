package discovery

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
)

func (s *Server) listExhibits(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if _, err := s.requireMatter(r.Context(), v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	page := parseListPage(r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
	rows, err := s.c.DB.QueryContext(r.Context(), `
SELECT id, file_id, ordinal, exhibit_number, stamped_file_id, assigned_at, cleared_at
  FROM exhibit_assignments WHERE matter_id = $1 ORDER BY ordinal
 LIMIT $2 OFFSET $3`, matterID, page.Limit, page.Offset)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var id, fileID, num string
		var stamped sql.NullString
		var ord int
		var assigned any
		var cleared sql.NullTime
		if err := rows.Scan(&id, &fileID, &ord, &num, &stamped, &assigned, &cleared); err != nil {
			s.fail(w, r, err)
			return
		}
		item := map[string]any{"id": id, "file_id": fileID, "ordinal": ord, "exhibit_number": num, "assigned_at": assigned}
		if stamped.Valid {
			item["stamped_file_id"] = stamped.String
		}
		if cleared.Valid {
			item["cleared_at"] = cleared.Time
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) matterSide(ctx context.Context, tok, matterID string) (ExhibitSide, error) {
	m, err := s.getMatter(ctx, tok, matterID)
	if err != nil {
		return "", err
	}
	side, ok := sideFromClientPosition(m.ClientPosition)
	if !ok {
		return "", &inputError{Status: http.StatusUnprocessableEntity, Code: "needs_client_position",
			Msg: "Set the matter's client position before assigning exhibit numbers."}
	}
	return side, nil
}

func (s *Server) nextOrdinal(ctx context.Context, tx *sql.Tx, matterID string) (int, error) {
	now := s.now()
	_, err := tx.ExecContext(ctx, `
INSERT INTO exhibit_counters (matter_id, next_ordinal, updated_at) VALUES ($1, 1, $2)
ON CONFLICT (matter_id) DO NOTHING`, matterID, now)
	if err != nil {
		return 0, err
	}
	var n int
	err = tx.QueryRowContext(ctx, `SELECT next_ordinal FROM exhibit_counters WHERE matter_id = $1 FOR UPDATE`, matterID).Scan(&n)
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE exhibit_counters SET next_ordinal = $2, updated_at = $3 WHERE matter_id = $1`, matterID, n+one, now)
	return n, err
}

// assignExhibitInput is the body assignExhibit reads.
type assignExhibitInput struct {
	FileID string `json:"file_id"`
}

func (s *Server) assignExhibit(w http.ResponseWriter, r *http.Request, v viewer) {
	var in assignExhibitInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	matterID := r.PathValue("matter_id")
	if _, err := s.requireFileOnMatter(ctx, v.Token, matterID, in.FileID); err != nil {
		s.fail(w, r, err)
		return
	}
	side, err := s.matterSide(ctx, v.Token, matterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer tx.Rollback()
	ord, err := s.nextOrdinal(ctx, tx, matterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	num, err := renderExhibitNumber(side, ord)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	id := s.id()
	_, err = tx.ExecContext(ctx, `
INSERT INTO exhibit_assignments (id, matter_id, file_id, ordinal, exhibit_number, assigned_by, assigned_at)
VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, matterID, in.FileID, ord, num, v.UserID, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := tx.Commit(); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.writeEvent(ctx, v.Token, "discovery.exhibit_assigned", matterID, "Assigned exhibit "+num); err != nil {
		s.c.Log.Printf("discovery: writeEvent exhibit_assigned: %v", err)
	}
	s.done(w, r, http.StatusCreated, map[string]any{"id": id, "ordinal": ord, "exhibit_number": num, "file_id": in.FileID})
}

func (s *Server) clearExhibit(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if _, err := s.requireMatter(r.Context(), v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	_, err := s.c.DB.ExecContext(r.Context(), `
UPDATE exhibit_assignments SET cleared_at = $3 WHERE id = $1 AND matter_id = $2 AND cleared_at IS NULL`,
		r.PathValue("assignment_id"), matterID, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) stampExhibit(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	matterID := r.PathValue("matter_id")
	if _, err := s.requireMatter(ctx, v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	aid := r.PathValue("assignment_id")
	var fileID, num string
	err := s.c.DB.QueryRowContext(ctx, `SELECT file_id, exhibit_number FROM exhibit_assignments WHERE id = $1 AND matter_id = $2 AND cleared_at IS NULL`,
		aid, matterID).Scan(&fileID, &num)
	if err == sql.ErrNoRows {
		s.fail(w, r, notFound())
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	srcFile, err := s.requireFileOnMatter(ctx, v.Token, matterID, fileID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The redacted copy is stamped when there is one, by the rules a production follows.
	sources, restricted, err := s.productionSources(ctx, v.Token, matterID, []string{fileID})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sourceID := sources[fileID]
	orig, err := s.downloadFileBytes(ctx, v.Token, sourceID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	label := "EXHIBIT " + num
	stamped, err := stampPDF(ctx, orig, label)
	if err != nil {
		s.fail(w, r, stampFailed("exhibit stamp failed: "+err.Error()))
		return
	}
	f, err := s.publishMatterFile(ctx, v.Token, matterID, "Exhibit-"+num+".pdf", "application/pdf", stamped, srcFile.AttorneyOnly || restricted[fileID])
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.c.DB.ExecContext(ctx, `UPDATE exhibit_assignments SET stamped_file_id = $2 WHERE id = $1`, aid, f.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	// Verify the file that was stamped is unchanged by re-reading it.
	again, err := s.downloadFileBytes(ctx, v.Token, sourceID)
	if err != nil || string(again) != string(orig) {
		s.fail(w, r, conflict("the stamped file's source changed unexpectedly"))
		return
	}
	out := map[string]any{"stamped_file_id": f.ID, "original_file_id": fileID, "exhibit_number": num}
	if sourceID != fileID {
		out["redacted_file_id"] = sourceID
	}
	s.done(w, r, http.StatusOK, out)
}

// canMarkProducibility: admins always may. With producibility_markers empty, every
// attorney, staff member and admin may; once the admin lists user ids there, only
// those users (and admins) may, and everyone else recommends.
func (s *Server) canMarkProducibility(ctx context.Context, v viewer) bool {
	if v.admin() {
		return true
	}
	st, err := s.settings(ctx)
	if err != nil {
		return false
	}
	listed := false
	for _, id := range strings.Split(st["producibility_markers"], ",") {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		listed = true
		if id == v.UserID {
			return true
		}
	}
	return !listed && v.firm()
}

func (s *Server) listProducibility(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if _, err := s.requireMatter(r.Context(), v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	page := parseListPage(r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
	rows, err := s.c.DB.QueryContext(r.Context(), `SELECT file_id, status, marked_by, marked_at FROM file_producibility WHERE matter_id = $1 ORDER BY marked_at NULLS LAST LIMIT $2 OFFSET $3`, matterID, page.Limit, page.Offset)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var fileID, status string
		var by sql.NullString
		var at sql.NullTime
		if err := rows.Scan(&fileID, &status, &by, &at); err != nil {
			s.fail(w, r, err)
			return
		}
		item := map[string]any{"file_id": fileID, "status": status}
		if by.Valid {
			item["marked_by"] = by.String
		}
		if at.Valid {
			item["marked_at"] = at.Time
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

// markProducibilityInput is the body markProducibility reads.
type markProducibilityInput struct {
	Status string `json:"status" enum:"unreviewed,discoverable,privileged"`
	Basis  string `json:"basis"`
}

func (s *Server) markProducibility(w http.ResponseWriter, r *http.Request, v viewer) {
	if !s.canMarkProducibility(r.Context(), v) {
		s.fail(w, r, &inputError{Status: http.StatusForbidden, Code: "not_allowed", Msg: "You may recommend a mark, but you may not apply it."})
		return
	}
	var in markProducibilityInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	matterID := r.PathValue("matter_id")
	fileID := r.PathValue("file_id")
	f, err := s.requireFileOnMatter(r.Context(), v.Token, matterID, fileID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.applyProducibility(r.Context(), v.Token, matterID, fileID, in.Status, f.Name, in.Basis, v.UserID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"ok": true, "status": in.Status})
}

// applyProducibility writes the mark and, in the same transaction, the file's privilege
// entry, so a privileged file is on the privilege log and nowhere else.
func (s *Server) applyProducibility(ctx context.Context, tok, matterID, fileID, status, name, basis, userID string) error {
	if err := checkProducibilityStatus(status); err != nil {
		return err
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.applyProducibilityTx(ctx, tx, tok, matterID, fileID, status, name, basis, userID); err != nil {
		return err
	}
	return tx.Commit()
}

func checkProducibilityStatus(status string) error {
	if status != "unreviewed" && status != "discoverable" && status != "privileged" {
		return unprocessable("status must be unreviewed, discoverable or privileged", nil)
	}
	return nil
}

// applyProducibilityTx is one file's mark and privilege entry inside tx, so a bulk mark
// writes every file or none.
func (s *Server) applyProducibilityTx(ctx context.Context, tx *sql.Tx, tok, matterID, fileID, status, name, basis, userID string) error {
	if _, err := tx.ExecContext(ctx, `
INSERT INTO file_producibility (file_id, matter_id, status, marked_by, marked_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$5)
ON CONFLICT (file_id) DO UPDATE SET status = EXCLUDED.status, marked_by = EXCLUDED.marked_by, marked_at = EXCLUDED.marked_at, updated_at = EXCLUDED.updated_at`,
		fileID, matterID, status, userID, s.now()); err != nil {
		return err
	}
	return s.syncFilePrivilege(ctx, tx, tok, matterID, fileID, status, name, basis, userID)
}

// recommendInput is the body recommend reads.
type recommendInput struct {
	FileID string `json:"file_id"`
	Status string `json:"status" enum:"unreviewed,discoverable,privileged"`
	Note   string `json:"note"`
}

func (s *Server) recommend(w http.ResponseWriter, r *http.Request, v viewer) {
	var in recommendInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	matterID := r.PathValue("matter_id")
	if _, err := s.requireFileOnMatter(r.Context(), v.Token, matterID, in.FileID); err != nil {
		s.fail(w, r, err)
		return
	}
	id := s.id()
	_, err := s.c.DB.ExecContext(r.Context(), `
INSERT INTO recommendations (id, matter_id, file_id, status, note, recommended_by, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, matterID, in.FileID, in.Status, in.Note, v.UserID, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusCreated, map[string]any{"id": id})
}

func (s *Server) acceptRecommendation(w http.ResponseWriter, r *http.Request, v viewer) {
	if !s.canMarkProducibility(r.Context(), v) {
		s.fail(w, r, &inputError{Status: http.StatusForbidden, Code: "not_allowed", Msg: "You may not accept recommendations."})
		return
	}
	ctx := r.Context()
	matterID := r.PathValue("matter_id")
	if _, err := s.requireMatter(ctx, v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	rid := r.PathValue("id")
	var recFile string
	_ = s.c.DB.QueryRowContext(ctx, `SELECT file_id FROM recommendations WHERE id = $1 AND matter_id = $2`, rid, matterID).Scan(&recFile)
	var fileName string
	if recFile != "" {
		if f, err := s.getFile(ctx, v.Token, recFile); err == nil {
			fileName = f.Name
		}
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer tx.Rollback()
	var fileID, status string
	err = tx.QueryRowContext(ctx, `SELECT file_id, status FROM recommendations WHERE id = $1 AND matter_id = $2 FOR UPDATE`, rid, matterID).Scan(&fileID, &status)
	if err == sql.ErrNoRows {
		s.fail(w, r, notFound())
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	now := s.now()
	_, err = tx.ExecContext(ctx, `
INSERT INTO file_producibility (file_id, matter_id, status, marked_by, marked_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$5)
ON CONFLICT (file_id) DO UPDATE SET status = EXCLUDED.status, marked_by = EXCLUDED.marked_by, marked_at = EXCLUDED.marked_at, updated_at = EXCLUDED.updated_at`,
		fileID, matterID, status, v.UserID, now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.syncFilePrivilege(ctx, tx, v.Token, matterID, fileID, status, fileName, "", v.UserID); err != nil {
		s.fail(w, r, err)
		return
	}
	_, err = tx.ExecContext(ctx, `UPDATE recommendations SET accepted_at = $2, accepted_by = $3 WHERE id = $1`, rid, now, v.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := tx.Commit(); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"ok": true, "file_id": fileID, "status": status})
}

func (s *Server) privilegeLog(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if _, err := s.requireMatter(r.Context(), v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	page := parseListPage(r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
	rows, err := s.c.DB.QueryContext(r.Context(), `
SELECT id, description, basis, exhibit_number, file_id, question_id FROM privilege_entries WHERE matter_id = $1 ORDER BY created_at
 LIMIT $2 OFFSET $3`, matterID, page.Limit, page.Offset)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var id, desc, basis, num string
		var fileID, qid sql.NullString
		if err := rows.Scan(&id, &desc, &basis, &num, &fileID, &qid); err != nil {
			s.fail(w, r, err)
			return
		}
		item := map[string]any{"id": id, "description": desc, "basis": basis, "exhibit_number": num}
		if fileID.Valid {
			item["file_id"] = fileID.String
		}
		if qid.Valid {
			item["question_id"] = qid.String
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

// addPrivilegeLogInput is the body addPrivilegeLog reads.
type addPrivilegeLogInput struct {
	Description string `json:"description"`
	Basis       string `json:"basis"`
	FileID      string `json:"file_id"`
}

func (s *Server) addPrivilegeLog(w http.ResponseWriter, r *http.Request, v viewer) {
	var in addPrivilegeLogInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	matterID := r.PathValue("matter_id")
	if in.FileID != "" {
		if _, err := s.requireFileOnMatter(ctx, v.Token, matterID, in.FileID); err != nil {
			s.fail(w, r, err)
			return
		}
	} else if _, err := s.requireMatter(ctx, v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer tx.Rollback()
	num, err := s.privilegeLogNumber(ctx, tx, v.Token, matterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var ord int
	if err := tx.QueryRowContext(ctx, `SELECT privilege_log_ordinal FROM exhibit_counters WHERE matter_id = $1`, matterID).Scan(&ord); err != nil {
		s.fail(w, r, err)
		return
	}
	id := s.id()
	_, err = tx.ExecContext(ctx, `
INSERT INTO privilege_entries (id, matter_id, file_id, description, basis, exhibit_number, exhibit_ordinal, created_by, created_at, updated_at)
VALUES ($1,$2,NULLIF($3,''),$4,$5,$6,$7,$8,$9,$9)`, id, matterID, in.FileID, in.Description, in.Basis, num, ord, v.UserID, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := tx.Commit(); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusCreated, map[string]any{"id": id, "exhibit_number": num, "ordinal": ord})
}

func (s *Server) listProductions(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if _, err := s.requireMatter(r.Context(), v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	page := parseListPage(r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
	rows, err := s.c.DB.QueryContext(r.Context(), `SELECT id, name, bates_prefix, bates_start, served_at FROM productions WHERE matter_id = $1 ORDER BY created_at LIMIT $2 OFFSET $3`, matterID, page.Limit, page.Offset)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var id, name, prefix string
		var start int
		var served sql.NullTime
		if err := rows.Scan(&id, &name, &prefix, &start, &served); err != nil {
			s.fail(w, r, err)
			return
		}
		item := map[string]any{"id": id, "name": name, "bates_prefix": prefix, "bates_start": start}
		if served.Valid {
			item["served_at"] = served.Time
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

// createProductionInput is the body createProduction reads.
type createProductionInput struct {
	Name   string   `json:"name"`
	Prefix string   `json:"bates_prefix"`
	Start  int      `json:"bates_start"`
	Files  []string `json:"file_ids"`
}

func (s *Server) createProduction(w http.ResponseWriter, r *http.Request, v viewer) {
	var in createProductionInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	matterID := r.PathValue("matter_id")
	if _, err := s.requireMatter(ctx, v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	// An empty queue is refused here, with the reason, instead of failing the stamp.
	if len(in.Files) == zero {
		s.fail(w, r, unprocessable("pick at least one file to produce", nil))
		return
	}
	st, err := s.settings(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if strings.TrimSpace(in.Prefix) == "" {
		in.Prefix = st["bates_prefix"]
	}
	in.Prefix = strings.TrimSpace(in.Prefix)
	if in.Prefix == "" {
		s.fail(w, r, unprocessable("bates prefix is required", nil))
		return
	}
	requestedStart := in.Start
	if in.Name == "" {
		in.Name = "Production"
	}
	attorneyOnly := make(map[string]bool, len(in.Files))
	for _, fid := range in.Files {
		cf, err := s.requireFileOnMatter(ctx, v.Token, matterID, fid)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		attorneyOnly[fid] = cf.AttorneyOnly
		var status string
		err = s.c.DB.QueryRowContext(ctx, `SELECT status FROM file_producibility WHERE file_id = $1 AND matter_id = $2`, fid, matterID).Scan(&status)
		if err == sql.ErrNoRows || status != "discoverable" {
			s.fail(w, r, unprocessable("only files marked discoverable may be produced", map[string]any{"file_id": fid}))
			return
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
	}
	// A file with a redacted copy is stamped from the newest copy; the original stays as
	// it is and keeps its producibility mark.
	sources, srcRestricted, err := s.productionSources(ctx, v.Token, matterID, in.Files)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for fid, restricted := range srcRestricted {
		if restricted {
			attorneyOnly[fid] = true
		}
	}
	origs := make([][]byte, 0, len(in.Files))
	for _, fid := range in.Files {
		orig, err := s.downloadFileBytes(ctx, v.Token, sources[fid])
		if err != nil {
			s.fail(w, r, err)
			return
		}
		origs = append(origs, orig)
	}
	type item struct {
		FileID     string `json:"file_id"`
		Bates      string `json:"bates"`
		BatesFirst int    `json:"bates_first"`
		BatesLast  int    `json:"bates_last"`
		Stamped    string `json:"stamped_file_id"`
		Redacted   string `json:"redacted_file_id,omitempty"`
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, batesLockKey(matterID, in.Prefix)); err != nil {
		s.fail(w, r, err)
		return
	}
	start := requestedStart
	if start < one {
		next, err := s.nextBatesStartTx(ctx, tx, matterID, in.Prefix)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		start = next
		if start < one {
			s.fail(w, r, unprocessable("bates start must be at least 1", nil))
			return
		}
	}
	stampedFiles, ranges, _, err := stampPDFBatesMulti(ctx, origs, in.Prefix, start)
	if err != nil {
		s.fail(w, r, stampFailed("production Bates stamp failed: "+err.Error()))
		return
	}
	rangeFirst, rangeLast := ranges[zero].First, ranges[zero].Last
	for _, br := range ranges[one:] {
		if br.First < rangeFirst {
			rangeFirst = br.First
		}
		if br.Last > rangeLast {
			rangeLast = br.Last
		}
	}
	if err := s.refuseBatesOverlapTx(ctx, tx, matterID, in.Prefix, rangeFirst, rangeLast); err != nil {
		s.fail(w, r, err)
		return
	}
	items := make([]item, 0, len(in.Files))
	itemIDs := make([]string, 0, len(in.Files))
	for i, fid := range in.Files {
		br := ranges[i]
		it := item{
			FileID:     fid,
			Bates:      formatBatesNumber(in.Prefix, br.First),
			BatesFirst: br.First,
			BatesLast:  br.Last,
		}
		if sources[fid] != fid {
			it.Redacted = sources[fid]
		}
		items = append(items, it)
		itemIDs = append(itemIDs, s.id())
	}
	pid := s.id()
	now := s.now()
	_, err = tx.ExecContext(ctx, `
INSERT INTO productions (id, matter_id, name, bates_prefix, bates_start, created_by, created_at, status)
VALUES ($1,$2,$3,$4,$5,$6,$7,'active')`, pid, matterID, in.Name, in.Prefix, start, v.UserID, now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for i, it := range items {
		_, err = tx.ExecContext(ctx, `
INSERT INTO production_items (id, production_id, file_id, position, bates_number, bates_first, bates_last, stamped_file_id, source_file_id)
VALUES ($1,$2,$3,$4,$5,$6,$7,NULL,$8)`, itemIDs[i], pid, it.FileID, i, it.Bates, it.BatesFirst, it.BatesLast, sources[it.FileID])
		if err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		s.fail(w, r, err)
		return
	}
	published := make([]string, 0, len(items))
	for i := range items {
		f, err := s.publishMatterFile(ctx, v.Token, matterID, items[i].Bates+".pdf", "application/pdf", stampedFiles[i], attorneyOnly[items[i].FileID])
		if err != nil {
			s.failProductionPublish(ctx, v.Token, pid, published)
			s.fail(w, r, err)
			return
		}
		published = append(published, f.ID)
		if _, err := s.c.DB.ExecContext(ctx, `UPDATE production_items SET stamped_file_id = $2 WHERE id = $1`, itemIDs[i], f.ID); err != nil {
			s.failProductionPublish(ctx, v.Token, pid, published)
			s.fail(w, r, err)
			return
		}
		items[i].Stamped = f.ID
	}
	s.done(w, r, http.StatusCreated, map[string]any{"id": pid, "items": items})
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// nextBatesStart returns the matter's highest stored bates_last for prefix plus one,
// or the bates_start setting when this prefix has never been used on the matter.
func (s *Server) nextBatesStart(ctx context.Context, matterID, prefix string) (int, error) {
	return s.nextBatesStartTx(ctx, s.c.DB, matterID, prefix)
}

func (s *Server) nextBatesStartTx(ctx context.Context, q rowQuerier, matterID, prefix string) (int, error) {
	var maxLast sql.NullInt64
	err := q.QueryRowContext(ctx, `
SELECT MAX(pi.bates_last)
  FROM production_items pi
  JOIN productions p ON p.id = pi.production_id
 WHERE p.matter_id = $1 AND p.bates_prefix = $2 AND p.status = 'active'
   AND pi.bates_last IS NOT NULL`, matterID, prefix).Scan(&maxLast)
	if err != nil {
		return zero, err
	}
	if maxLast.Valid {
		return int(maxLast.Int64) + one, nil
	}
	return s.intSetting(ctx, "bates_start")
}

func (s *Server) refuseBatesOverlap(ctx context.Context, matterID, prefix string, first, last int) error {
	return s.refuseBatesOverlapTx(ctx, s.c.DB, matterID, prefix, first, last)
}

func (s *Server) refuseBatesOverlapTx(ctx context.Context, q rowQuerier, matterID, prefix string, first, last int) error {
	var exists bool
	err := q.QueryRowContext(ctx, `
SELECT EXISTS (
  SELECT 1
    FROM production_items pi
    JOIN productions p ON p.id = pi.production_id
   WHERE p.matter_id = $1 AND p.bates_prefix = $2 AND p.status = 'active'
     AND pi.bates_first IS NOT NULL AND pi.bates_last IS NOT NULL
     AND pi.bates_first <= $4 AND pi.bates_last >= $3
)`, matterID, prefix, first, last).Scan(&exists)
	if err != nil {
		return err
	}
	if exists {
		return unprocessable("bates range overlaps a stored production for this prefix", map[string]any{
			"bates_prefix": prefix,
			"bates_first":  first,
			"bates_last":   last,
		})
	}
	return nil
}

func (s *Server) cleanupPublished(ctx context.Context, tok string, ids []string) {
	for _, id := range ids {
		if id == "" {
			continue
		}
		if err := s.trashFile(ctx, tok, id); err != nil && s.c.Log != nil {
			s.c.Log.Printf("discovery: cleanup stamped file %s: %v", id, err)
		}
	}
}

// failProductionPublish marks the production failed (releasing its Bates range),
// clears stamped file ids, and trashes any files already published.
func (s *Server) failProductionPublish(ctx context.Context, tok, productionID string, published []string) {
	s.cleanupPublished(ctx, tok, published)
	_, err := s.c.DB.ExecContext(ctx, `
UPDATE production_items SET stamped_file_id = NULL WHERE production_id = $1`, productionID)
	if err != nil && s.c.Log != nil {
		s.c.Log.Printf("discovery: clear stamped ids for %s: %v", productionID, err)
	}
	_, err = s.c.DB.ExecContext(ctx, `
UPDATE productions SET status = 'failed' WHERE id = $1`, productionID)
	if err != nil && s.c.Log != nil {
		s.c.Log.Printf("discovery: mark production %s failed: %v", productionID, err)
	}
}

func (s *Server) serveProduction(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	matterID := r.PathValue("matter_id")
	m, err := s.requireMatter(ctx, v.Token, matterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pid := r.PathValue("id")
	var status, prodName string
	err = s.c.DB.QueryRowContext(ctx, `
SELECT status, name FROM productions WHERE id = $1 AND matter_id = $2`, pid, matterID).Scan(&status, &prodName)
	if err == sql.ErrNoRows {
		s.fail(w, r, notFound())
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if status == "failed" {
		s.fail(w, r, conflict("this production failed during publish and cannot be served"))
		return
	}
	// A file marked Needs redaction since the original was stamped stops the production here,
	// before anything is published.
	prods, err := s.matterProductions(ctx, v.Token, matterID, pid, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, p := range prods {
		if warning := p.RedactionWarning(); warning != "" {
			s.fail(w, r, &inputError{Status: http.StatusConflict, Code: "needs_redaction", Msg: warning, Extra: map[string]any{"files": p.unredactedOriginals()}})
			return
		}
	}
	itemRows, err := s.c.DB.QueryContext(ctx, `
SELECT stamped_file_id FROM production_items WHERE production_id = $1 ORDER BY position`, pid)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var stampedIDs []string
	for itemRows.Next() {
		var stamped sql.NullString
		if err := itemRows.Scan(&stamped); err != nil {
			itemRows.Close()
			s.fail(w, r, err)
			return
		}
		if !stamped.Valid || stamped.String == "" {
			itemRows.Close()
			s.fail(w, r, conflict("this production has an item without a stamped file"))
			return
		}
		stampedIDs = append(stampedIDs, stamped.String)
	}
	itemRows.Close()
	if err := itemRows.Err(); err != nil {
		s.fail(w, r, err)
		return
	}
	for _, fid := range stampedIDs {
		f, err := s.getFile(ctx, v.Token, fid)
		if err != nil || f.TrashedAt != nil {
			s.fail(w, r, conflict("this production has an item without a live stamped file"))
			return
		}
	}
	// Build the privilege log (using the firm's privilege_log template when loaded, or
	// plain text otherwise) and publish beside the production.
	logName, logMedia, logData, err := s.buildServedPrivilegeLog(ctx, v.Token, m, prodName)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f, err := s.publishMatterFile(ctx, v.Token, matterID, logName, logMedia, logData, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, err = s.c.DB.ExecContext(ctx, `UPDATE productions SET privilege_log_file_id = $2, served_at = $3 WHERE id = $1 AND matter_id = $4`,
		pid, f.ID, s.now(), matterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.writeEvent(ctx, v.Token, "discovery.production_served", matterID, "Served production set with privilege log"); err != nil {
		s.c.Log.Printf("discovery: writeEvent production_served: %v", err)
	}
	s.done(w, r, http.StatusOK, map[string]any{"privilege_log_file_id": f.ID})
}

type privilegeLogLine struct {
	ExhibitNumber  string
	QuestionNumber string
	Description    string
	Basis          string
}

func privilegeLogBody(entries []privilegeLogLine) string {
	if len(entries) == zero {
		return "No privileged items withheld."
	}
	lines := make([]string, zero, len(entries))
	for _, e := range entries {
		desc := strings.TrimSpace(e.Description)
		basis := strings.TrimSpace(e.Basis)
		var head string
		switch {
		case e.ExhibitNumber != "" && e.QuestionNumber != "":
			head = "Exhibit " + e.ExhibitNumber + " (Request " + e.QuestionNumber + "): "
		case e.ExhibitNumber != "":
			head = "Exhibit " + e.ExhibitNumber + ": "
		case e.QuestionNumber != "":
			head = "Request " + e.QuestionNumber + ": "
		}
		line := head + desc
		if basis != "" {
			line += " Basis: " + basis + "."
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// buildServedPrivilegeLog builds the privilege log served beside a production: the firm's
// uploaded privilege_log template filled for the matter when present, or plain text when
// no template is loaded.
func (s *Server) buildServedPrivilegeLog(ctx context.Context, tok string, m coreMatter, prodName string) (name, media string, data []byte, err error) {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT p.exhibit_number, COALESCE(q.number, ''), p.description, p.basis
  FROM privilege_entries p
  LEFT JOIN questions q ON q.id = p.question_id
 WHERE p.matter_id = $1
 ORDER BY p.exhibit_number, p.created_at, p.id`, m.ID)
	if err != nil {
		return "", "", nil, err
	}
	var entries []privilegeLogLine
	for rows.Next() {
		var e privilegeLogLine
		if err := rows.Scan(&e.ExhibitNumber, &e.QuestionNumber, &e.Description, &e.Basis); err != nil {
			rows.Close()
			return "", "", nil, err
		}
		entries = append(entries, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", "", nil, err
	}
	tmpl, err := s.loadTemplate(ctx, tok, "privilege_log")
	if err == nil {
		vals, c, err := s.mergeValues(ctx, tok, m, "")
		if err != nil {
			return "", "", nil, err
		}
		title := strings.TrimSpace(prodName)
		if title == "" {
			title = "Privilege Log"
		}
		vals["title"] = title
		vals["discovery"] = "Privilege Log"
		vals["body"] = privilegeLogBody(entries)
		out, _, err := tmpl.render(vals, map[string]string{"caption": c.XML()}, nil)
		if err != nil {
			return "", "", nil, err
		}
		return "privilege-log.docx", docxMedia, out, nil
	}
	if !isTemplateMissing(err) {
		return "", "", nil, err
	}
	var b strings.Builder
	b.WriteString("PRIVILEGE LOG\n")
	for _, e := range entries {
		b.WriteString(e.ExhibitNumber + "\t" + e.Description + "\t" + e.Basis + "\n")
	}
	return "privilege-log.txt", "text/plain", []byte(b.String()), nil
}
