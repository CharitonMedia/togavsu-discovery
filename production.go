package discovery

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Production, exhibits and privilege (slice H owns this file). The produced list per
// request, bulk producibility marks, firm-attached files and the facts every production
// screen shows about a file: its mark, exhibit number, the production it went out in,
// its redacted copy and any open recommendation.

// Where a file on a request came from.
const (
	srcClientUpload     = "client_upload"
	srcClientSupplement = "client_supplement"
	srcFirmAttached     = "firm_attached"
)

var fileSourceWords = map[string]string{
	srcClientUpload:     "Client upload",
	srcClientSupplement: "Client supplement",
	srcFirmAttached:     "Attached by the firm",
}

// producibilityTone is a producibility mark as a status key and word.
func producibilityTone(status string) (key, word string) {
	switch status {
	case "discoverable":
		return stDone, "Discoverable"
	case "privileged":
		return stAttention, "Privileged"
	}
	return stNone, "Not reviewed"
}

// producedFile is one file on a request with everything the production screens show.
type producedFile struct {
	FileID           string `json:"file_id"`
	Name             string `json:"name"`
	Source           string `json:"source" enum:"client_upload,client_supplement,firm_attached"`
	UploadedAt       string `json:"uploaded_at,omitempty"`
	Producibility    string `json:"producibility"`
	ExhibitNumber    string `json:"exhibit_number,omitempty"`
	ExhibitID        string `json:"exhibit_assignment_id,omitempty"`
	ExhibitCleared   bool   `json:"exhibit_cleared,omitempty"`
	ProductionID     string `json:"production_id,omitempty"`
	ProductionName   string `json:"production_name,omitempty"`
	Bates            string `json:"bates,omitempty"`
	RedactedFileID   string `json:"redacted_file_id,omitempty"`
	RedactedFileName string `json:"redacted_file_name,omitempty"`
	NeedsRedaction   bool   `json:"needs_redaction"`
	GoesOut          string `json:"goes_out,omitempty" enum:"original,redacted_copy,needs_redaction"`
	RecommendationID string `json:"recommendation_id,omitempty"`
	Recommended      string `json:"recommended_status,omitempty"`
	Uploaded         string `json:"-"` // the upload time in the firm's time zone
}

// SourceWord is where the file came from, in words.
func (f producedFile) SourceWord() string { return fileSourceWords[f.Source] }

// StatusKey and StatusWord draw the producibility mark as a badge.
func (f producedFile) StatusKey() string  { k, _ := producibilityTone(f.Producibility); return k }
func (f producedFile) StatusWord() string { _, w := producibilityTone(f.Producibility); return w }

// RecommendedWord is the open recommendation's mark in words.
func (f producedFile) RecommendedWord() string { _, w := producibilityTone(f.Recommended); return w }

// producedRequest is one request and every file sent for it.
type producedRequest struct {
	QuestionID string         `json:"question_id"`
	Number     string         `json:"number"`
	ItemType   string         `json:"item_type"`
	Text       string         `json:"text"`
	Files      []producedFile `json:"files"`
}

// Anchor is the request card's id on the page.
func (q producedRequest) Anchor() string { return questionAnchor(q.Number) }

type exhibitFact struct{ ID, Number string }

type productionFact struct{ ID, Name, Bates string }

type recFact struct{ ID, Status string }

// fileFacts is what the module knows about the files on one matter.
type fileFacts struct {
	marks           map[string]string
	exhibits        map[string]exhibitFact
	clearedExhibits map[string]bool
	produced        map[string]productionFact
	redacted        map[string]redactedCopy
	needsRedaction  map[string]bool
	recs            map[string]recFact
}

