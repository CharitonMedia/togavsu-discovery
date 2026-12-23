package discovery

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Automatic parse (slice L, PRD-2 section 2, MOD-DSC-33): when Doc Tender files a matter
// document as discovery, Discovery starts a set of requests received from it automatically,
// through slice A's start path (one set per file and direction, under the file's start
// lock, with the two core deadlines). The set waits, Parsed, waiting for review, until
// staff confirm its type or delete it. A file starts a set this way once: the record in
// file_auto_starts stays after a delete, and a file that already started a set by hand
// starts nothing.
//
// The pinned core tells a module a file was filed by file.updated (Doc Tender's filing
// and a person's category change both send it); doc_tender.category_updated names a
// category, not a file. Both are read here, and an event whose record isn't a discovery
// file on a matter does nothing.

// autoStartDirection is the direction a filed document starts: requests served on the
// client.
const autoStartDirection = "requests_received"

// autoStartTitle is the notice the notify list gets.
const autoStartTitle = "A document filed as discovery started a set. Check its type."

// autoStartedBefore reports whether a file already started a set in the direction, by
// hand or automatically, or started one automatically that staff deleted.
func (s *Server) autoStartedBefore(ctx context.Context, fileID, direction string) (bool, error) {
	var seen bool
	err := s.c.DB.QueryRowContext(ctx, `
SELECT EXISTS (SELECT 1 FROM sets WHERE source_file_id = $1 AND direction = $2)
    OR EXISTS (SELECT 1 FROM file_auto_starts WHERE file_id = $1 AND direction = $2)`, fileID, direction).Scan(&seen)
	return seen, err
}

// isDiscoveryFile reports whether Doc Tender filed the file as discovery.
func (s *Server) isDiscoveryFile(ctx context.Context, f coreFile) bool {
	if f.CategoryID == nil || *f.CategoryID == "" {
		return false
	}
	if *f.CategoryID == discoveryCategoryKey {
		return true
	}
	return isDiscoveryCategory(f.CategoryID, s.discoveryCategoryID(ctx, ""))
}

// autoStartCreator is who a set started automatically is recorded as created by: the
// matter's responsible attorney, else the first person on the notify list.
func (s *Server) autoStartCreator(ctx context.Context, matterID string) string {
	if m, err := s.getMatter(ctx, "", matterID); err == nil && m.ResponsibleAttorneyUserID != nil && *m.ResponsibleAttorneyUserID != "" {
		return *m.ResponsibleAttorneyUserID
	}
	if st, err := s.settings(ctx); err == nil {
		if ids := notifyIDs(st["notify_on_submit"]); len(ids) > zero {
			return ids[zero]
		}
	}
	return ""
}

