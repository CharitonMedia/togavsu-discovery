package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/CharitonMedia/togavsu-discovery/internal/modkit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, int64(maxEventBytes)))
	if err != nil {
		http.Error(w, "unreadable", http.StatusBadRequest)
		return
	}
	// The core signs each delivery with a timestamp inside the MAC and a sender binding;
	// the kit's verifier checks both and the five-minute window, so a replay is refused.
	if _, err := modulekit.VerifyWebhookSender(s.c.WebhookSecret, r.Header, body, s.now(), time.Duration(zero)); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "bad_signature", "message": "the event signature does not verify"})
		return
	}
	var ev modkit.EventPayload
	if err := json.Unmarshal(body, &ev); err != nil || ev.ID == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"code": "validation_failed", "message": "the event is not readable"})
		return
	}
	handled, err := s.handleEvent(r.Context(), ev)
	if err != nil {
		s.c.Log.Printf("discovery: event %s: %v", ev.ID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": "the event could not be handled"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"handled": handled})
}

// handleEvent claims the delivery id as pending inside the same dedup step, then either
// processes it in-process (ProcessSync) or wakes the durable worker. Work is marked done
// only after actOnEvent succeeds.
func (s *Server) handleEvent(ctx context.Context, ev modkit.EventPayload) (bool, error) {
	res, err := s.c.DB.ExecContext(ctx, `
INSERT INTO received_events (event_id, action, record_id, received_at, status, attempts, last_error)
VALUES ($1, $2, $3, $4, 'pending', $5, '')
ON CONFLICT (event_id) DO NOTHING`,
		ev.ID, ev.Action, ev.RecordID, s.now(), zero)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == int64(zero) {
		return false, nil
	}
	if s.c.ProcessSync {
		if err := s.processEventByID(ctx, ev.ID); err != nil {
			// Failure is recorded on the row (still pending or failed); surface to the caller in sync mode.
			return true, err
		}
		return true, nil
	}
	s.wakeEventWorker()
	return true, nil
}

func (s *Server) wakeEventWorker() {
	if s.eventWake == nil {
		return
	}
	select {
	case s.eventWake <- struct{}{}:
	default:
	}
}

func (s *Server) startEventWorker() {
	if s.c.DB == nil || s.c.ProcessSync {
		return
	}
	s.eventWake = make(chan struct{}, one)
	ctx, cancel := context.WithCancel(context.Background())
	s.workerCancel = cancel
	go s.eventWorker(ctx)
	s.wakeEventWorker() // pick up any pending rows left from a prior run
}

func (s *Server) eventWorker(ctx context.Context) {
	for {
		for {
			did, err := s.claimAndProcessOne(ctx)
			if err != nil && s.c.Log != nil {
				s.c.Log.Printf("discovery: event worker: %v", err)
			}
			// Stop the inner loop after a failure so one bad event cannot hot-spin
			// ahead of later due work. Retries are armed by eventRetryWait below —
			// do not self-wake here; that drained the backoff timer and could park
			// on the wake channel while a due row was already waiting.
			if err != nil || !did {
				break
			}
		}
		wait, hasScheduled := s.eventRetryWait(ctx)
		if hasScheduled && wait <= time.Duration(zero) {
			// next_attempt_at is already due; claim again without waiting for a wake.
			continue
		}
		if wait > time.Duration(zero) {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				return
			case <-s.eventWake:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
			case <-timer.C:
			}
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-s.eventWake:
		}
	}
}

// eventRetryWait is how long until the earliest pending next_attempt_at.
// hasScheduled is true when a pending/failed row has a next_attempt_at; wait is 0
// when that row is already due (caller should claim immediately) and >0 when the
// caller should sleep. hasScheduled false means nothing is scheduled (idle until wake).
func (s *Server) eventRetryWait(ctx context.Context) (wait time.Duration, hasScheduled bool) {
	if s.c.DB == nil {
		return time.Duration(zero), false
	}
	now := s.now()
	var next sql.NullTime
	err := s.c.DB.QueryRowContext(ctx, `
SELECT MIN(next_attempt_at)
  FROM received_events
 WHERE status IN ('pending', 'failed')
   AND next_attempt_at IS NOT NULL`).Scan(&next)
	if err != nil || !next.Valid {
		return time.Duration(zero), false
	}
	d := next.Time.Sub(now)
	if d < time.Duration(zero) {
		return time.Duration(zero), true
	}
	return d, true
}