// fill copies the facts about f.FileID onto f.
func (ff fileFacts) fill(f *producedFile) {
	f.Producibility = ff.marks[f.FileID]
	if f.Producibility == "" {
		f.Producibility = "unreviewed"
	}
	if e, ok := ff.exhibits[f.FileID]; ok {
		f.ExhibitID, f.ExhibitNumber = e.ID, e.Number
	} else if ff.clearedExhibits[f.FileID] {
		f.ExhibitCleared = true
	}
	if p, ok := ff.produced[f.FileID]; ok {
		f.ProductionID, f.ProductionName, f.Bates = p.ID, p.Name, p.Bates
	}
	if c, ok := ff.redacted[f.FileID]; ok {
		f.RedactedFileID = c.RedactedFileID
	}
	if rc, ok := ff.recs[f.FileID]; ok {
		f.RecommendationID, f.Recommended = rc.ID, rc.Status
	}
}

// batesRangeText is a Bates range as printed: EX0001 to EX0004, or one number.
func batesRangeText(prefix string, first, last int) string {
	if first == last {
		return formatBatesNumber(prefix, first)
	}
	return formatBatesNumber(prefix, first) + " to " + formatBatesNumber(prefix, last)
}

func (s *Server) loadFileFacts(ctx context.Context, matterID string) (fileFacts, error) {
	ff := fileFacts{
		marks:           map[string]string{},
		exhibits:        map[string]exhibitFact{},
		clearedExhibits: map[string]bool{},
		produced:        map[string]productionFact{},
		recs:            map[string]recFact{},
	}
	db := s.c.DB
	rows, err := db.QueryContext(ctx, `SELECT file_id, status FROM file_producibility WHERE matter_id = $1`, matterID)
	if err != nil {
		return ff, err
	}
	for rows.Next() {
		var id, st string
		if err := rows.Scan(&id, &st); err != nil {
			rows.Close()
			return ff, err
		}
		ff.marks[id] = st
	}
	rows.Close()
	rows, err = db.QueryContext(ctx, `SELECT id, file_id, exhibit_number, cleared_at IS NOT NULL FROM exhibit_assignments WHERE matter_id = $1`, matterID)
	if err != nil {
		return ff, err
	}
	for rows.Next() {
		var id, fid, num string
		var cleared bool
		if err := rows.Scan(&id, &fid, &num, &cleared); err != nil {
			rows.Close()
			return ff, err
		}
		if cleared {
			ff.clearedExhibits[fid] = true
		} else {
			ff.exhibits[fid] = exhibitFact{ID: id, Number: num}
		}
	}
	rows.Close()
	rows, err = db.QueryContext(ctx, `
SELECT DISTINCT ON (pi.file_id) pi.file_id, p.id, p.name, p.bates_prefix, pi.bates_number, pi.bates_first, pi.bates_last
  FROM production_items pi JOIN productions p ON p.id = pi.production_id
 WHERE p.matter_id = $1 AND p.status = 'active'
 ORDER BY pi.file_id, p.created_at DESC, p.id DESC`, matterID)
	if err != nil {
		return ff, err
	}
	for rows.Next() {
		var fid, pid, name, prefix, number string
		var first, last sql.NullInt64
		if err := rows.Scan(&fid, &pid, &name, &prefix, &number, &first, &last); err != nil {
			rows.Close()
			return ff, err
		}
		bates := number
		if first.Valid && last.Valid {
			bates = batesRangeText(prefix, int(first.Int64), int(last.Int64))
		}
		ff.produced[fid] = productionFact{ID: pid, Name: name, Bates: bates}
	}
	rows.Close()
	rows, err = db.QueryContext(ctx, `
SELECT DISTINCT ON (file_id) id, file_id, status FROM recommendations
 WHERE matter_id = $1 AND accepted_at IS NULL ORDER BY file_id, created_at DESC, id DESC`, matterID)
	if err != nil {
		return ff, err
	}
	for rows.Next() {
		var id, fid, st string
		if err := rows.Scan(&id, &fid, &st); err != nil {
			rows.Close()
			return ff, err
		}
		ff.recs[fid] = recFact{ID: id, Status: st}
	}
	rows.Close()
	ff.redacted, err = s.newestRedactions(ctx, matterID)
	return ff, err
}

// fileCache reads each core file once per request, as the viewer.
type fileCache struct {
	s     *Server
	tok   string
	files map[string]*coreFile
}

