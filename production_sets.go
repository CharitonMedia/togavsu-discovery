package discovery

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Reads behind the productions, exhibits and privilege log screens (slice H), and the
// JSON endpoints that give agents the same views.

// productionItemView is one file in a production.
type productionItemView struct {
	FileID         string `json:"file_id"`
	Name           string `json:"name"`
	Bates          string `json:"bates"`
	StampedFileID  string `json:"stamped_file_id,omitempty"`
	RedactedFileID string `json:"redacted_file_id,omitempty"`
	// NeedsRedaction is set when the original was stamped and is marked Needs redaction now.
	NeedsRedaction bool `json:"needs_redaction"`
}

// productionView is one production with its Bates range and files.
type productionView struct {
	ID                 string               `json:"id"`
	Name               string               `json:"name"`
	Prefix             string               `json:"bates_prefix"`
	Status             string               `json:"status"`
	Range              string               `json:"bates_range"`
	First              int                  `json:"bates_first"`
	Last               int                  `json:"bates_last"`
	ServedAt           string               `json:"served_at,omitempty"`
	PrivilegeLogFileID string               `json:"privilege_log_file_id,omitempty"`
	CreatedAt          string               `json:"created_at"`
	Items              []productionItemView `json:"items"`
	Served             string               `json:"-"` // served time in the firm's time zone
}

// unredactedOriginals is each file, by id and name, that went into the production as the
// original and is marked Needs redaction now. While there is one, it can't be served.
func (p productionView) unredactedOriginals() []map[string]string {
	seen := map[string]bool{}
	var out []map[string]string
	for _, it := range p.Items {
		if it.NeedsRedaction && !seen[it.FileID] {
			seen[it.FileID] = true
			out = append(out, map[string]string{"file_id": it.FileID, "name": it.Name})
		}
	}
	return out
}

// RedactionWarning says why the production can't be served and what to do, or is empty.
// The screen shows it before anyone presses Serve and the refusal says the same words.
func (p productionView) RedactionWarning() string {
	var names []string
	for _, f := range p.unredactedOriginals() {
		names = append(names, f["name"])
	}
	if len(names) == zero {
		return ""
	}
	return "Stamped from the original and now marked Needs redaction: " + strings.Join(names, ", ") +
		". This production can't be served. Choose the redacted copy of each file and make a new production."
}

// Failed reports a production that failed while its files were filed.
func (p productionView) Failed() bool { return p.Status == "failed" }

// Tone is the production's status key and word.
func (p productionView) Tone() (string, string) {
	switch {
	case p.Failed():
		return stAttention, "Failed: make it again"
	case p.ServedAt != "":
		return stDone, "Served"
	}
	return stProgress, "Ready to serve"
}

// StatusKey and StatusWord draw Tone as a badge.
func (p productionView) StatusKey() string  { k, _ := p.Tone(); return k }
func (p productionView) StatusWord() string { _, w := p.Tone(); return w }