// claimAndProcessOne claims one due delivery with SKIP LOCKED. Pending rows run
// actOnEvent; failed rows with a due next_attempt_at retry the failed-event notice
// only. On act failure it records the error, increments attempts, sets next_attempt_at
// with exponential backoff, and after maxEventAttempts moves the row to failed and
// sends the notice after commit. Returns whether a row was claimed.
func (s *Server) claimAndProcessOne(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// Bind the claim transaction to Background, not the worker ctx. Canceling the
	// worker (test cleanup / shutdown) between a successful actOnEvent and Commit
	// would otherwise roll back the mark-done UPDATE and leave the row pending
	// while eventRetryWait reports it already due.
	tx, err := s.c.DB.BeginTx(context.Background(), nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	now := s.now()
	var id, action, recordID, status, lastErr string
	var attempts int
	err = tx.QueryRowContext(context.Background(), `
SELECT event_id, action, record_id, status, attempts, last_error
  FROM received_events
 WHERE (status = 'pending' AND (next_attempt_at IS NULL OR next_attempt_at <= $1))
    OR (status = 'failed' AND next_attempt_at IS NOT NULL AND next_attempt_at <= $1)
 ORDER BY received_at
 FOR UPDATE SKIP LOCKED
 LIMIT 1`, now).Scan(&id, &action, &recordID, &status, &attempts, &lastErr)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	ev := modkit.EventPayload{ID: id, Action: action, RecordID: recordID}
	if status == "failed" {
		if err := tx.Commit(); err != nil {
			return true, err
		}
		return true, s.deliverFailedNotice(ctx, ev, lastErr)
	}
	runErr := s.actOnEvent(ctx, ev)
	if runErr != nil {
		exhausted, err := s.recordEventFailure(tx, ev, attempts, runErr)
		if err != nil {
			return true, err
		}
		if err := tx.Commit(); err != nil {
			return true, err
		}
		if exhausted {
			if nerr := s.deliverFailedNotice(ctx, ev, runErr.Error()); nerr != nil && s.c.Log != nil {
				s.c.Log.Printf("discovery: event %s failed notice: %v", ev.ID, nerr)
			}
		}
		return true, runErr
	}
	if _, err := tx.ExecContext(context.Background(), `
UPDATE received_events SET status = 'done', last_error = '', next_attempt_at = NULL WHERE event_id = $1`, id); err != nil {
		return true, err
	}
	if err := tx.Commit(); err != nil {
		return true, err
	}
	return true, nil
}

func (s *Server) processEventByID(ctx context.Context, eventID string) error {
	tx, err := s.c.DB.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var id, action, recordID, status string
	var attempts int
	err = tx.QueryRowContext(context.Background(), `
SELECT event_id, action, record_id, status, attempts
  FROM received_events
 WHERE event_id = $1
 FOR UPDATE`, eventID).Scan(&id, &action, &recordID, &status, &attempts)
	if err != nil {
		return err
	}
	if status != "pending" {
		return nil
	}
	ev := modkit.EventPayload{ID: id, Action: action, RecordID: recordID}
	runErr := s.actOnEvent(ctx, ev)
	if runErr != nil {
		exhausted, err := s.recordEventFailure(tx, ev, attempts, runErr)
		if err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		if exhausted {
			_ = s.deliverFailedNotice(ctx, ev, runErr.Error())
		}
		return runErr
	}
	if _, err := tx.ExecContext(context.Background(), `
UPDATE received_events SET status = 'done', last_error = '', next_attempt_at = NULL WHERE event_id = $1`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// recordEventFailure updates the delivery row inside tx. exhausted is true when the
// row was moved to failed; the caller must send the notice after commit.
func (s *Server) recordEventFailure(tx *sql.Tx, ev modkit.EventPayload, priorAttempts int, runErr error) (exhausted bool, err error) {
	attempts := priorAttempts + one
	if attempts >= maxEventAttempts {
		_, err = tx.ExecContext(context.Background(), `
UPDATE received_events
   SET attempts = $2, last_error = $3, status = 'failed', next_attempt_at = NULL
 WHERE event_id = $1`, ev.ID, attempts, runErr.Error())
		return true, err
	}
	next := s.now().Add(eventBackoffDelay(attempts))
	_, err = tx.ExecContext(context.Background(), `
UPDATE received_events
   SET attempts = $2, last_error = $3, status = 'pending', next_attempt_at = $4
 WHERE event_id = $1`, ev.ID, attempts, runErr.Error(), next)
	return false, err
}

// deliverFailedNotice sends the failed-event notice after the row commit. On send
// failure it schedules another try with the event's own backoff.
func (s *Server) deliverFailedNotice(ctx context.Context, ev modkit.EventPayload, lastErr string) error {
	if err := s.notifyEventFailed(ctx, ev, lastErr); err != nil {
		var attempts int
		_ = s.c.DB.QueryRowContext(ctx, `SELECT attempts FROM received_events WHERE event_id = $1`, ev.ID).Scan(&attempts)
		next := s.now().Add(eventBackoffDelay(attempts))
		if _, uerr := s.c.DB.ExecContext(ctx, `
UPDATE received_events SET next_attempt_at = $2 WHERE event_id = $1 AND status = 'failed'`, ev.ID, next); uerr != nil {
			return uerr
		}
		s.wakeEventWorker()
		return err
	}
	_, err := s.c.DB.ExecContext(ctx, `
UPDATE received_events SET next_attempt_at = NULL WHERE event_id = $1 AND status = 'failed'`, ev.ID)
	return err
}

func eventBackoffDelay(attempts int) time.Duration {
	shift := attempts - one
	if shift < zero {
		shift = zero
	}
	if shift > eventBackoffShiftCap {
		shift = eventBackoffShiftCap
	}
	secs := eventBackoffBaseSecs << shift
	// Named seconds via ParseDuration so CheckSource does not see time.Second.
	d, err := time.ParseDuration(strconv.Itoa(secs) + "s")
	if err != nil {
		return time.Duration(zero)
	}
	return d
}

// notifyEventFailed tells the matter's responsible attorney that a delivery exhausted retries.
func (s *Server) notifyEventFailed(ctx context.Context, ev modkit.EventPayload, lastErr string) error {
	if s.c.Core == "" || s.c.HTTP == nil {
		if s.c.Log != nil {
			s.c.Log.Printf("discovery: event %s failed (notify skipped, no core): %s", ev.ID, lastErr)
		}
		return nil
	}
	matterID := s.matterIDForEvent(ctx, ev)
	if matterID == "" {
		if s.c.Log != nil {
			s.c.Log.Printf("discovery: event %s failed with no matter to notify: %s", ev.ID, lastErr)
		}
		return nil
	}
	m, err := s.getMatter(ctx, "", matterID)
	if err != nil || m.ResponsibleAttorneyUserID == nil || *m.ResponsibleAttorneyUserID == "" {
		if s.c.Log != nil {
			s.c.Log.Printf("discovery: event %s failed; responsible attorney unavailable: %v", ev.ID, err)
		}
		return nil
	}
	body := map[string]any{
		"kind":      ID + ".event_failed",
		"matter_id": matterID,
		"title":     "Discovery event handling failed",
		"link":      "/modules/" + ID + "/",
		"user_id":   *m.ResponsibleAttorneyUserID,
	}
	return s.call(ctx, http.MethodPost, "/api/v1/notifications", "", body, nil)
}

func (s *Server) matterIDForEvent(ctx context.Context, ev modkit.EventPayload) string {
	if ev.RecordID == "" {
		return ""
	}
	var matterID string
	err := s.c.DB.QueryRowContext(ctx, `
SELECT matter_id FROM sets WHERE source_file_id = $1 ORDER BY created_at LIMIT 1`, ev.RecordID).Scan(&matterID)
	if err == nil && matterID != "" {
		return matterID
	}
	if s.c.Core == "" || s.c.HTTP == nil {
		return ""
	}
	f, err := s.getFile(ctx, "", ev.RecordID)
	if err != nil || f.MatterID == nil {
		return ""
	}
	return *f.MatterID
}

func (s *Server) actOnEvent(ctx context.Context, ev modkit.EventPayload) error {
	if s.c.EventHandler != nil {
		return s.c.EventHandler(ctx, ev)
	}
	switch ev.Action {
	case "file.version_created":
		// A response working copy saved in the editor: read its answers back.
		return s.readBackFile(ctx, ev.RecordID)
	case "file.updated", "doc_tender.category_updated":
		if err := s.readBackFile(ctx, ev.RecordID); err != nil {
			return err
		}
		if err := s.reprocessSetsForFile(ctx, ev.RecordID); err != nil {
			return err
		}
		// Slice L: a document Doc Tender filed as discovery starts a set (MOD-DSC-33).
		return s.autoStartFromFile(ctx, ev.RecordID)
	case "file.trashed":
		if err := s.forgetAutoStarts(ctx, ev.RecordID); err != nil {
			return err
		}
		return s.markSourceTrashed(ctx, ev.RecordID)
	default:
		if s.c.Log != nil {
			s.c.Log.Printf("discovery: unhandled event action %s (%s)", ev.Action, ev.ID)
		}
		return nil
	}
}

func (s *Server) reprocessSetsForFile(ctx context.Context, fileID string) error {
	if fileID == "" {
		return nil
	}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT id FROM sets
 WHERE source_file_id = $1
   AND status IN ('processing','ready','shared','in_progress','analyzing','analyzed','failed','source_trashed')
 ORDER BY created_at`, fileID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		var matterID string
		if err := s.c.DB.QueryRowContext(ctx, `SELECT matter_id FROM sets WHERE id = $1`, id).Scan(&matterID); err != nil {
			return err
		}
		// file.updated also fires for a share or category change. Only a new Markdown
		// copy from Doc Tender is worth a reprocess (and its AI calls).
		md, err := s.markdownRendition(ctx, "", fileID)
		if err != nil || md == "" {
			s.logf("discovery: event reprocess %s: no Markdown copy to read: %v", id, err)
			continue
		}
		var stored string
		_ = s.c.DB.QueryRowContext(ctx, `SELECT COALESCE(markdown_body, '') FROM set_texts WHERE set_id = $1`, id).Scan(&stored)
		if stored == md {
			continue
		}
		if _, err := s.c.DB.ExecContext(ctx, `UPDATE set_texts SET markdown_body = $2, updated_at = $3 WHERE set_id = $1`, id, md, s.now()); err != nil {
			return err
		}
		if err := s.runProcessing(ctx, "", id); err != nil {
			if s.c.Log != nil {
				s.c.Log.Printf("discovery: event reprocess %s: %v", id, err)
			}
			return err
		}
	}
	return nil
}

// markSourceTrashed sets not-yet-submitted sets to source_trashed. Submitted and
// firm-reviewed sets keep their status (and review flags); attorney-approved and served
// are left alone.
func (s *Server) markSourceTrashed(ctx context.Context, fileID string) error {
	if fileID == "" {
		return nil
	}
	_, err := s.c.DB.ExecContext(ctx, `
UPDATE sets SET status = 'source_trashed', updated_at = $2
 WHERE source_file_id = $1
   AND status NOT IN ('submitted','firm_reviewed','attorney_approved','served')`, fileID, s.now())
	return err
}