// autoStartFromFile starts a set from a file Doc Tender filed as discovery. It returns an
// error only for trouble worth a retry (the core can't be reached); a file that isn't a
// discovery document on a matter, or already started a set, does nothing.
func (s *Server) autoStartFromFile(ctx context.Context, fileID string) error {
	if fileID == "" || s.c.DB == nil {
		return nil
	}
	if seen, err := s.autoStartedBefore(ctx, fileID, autoStartDirection); err != nil || seen {
		return err
	}
	if !s.reminderSettingsNow(ctx).AutoParse {
		return nil
	}
	f, err := s.getFile(ctx, "", fileID)
	switch {
	case isStatus(err, http.StatusNotFound), isStatus(err, http.StatusForbidden), isStatus(err, http.StatusUnprocessableEntity):
		return nil // not a file Discovery can read: a category or an inaccessible file
	case err != nil:
		return err
	}
	if f.matter() == "" || f.TrashedAt != nil || f.Library || !s.isDiscoveryFile(ctx, f) {
		return nil
	}
	md, err := s.markdownRendition(ctx, "", fileID)
	if err != nil {
		var ie *inputError
		if errors.As(err, &ie) {
			return nil // no Markdown copy yet; Doc Tender's next filing event tries again
		}
		return err
	}
	matterID := f.matter()
	creator := s.autoStartCreator(ctx, matterID)
	if creator == "" {
		s.logf("discovery: file %s was filed as discovery, but its matter has no responsible attorney and the notify list is empty, so no set was started", fileID)
		return nil
	}
	id := s.id()
	in := createSetInput{MatterID: matterID, FileID: fileID, Direction: autoStartDirection}
	started := false
	err = s.withFileStartLock(ctx, fileID, autoStartDirection, func(ctx context.Context) error {
		// Checked again holding the lock: a person may have started a set from the file,
		// or the same event may be running twice.
		if seen, err := s.autoStartedBefore(ctx, fileID, autoStartDirection); err != nil || seen {
			return err
		}
		if err := s.insertStartedSet(ctx, viewer{UserID: creator}, id, in, "", f, md); err != nil {
			return err
		}
		if _, err := s.c.DB.ExecContext(ctx, `
INSERT INTO file_auto_starts (file_id, direction, set_id, started_at) VALUES ($1, $2, $3, $4)`,
			fileID, autoStartDirection, id, s.now()); err != nil {
			return err
		}
		started = true
		return nil
	})
	if err != nil || !started {
		return err
	}
	if err := s.writeEvent(ctx, "", "discovery.set_started", matterID, "Started a discovery set from a document filed as discovery"); err != nil {
		s.logf("discovery: writeEvent set_started: %v", err)
	}
	if err := s.notifySet(ctx, matterID, id, ".set_auto_started", autoStartTitle); err != nil {
		s.logf("discovery: notify set_auto_started: %v", err)
	}
	if s.c.ProcessSync {
		if err := s.runProcessing(ctx, "", id); err != nil {
			s.logf("discovery: process %s: %v", id, err)
		}
		return nil
	}
	go func() {
		if err := s.runProcessing(context.Background(), "", id); err != nil {
			s.logf("discovery: process %s: %v", id, err)
		}
	}()
	return nil
}

// forgetAutoStarts drops a trashed file's record of a set staff deleted, so the record
// doesn't hold the file in the core.
func (s *Server) forgetAutoStarts(ctx context.Context, fileID string) error {
	if fileID == "" || s.c.DB == nil {
		return nil
	}
	_, err := s.c.DB.ExecContext(ctx, `DELETE FROM file_auto_starts WHERE file_id = $1 AND set_id IS NULL`, fileID)
	return err
}

// autoStart is a set's automatic start, as the endpoints answer it.
type autoStart struct {
	SetID         string     `json:"set_id"`
	AutoStarted   bool       `json:"auto_started"`
	FileID        string     `json:"file_id,omitempty"`
	StartedAt     *time.Time `json:"started_at,omitempty"`
	TypeChecked   bool       `json:"type_checked"`
	TypeCheckedBy string     `json:"type_checked_by,omitempty"`
	TypeCheckedAt *time.Time `json:"type_checked_at,omitempty"`
	ParsedType    string     `json:"parsed_type"`
	Type          string     `json:"type"`
	Waiting       bool       `json:"waiting_for_review"`
	CanDelete     bool       `json:"can_delete"`
}

// autoStartFor reads a set's automatic start.
func (s *Server) autoStartFor(ctx context.Context, set setRow) (autoStart, error) {
	a := autoStart{SetID: set.ID, ParsedType: set.SetType, Type: set.EffectiveType()}
	var started time.Time
	var by sql.NullString
	var at sql.NullTime
	err := s.c.DB.QueryRowContext(ctx, `
SELECT file_id, started_at, type_checked_by, type_checked_at FROM file_auto_starts WHERE set_id = $1`, set.ID).Scan(&a.FileID, &started, &by, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return a, nil
	}
	if err != nil {
		return a, err
	}
	a.AutoStarted, a.StartedAt = true, &started
	if at.Valid {
		a.TypeChecked, a.TypeCheckedBy, a.TypeCheckedAt = true, by.String, &at.Time
	}
	a.Waiting = !a.TypeChecked
	a.CanDelete = autoStartDeletable(set)
	return a, nil
}

// autoStartDeletable reports whether a set started automatically can still be deleted: it
// hasn't gone to the client.
func autoStartDeletable(set setRow) bool {
	if set.SharedAt.Valid {
		return false
	}
	switch set.Status {
	case "processing", "ready", "failed", "source_trashed":
		return true
	}
	return false
}