func (s *Server) newFileCache(tok string) *fileCache {
	return &fileCache{s: s, tok: tok, files: map[string]*coreFile{}}
}

// get is the live file on matterID, or false when the viewer can't see it, it is in the
// trash or it is on another matter.
func (c *fileCache) get(ctx context.Context, matterID, id string) (coreFile, bool) {
	f, seen := c.files[id]
	if !seen {
		got, err := c.s.getFile(ctx, c.tok, id)
		if err == nil {
			f = &got
		}
		c.files[id] = f
	}
	if f == nil || f.TrashedAt != nil || f.matter() != matterID {
		return coreFile{}, false
	}
	return *f, true
}

// firmTime is a core RFC 3339 time as people read it in the firm's time zone.
func firmTime(at string, loc *time.Location) string {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return at
	}
	if loc != nil {
		t = t.In(loc)
	}
	return t.Format("Jan 2, 2006, 3:04 PM")
}

type requestFileRef struct {
	FileID, Name, Source string
}

// producedRequests is every request in the set with every file sent for it: the
// client's answer uploads, uploads in the client's supplements and files the firm
// attached. A file the viewer can't open, or one in the trash, is left out.
func (s *Server) producedRequests(ctx context.Context, tok string, set setRow) ([]producedRequest, error) {
	db := s.c.DB
	rows, err := db.QueryContext(ctx, `
SELECT id, number, item_type, plain_text, exact_text, client_answer_files FROM questions WHERE set_id = $1 ORDER BY sort_order`, set.ID)
	if err != nil {
		return nil, err
	}
	var out []producedRequest
	refs := map[string][]requestFileRef{}
	for rows.Next() {
		var q producedRequest
		var plain, exact string
		var raw []byte
		if err := rows.Scan(&q.QuestionID, &q.Number, &q.ItemType, &plain, &exact, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		q.Text = plain
		if q.Text == "" {
			q.Text = exact
		}
		files, _ := parseAnswerFiles(raw)
		for _, f := range files {
			refs[q.QuestionID] = append(refs[q.QuestionID], requestFileRef{FileID: f.FileID, Name: f.Name, Source: srcClientUpload})
		}
		out = append(out, q)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = db.QueryContext(ctx, `SELECT question_id, answer_files FROM supplements WHERE set_id = $1 ORDER BY created_at, id`, set.ID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var qid string
		var raw []byte
		if err := rows.Scan(&qid, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		files, _ := parseAnswerFiles(raw)
		for _, f := range files {
			refs[qid] = append(refs[qid], requestFileRef{FileID: f.FileID, Name: f.Name, Source: srcClientSupplement})
		}
	}
	rows.Close()
	rows, err = db.QueryContext(ctx, `
SELECT rf.question_id, rf.file_id FROM request_files rf JOIN questions q ON q.id = rf.question_id
 WHERE q.set_id = $1 ORDER BY rf.attached_at, rf.file_id`, set.ID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var qid, fid string
		if err := rows.Scan(&qid, &fid); err != nil {
			rows.Close()
			return nil, err
		}
		refs[qid] = append(refs[qid], requestFileRef{FileID: fid, Source: srcFirmAttached})
	}
	rows.Close()
	facts, err := s.loadFileFacts(ctx, set.MatterID)
	if err != nil {
		return nil, err
	}
	var fileIDs []string
	for _, rs := range refs {
		for _, ref := range rs {
			fileIDs = append(fileIDs, ref.FileID)
		}
	}
	if facts.needsRedaction, err = s.needsRedaction(ctx, fileIDs); err != nil {
		return nil, err
	}
	loc := s.firmNow(ctx, tok).Location()
	cache := s.newFileCache(tok)
	for i := range out {
		seen := map[string]bool{}
		out[i].Files = []producedFile{}
		for _, ref := range refs[out[i].QuestionID] {
			if seen[ref.FileID] {
				continue
			}
			seen[ref.FileID] = true
			cf, ok := cache.get(ctx, set.MatterID, ref.FileID)
			if !ok {
				continue
			}
			pf := producedFile{FileID: ref.FileID, Name: cf.Name, Source: ref.Source, UploadedAt: cf.CreatedAt, Uploaded: firmTime(cf.CreatedAt, loc)}
			if pf.Name == "" {
				pf.Name = ref.Name
			}
			facts.fill(&pf)
			facts.setGoesOut(ctx, cache, set.MatterID, &pf)
			out[i].Files = append(out[i].Files, pf)
		}
	}
	return out, nil
}

// listProducedFiles is GET /api/sets/{id}/produced.
func (s *Server) listProducedFiles(w http.ResponseWriter, r *http.Request, v viewer) {
	set, err := s.requireSet(r.Context(), v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reqs, err := s.producedRequests(r.Context(), v.Token, set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"set_id": set.ID, "matter_id": set.MatterID, "requests": reqs,
		"may_mark": s.canMarkProducibility(r.Context(), v)})
}

// attachRequestFileInput is the body attachRequestFile reads.
type attachRequestFileInput struct {
	FileID string `json:"file_id"`
}

// attachRequestFile is POST /api/sets/{id}/questions/{qid}/attached-files: the firm adds
// a matter file to a request's produced list.
func (s *Server) attachRequestFile(w http.ResponseWriter, r *http.Request, v viewer) {
	var in attachRequestFileInput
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
	in.FileID = strings.TrimSpace(in.FileID)
	if in.FileID == "" {
		s.fail(w, r, unprocessable("file_id is required", nil))
		return
	}
	if _, err := s.requireFileOnMatter(ctx, v.Token, set.MatterID, in.FileID); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.c.DB.ExecContext(ctx, `
INSERT INTO request_files (question_id, file_id, matter_id, attached_by, attached_at) VALUES ($1,$2,$3,$4,$5)
ON CONFLICT (question_id, file_id) DO NOTHING`, q.ID, in.FileID, set.MatterID, v.UserID, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusCreated, map[string]any{"question_id": q.ID, "file_id": in.FileID})
}

// removeRequestFile is POST /api/sets/{id}/questions/{qid}/attached-files/{file_id}/remove.
// It takes a firm-attached file off the request; the file itself stays on the matter.
func (s *Server) removeRequestFile(w http.ResponseWriter, r *http.Request, v viewer) {
	_, q, err := s.requireQuestion(r.Context(), v.Token, r.PathValue("id"), r.PathValue("qid"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.c.DB.ExecContext(r.Context(), `DELETE FROM request_files WHERE question_id = $1 AND file_id = $2`, q.ID, r.PathValue("file_id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == int64(zero) {
		s.fail(w, r, notFound())
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"ok": true})
}

// bulkMarkInput is the body markProducibilityBulk reads.
type bulkMarkInput struct {
	FileIDs []string `json:"file_ids"`
	Status  string   `json:"status" enum:"unreviewed,discoverable,privileged"`
	Basis   string   `json:"basis"`
}

// uniqueIDs trims ids and drops blanks and repeats, keeping order.
func uniqueIDs(ids []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// markProducibilityBulk is POST /api/matters/{matter_id}/producibility/bulk: one mark on
// many files in one transaction, each through the same logic as markProducibility.
func (s *Server) markProducibilityBulk(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	if !s.canMarkProducibility(ctx, v) {
		s.fail(w, r, &inputError{Status: http.StatusForbidden, Code: "not_allowed", Msg: "You may recommend a mark, but you may not apply it."})
		return
	}
	var in bulkMarkInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	in.FileIDs = uniqueIDs(in.FileIDs)
	if len(in.FileIDs) == zero {
		s.fail(w, r, unprocessable("select at least one file", nil))
		return
	}
	if err := checkProducibilityStatus(in.Status); err != nil {
		s.fail(w, r, err)
		return
	}
	matterID := r.PathValue("matter_id")
	names := make([]string, len(in.FileIDs))
	for i, fid := range in.FileIDs {
		f, err := s.requireFileOnMatter(ctx, v.Token, matterID, fid)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		names[i] = f.Name
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer tx.Rollback()
	for i, fid := range in.FileIDs {
		if err := s.applyProducibilityTx(ctx, tx, v.Token, matterID, fid, in.Status, names[i], in.Basis, v.UserID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"ok": true, "status": in.Status, "file_ids": in.FileIDs, "count": len(in.FileIDs)})
}

// bulkRecommendInput is the body recommendProducibilityBulk reads.
type bulkRecommendInput struct {
	FileIDs []string `json:"file_ids"`
	Status  string   `json:"status" enum:"unreviewed,discoverable,privileged"`
	Note    string   `json:"note"`
}

// recommendProducibilityBulk is POST /api/matters/{matter_id}/recommendations/bulk: one
// recommendation for each selected file, in one transaction.
func (s *Server) recommendProducibilityBulk(w http.ResponseWriter, r *http.Request, v viewer) {
	var in bulkRecommendInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	in.FileIDs = uniqueIDs(in.FileIDs)
	if len(in.FileIDs) == zero {
		s.fail(w, r, unprocessable("select at least one file", nil))
		return
	}
	if err := checkProducibilityStatus(in.Status); err != nil {
		s.fail(w, r, err)
		return
	}
	matterID := r.PathValue("matter_id")
	for _, fid := range in.FileIDs {
		if _, err := s.requireFileOnMatter(ctx, v.Token, matterID, fid); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer tx.Rollback()
	ids := make([]string, zero, len(in.FileIDs))
	now := s.now()
	for _, fid := range in.FileIDs {
		id := s.id()
		if _, err := tx.ExecContext(ctx, `
INSERT INTO recommendations (id, matter_id, file_id, status, note, recommended_by, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, matterID, fid, in.Status, in.Note, v.UserID, now); err != nil {
			s.fail(w, r, err)
			return
		}
		ids = append(ids, id)
	}
	if err := tx.Commit(); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusCreated, map[string]any{"ids": ids, "count": len(ids)})
}

// recommendationRow is one open recommendation.
type recommendationRow struct {
	ID            string `json:"id"`
	FileID        string `json:"file_id"`
	Status        string `json:"status"`
	Note          string `json:"note"`
	RecommendedBy string `json:"recommended_by"`
	CreatedAt     string `json:"created_at"`
}

// listRecommendations is GET /api/matters/{matter_id}/recommendations: open ones, newest first.
func (s *Server) listRecommendations(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if _, err := s.requireMatter(r.Context(), v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	page := parseListPage(r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
	rows, err := s.c.DB.QueryContext(r.Context(), `
SELECT id, file_id, status, note, recommended_by, created_at FROM recommendations
 WHERE matter_id = $1 AND accepted_at IS NULL ORDER BY created_at DESC, id DESC LIMIT $2 OFFSET $3`, matterID, page.Limit, page.Offset)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer rows.Close()
	out := []recommendationRow{}
	for rows.Next() {
		var rr recommendationRow
		var at time.Time
		if err := rows.Scan(&rr.ID, &rr.FileID, &rr.Status, &rr.Note, &rr.RecommendedBy, &at); err != nil {
			s.fail(w, r, err)
			return
		}
		rr.CreatedAt = at.UTC().Format(time.RFC3339)
		out = append(out, rr)
	}
	if err := rows.Err(); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

// fileChoice is one matter file offered in a picker.
type fileChoice struct {
	ID    string
	Name  string
	Added string
}

// matterFileChoices is the matter's live files, newest first. A list the core won't give
// reads as empty.
func (s *Server) matterFileChoices(ctx context.Context, tok, matterID string) []fileChoice {
	all, err := listAll[coreFile](ctx, s, "/api/v1/files", url.Values{"matter_id": {matterID}}, tok)
	if err != nil {
		return nil
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].CreatedAt > all[j].CreatedAt })
	var out []fileChoice
	for _, f := range all {
		if f.TrashedAt != nil || f.Library || f.matter() != matterID {
			continue
		}
		added := f.CreatedAt
		if i := strings.IndexByte(added, 'T'); i > zero {
			added = added[:i]
		}
		out = append(out, fileChoice{ID: f.ID, Name: f.Name, Added: added})
	}
	return out
}