// matterProductions is every production on the matter, newest first, with its files.
// productionID, when set, keeps only that one.
func (s *Server) matterProductions(ctx context.Context, tok, matterID, productionID string, loc *time.Location) ([]productionView, error) {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT id, name, bates_prefix, status, served_at, COALESCE(privilege_log_file_id, ''), created_at
  FROM productions WHERE matter_id = $1 AND ($2 = '' OR id = $2) ORDER BY created_at DESC, id DESC`, matterID, productionID)
	if err != nil {
		return nil, err
	}
	var out []productionView
	index := map[string]int{}
	for rows.Next() {
		var p productionView
		var served sql.NullTime
		var created time.Time
		if err := rows.Scan(&p.ID, &p.Name, &p.Prefix, &p.Status, &served, &p.PrivilegeLogFileID, &created); err != nil {
			rows.Close()
			return nil, err
		}
		if served.Valid {
			p.ServedAt = served.Time.UTC().Format(time.RFC3339)
			p.Served = firmTime(p.ServedAt, loc)
		}
		p.CreatedAt = created.UTC().Format(time.RFC3339)
		p.Items = []productionItemView{}
		index[p.ID] = len(out)
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(out) == zero {
		return out, err
	}
	ids := make([]string, zero, len(out))
	for _, p := range out {
		ids = append(ids, p.ID)
	}
	rows, err = s.c.DB.QueryContext(ctx, `
SELECT production_id, file_id, bates_number, bates_first, bates_last, COALESCE(stamped_file_id, ''), COALESCE(source_file_id, '')
  FROM production_items WHERE production_id = ANY($1::text[]) ORDER BY production_id, position`, textArrayValue(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cache := s.newFileCache(tok)
	var fileIDs []string
	for rows.Next() {
		var pid, fid, number, stamped, source string
		var first, last sql.NullInt64
		if err := rows.Scan(&pid, &fid, &number, &first, &last, &stamped, &source); err != nil {
			return nil, err
		}
		p := &out[index[pid]]
		it := productionItemView{FileID: fid, Bates: number, StampedFileID: stamped}
		if source != "" && source != fid {
			it.RedactedFileID = source
		}
		if first.Valid && last.Valid {
			f, l := int(first.Int64), int(last.Int64)
			it.Bates = batesRangeText(p.Prefix, f, l)
			if p.First == zero || f < p.First {
				p.First = f
			}
			if l > p.Last {
				p.Last = l
			}
		}
		if cf, ok := cache.get(ctx, matterID, fid); ok {
			it.Name = cf.Name
		} else {
			it.Name = "A file you can't open"
		}
		p.Items = append(p.Items, it)
		fileIDs = append(fileIDs, fid)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	marked, err := s.needsRedaction(ctx, fileIDs)
	if err != nil {
		return nil, err
	}
	for i := range out {
		for j := range out[i].Items {
			it := &out[i].Items[j]
			it.NeedsRedaction = it.RedactedFileID == "" && marked[it.FileID]
		}
		if out[i].First > zero {
			out[i].Range = batesRangeText(out[i].Prefix, out[i].First, out[i].Last)
		}
	}
	return out, nil
}

// getProduction is GET /api/matters/{matter_id}/productions/{id}.
func (s *Server) getProduction(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	matterID := r.PathValue("matter_id")
	if _, err := s.requireMatter(ctx, v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	ps, err := s.matterProductions(ctx, v.Token, matterID, r.PathValue("id"), time.UTC)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(ps) == zero {
		s.fail(w, r, notFound())
		return
	}
	writeJSON(w, http.StatusOK, ps[zero])
}

// Filters on the list of files a production can take.
const (
	showUnproduced = "unproduced"
	showAll        = "all"
)

// producibleFiles is every live file on the matter marked discoverable, with its facts.
// show "unproduced" keeps files no production has taken yet; q keeps names that hold it.
func (s *Server) producibleFiles(ctx context.Context, tok, matterID, show, q string) ([]producedFile, error) {
	facts, err := s.loadFileFacts(ctx, matterID)
	if err != nil {
		return nil, err
	}
	var fileIDs []string
	for fid, st := range facts.marks {
		if st == "discoverable" {
			fileIDs = append(fileIDs, fid)
		}
	}
	if facts.needsRedaction, err = s.needsRedaction(ctx, fileIDs); err != nil {
		return nil, err
	}
	loc := s.firmNow(ctx, tok).Location()
	cache := s.newFileCache(tok)
	q = strings.ToLower(strings.TrimSpace(q))
	out := []producedFile{}
	for _, fid := range fileIDs {
		cf, ok := cache.get(ctx, matterID, fid)
		if !ok {
			continue
		}
		pf := producedFile{FileID: fid, Name: cf.Name, UploadedAt: cf.CreatedAt, Uploaded: firmTime(cf.CreatedAt, loc)}
		facts.fill(&pf)
		if show != showAll && pf.ProductionID != "" {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(pf.Name), q) {
			continue
		}
		facts.setGoesOut(ctx, cache, matterID, &pf)
		out = append(out, pf)
	}
	sortProduced(out)
	return out, nil
}

// sortProduced orders files newest upload first, then by name.
func sortProduced(fs []producedFile) {
	sort.SliceStable(fs, func(i, j int) bool {
		if fs[i].UploadedAt != fs[j].UploadedAt {
			return fs[i].UploadedAt > fs[j].UploadedAt
		}
		return fs[i].Name < fs[j].Name
	})
}

// listProducibleFiles is GET /api/matters/{matter_id}/production-files.
func (s *Server) listProducibleFiles(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if _, err := s.requireMatter(r.Context(), v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	show := r.URL.Query().Get("show")
	if show != showAll {
		show = showUnproduced
	}
	fs, err := s.producibleFiles(r.Context(), v.Token, matterID, show, r.URL.Query().Get("q"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": fs, "show": show})
}

// exhibitView is one exhibit assignment on the exhibits screen.
type exhibitView struct {
	ID            string
	FileID        string
	Name          string
	Number        string
	Assigned      string
	Cleared       string
	StampedFileID string
}

// matterExhibits is every assignment on the matter in number order, cleared ones too.
func (s *Server) matterExhibits(ctx context.Context, tok, matterID string, loc *time.Location) ([]exhibitView, error) {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT id, file_id, exhibit_number, COALESCE(stamped_file_id, ''), assigned_at, cleared_at
  FROM exhibit_assignments WHERE matter_id = $1 ORDER BY ordinal`, matterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cache := s.newFileCache(tok)
	var out []exhibitView
	for rows.Next() {
		var e exhibitView
		var assigned time.Time
		var cleared sql.NullTime
		if err := rows.Scan(&e.ID, &e.FileID, &e.Number, &e.StampedFileID, &assigned, &cleared); err != nil {
			return nil, err
		}
		e.Assigned = firmTime(assigned.UTC().Format(time.RFC3339), loc)
		if cleared.Valid {
			e.Cleared = firmTime(cleared.Time.UTC().Format(time.RFC3339), loc)
		}
		if cf, ok := cache.get(ctx, matterID, e.FileID); ok {
			e.Name = cf.Name
		} else {
			e.Name = "A file you can't open"
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// exhibitSideOrAsk is the matter's exhibit side, or false when the client position isn't
// set and staff must set it first. Any other failure is an error.
func (s *Server) exhibitSideOrAsk(ctx context.Context, tok, matterID string) (ExhibitSide, bool, error) {
	side, err := s.matterSide(ctx, tok, matterID)
	var ie *inputError
	if errors.As(err, &ie) && ie.Code == "needs_client_position" {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return side, true, nil
}

// nextExhibitNumber is the number the next assignment takes. It reads the counter and
// takes nothing.
func (s *Server) nextExhibitNumber(ctx context.Context, matterID string, side ExhibitSide) (string, error) {
	n := one
	err := s.c.DB.QueryRowContext(ctx, `SELECT next_ordinal FROM exhibit_counters WHERE matter_id = $1`, matterID).Scan(&n)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	return renderExhibitNumber(side, n)
}

// privilegeLogExhibit is the matter's privilege log exhibit number, or "" before the
// log has one.
func (s *Server) privilegeLogExhibit(ctx context.Context, matterID string) (string, error) {
	var num sql.NullString
	err := s.c.DB.QueryRowContext(ctx, `SELECT privilege_log_number FROM exhibit_counters WHERE matter_id = $1`, matterID).Scan(&num)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return num.String, err
}

// privilegeEntryView is one privilege log row with where it came from.
type privilegeEntryView struct {
	ID          string `json:"id"`
	Number      string `json:"exhibit_number"`
	Kind        string `json:"kind" enum:"request,file,entry"`
	Source      string `json:"source"`
	Description string `json:"description"`
	Basis       string `json:"basis"`
	Date        string `json:"date_of_communication,omitempty"`
	Authors     string `json:"authors,omitempty"`
	Recipients  string `json:"recipients,omitempty"`
	FileID      string `json:"file_id,omitempty"`
	QuestionID  string `json:"question_id,omitempty"`
}

// privilegeEntries is the one privilege table for the matter: per-request claims, files
// marked privileged and entries added to the log, oldest first.
func (s *Server) privilegeEntries(ctx context.Context, tok, matterID string) ([]privilegeEntryView, error) {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT p.id, p.exhibit_number, p.description, p.basis, COALESCE(to_char(p.date_of_communication, 'YYYY-MM-DD'), ''),
       p.authors, p.recipients, COALESCE(p.file_id, ''), COALESCE(p.question_id, ''), COALESCE(q.number, ''), COALESCE(st.title, '')
  FROM privilege_entries p
  LEFT JOIN questions q ON q.id = p.question_id
  LEFT JOIN sets st ON st.id = p.set_id
 WHERE p.matter_id = $1 ORDER BY p.created_at, p.id`, matterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cache := s.newFileCache(tok)
	out := []privilegeEntryView{}
	for rows.Next() {
		var e privilegeEntryView
		var number, title string
		if err := rows.Scan(&e.ID, &e.Number, &e.Description, &e.Basis, &e.Date, &e.Authors, &e.Recipients, &e.FileID, &e.QuestionID, &number, &title); err != nil {
			return nil, err
		}
		switch {
		case e.QuestionID != "":
			e.Kind, e.Source = "request", strings.TrimSpace("Request "+number+", "+title)
			e.Source = strings.TrimSuffix(e.Source, ",")
		case e.FileID != "":
			e.Kind, e.Source = "file", "A file you can't open"
			if cf, ok := cache.get(ctx, matterID, e.FileID); ok {
				e.Source = "File: " + cf.Name
			}
		default:
			e.Kind, e.Source = "entry", "Added to the log"
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// privilegeLogCSV is the log as a spreadsheet file, one row per entry.
func privilegeLogCSV(entries []privilegeEntryView) ([]byte, error) {
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	rows := [][]string{{"Exhibit", "From", "Description", "Basis", "Date", "Authors", "Recipients"}}
	for _, e := range entries {
		rows = append(rows, []string{e.Number, e.Source, e.Description, e.Basis, e.Date, e.Authors, e.Recipients})
	}
	if err := cw.WriteAll(rows); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// privilegeExportName is the exported log's file name.
const privilegeExportName = "Privilege log.csv"

// exportPrivilegeLog is POST /api/matters/{matter_id}/privilege-log/export: the log as a
// CSV file on the matter's documents.
func (s *Server) exportPrivilegeLog(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	matterID := r.PathValue("matter_id")
	if _, err := s.requireMatter(ctx, v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	entries, err := s.privilegeEntries(ctx, v.Token, matterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	data, err := privilegeLogCSV(entries)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f, err := s.publishMatterFile(ctx, v.Token, matterID, privilegeExportName, "text/csv", data, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusCreated, map[string]any{"file_id": f.ID, "name": f.Name, "entries": len(entries)})
}