func (s *Server) getAutoStart(w http.ResponseWriter, r *http.Request, v viewer) {
	set, err := s.requireSet(r.Context(), v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	a, err := s.autoStartFor(r.Context(), set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

// typeCheckInput is the body confirmTypeCheck reads. Type left out keeps the type the
// parse found.
type typeCheckInput struct {
	Type string `json:"type" enum:"interrogatories,requests_for_production,requests_for_admission,mixed"`
}

// confirmTypeCheck records that staff checked a set's type, changing it when they picked
// another.
func (s *Server) confirmTypeCheck(w http.ResponseWriter, r *http.Request, v viewer) {
	var in typeCheckInput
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
	a, err := s.autoStartFor(ctx, set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !a.AutoStarted {
		s.fail(w, r, conflict("This set wasn't started from a document filed as discovery, so there is no type to check."))
		return
	}
	if in.Type != "" {
		if dir, ok := startTypeDirection(in.Type); !ok || dir != autoStartDirection {
			s.fail(w, r, unprocessable("type must be interrogatories, requests_for_production, requests_for_admission or mixed", nil))
			return
		}
	}
	now := s.now()
	if in.Type != "" && in.Type != set.EffectiveType() {
		if _, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET type_override = $2, updated_at = $3 WHERE id = $1`, set.ID, in.Type, now); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if _, err := s.c.DB.ExecContext(ctx, `UPDATE file_auto_starts SET type_checked_by = $2, type_checked_at = $3 WHERE set_id = $1`, set.ID, v.UserID, now); err != nil {
		s.fail(w, r, err)
		return
	}
	if set, err = s.loadSet(ctx, set.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	if a, err = s.autoStartFor(ctx, set); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, a)
}

// deleteAutoStarted deletes a set Discovery started automatically, before it goes to the
// client. Its two core deadlines are marked waived; the file never starts a set automatically
// again.
func (s *Server) deleteAutoStarted(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	a, err := s.autoStartFor(ctx, set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !a.AutoStarted {
		s.fail(w, r, conflict("Only a set started from a document filed as discovery can be deleted here."))
		return
	}
	if !a.CanDelete {
		s.fail(w, r, conflict("This set has gone to the client, so it can't be deleted."))
		return
	}
	var clientDeadline sql.NullString
	if err := s.c.DB.QueryRowContext(ctx, `SELECT client_deadline_id FROM set_deadlines WHERE set_id = $1`, set.ID).Scan(&clientDeadline); err != nil && !errors.Is(err, sql.ErrNoRows) {
		s.fail(w, r, err)
		return
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer tx.Rollback()
	now := s.now()
	// Each deadline to waive is recorded with the delete, so a waiver the core doesn't take
	// now is tried again by the hourly check.
	for _, id := range []sql.NullString{set.DeadlineID, clientDeadline} {
		if !id.Valid || id.String == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO deadline_waivers (deadline_id, set_id, matter_id, requested_by, requested_at)
VALUES ($1, $2, $3, $4, $5) ON CONFLICT (deadline_id) DO NOTHING`, id.String, set.ID, set.MatterID, v.UserID, now); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE file_auto_starts SET deleted_by = $2, deleted_at = $3 WHERE set_id = $1`, set.ID, v.UserID, now); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sets WHERE id = $1`, set.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := tx.Commit(); err != nil {
		s.fail(w, r, err)
		return
	}
	waiting, err := s.waiveOutstanding(ctx, v.Token, set.ID)
	if err != nil {
		// The rows are still there, so the hourly check tries them.
		s.logf("discovery: waive deadlines after deleting set %s: %v", set.ID, err)
		waiting = -one
	}
	if err := s.writeEvent(ctx, v.Token, "discovery.set_deleted", set.MatterID, "Deleted a discovery set started from a document filed as discovery"); err != nil {
		s.logf("discovery: writeEvent set_deleted: %v", err)
	}
	msg := "Deleted the set. The document stays on the matter and won't start a set automatically again."
	switch {
	case waiting < zero:
		msg += " Discovery couldn't check that its deadlines were marked waived; it tries again within the hour."
		waiting = zero
		if err := s.c.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM deadline_waivers WHERE set_id = $1`, set.ID).Scan(&waiting); err != nil {
			s.logf("discovery: count deadline waivers for set %s: %v", set.ID, err)
		}
	case waiting == one:
		msg += " One of its deadlines isn't marked waived yet; Discovery tries again within the hour."
	case waiting > one:
		msg += fmt.Sprintf(" %d of its deadlines aren't marked waived yet; Discovery tries again within the hour.", waiting)
	}
	s.done(w, r, http.StatusOK, map[string]any{"deleted": true, "set_id": set.ID, "matter_id": set.MatterID,
		"deadlines_waiting": waiting, "message": msg})
}

// waiveOutstanding marks waived the core deadlines in deadline_waivers, every one or only
// those of setID, as the person behind tok (the module itself when tok is ""). A waiver
// the core takes, or whose deadline the core no longer has, leaves the table; one that
// fails stays with its error for the next hourly check. It returns how many still wait.
func (s *Server) waiveOutstanding(ctx context.Context, tok, setID string) (int, error) {
	return s.waiveOutstandingVisible(ctx, tok, setID, nil)
}

// waiveOutstandingVisible scopes waiveOutstanding to matters in visible when visible is
// non-nil, so a viewer-triggered check touches only matters the viewer can see.
func (s *Server) waiveOutstandingVisible(ctx context.Context, tok, setID string, visible map[string]coreMatter) (int, error) {
	q, args := `SELECT deadline_id, matter_id FROM deadline_waivers ORDER BY requested_at, deadline_id`, []any{}
	if setID != "" {
		q, args = `SELECT deadline_id, matter_id FROM deadline_waivers WHERE set_id = $1 ORDER BY requested_at, deadline_id`, []any{setID}
	}
	rows, err := s.c.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return zero, err
	}
	var ids []string
	for rows.Next() {
		var id, matterID string
		if err := rows.Scan(&id, &matterID); err != nil {
			rows.Close()
			return zero, err
		}
		if visible != nil {
			if _, ok := visible[matterID]; !ok {
				continue
			}
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return zero, err
	}
	waiting := zero
	for _, id := range ids {
		err := s.call(ctx, http.MethodPatch, "/api/v1/deadlines/"+url.PathEscape(id), tok, map[string]any{"status": "waived"}, nil)
		if err == nil || isStatus(err, http.StatusNotFound) {
			if _, err := s.c.DB.ExecContext(ctx, `DELETE FROM deadline_waivers WHERE deadline_id = $1`, id); err != nil {
				return waiting, err
			}
			continue
		}
		waiting++
		s.logf("discovery: waive deadline %s: %v", id, err)
		if _, err := s.c.DB.ExecContext(ctx, `
UPDATE deadline_waivers SET tries = tries + 1, last_error = $2, last_tried_at = $3 WHERE deadline_id = $1`, id, err.Error(), s.now()); err != nil {
			return waiting, err
		}
	}
	return waiting, nil
}

// autoStartPanel is the set page's notice for a set waiting for its type check.
type autoStartPanel struct {
	SetID   string
	Types   []typeChoice
	Confirm action
	Delete  *action
}

// autoStartPanelFor builds the notice, or nil when the set isn't waiting for its type
// check.
func (s *Server) autoStartPanelFor(ctx context.Context, set setRow) *autoStartPanel {
	a, err := s.autoStartFor(ctx, set)
	if err != nil {
		s.logf("discovery: auto start for %s: %v", set.ID, err)
		return nil
	}
	if !a.Waiting {
		return nil
	}
	p := &autoStartPanel{SetID: set.ID,
		Confirm: action{Label: "Confirm the type", Kind: "primary", API: "sets/" + set.ID + "/type-check", Return: "/sets/" + set.ID}}
	for _, t := range startTypes {
		if t.Direction != autoStartDirection {
			continue
		}
		p.Types = append(p.Types, typeChoice{Key: t.Key, Label: t.Label, Help: typeHelp[t.Key], Checked: t.Key == a.Type})
	}
	if a.CanDelete {
		p.Delete = &action{Label: "Delete this set", Kind: "danger", API: "sets/" + set.ID + "/auto-start/delete",
			Return: "/matter?matter_id=" + url.QueryEscape(set.MatterID) + "&message=" + url.QueryEscape("Deleted the set. The document stays on the matter.")}
	}
	return p
}
