package discovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Starting a set (slice A, PRD-2 section 2): the type staff picked on the ROGs / RFP
// menu, one set per file and direction, and the deadlines a new set of requests starts
// with.

// startTypes are the choices on the ROGs / RFP menu, in menu order, with the direction
// each starts.
var startTypes = []struct {
	Key, Label, Direction string
}{
	{"interrogatories", "Interrogatories", "requests_received"},
	{"requests_for_production", "Requests for production", "requests_received"},
	{"requests_for_admission", "Requests for admission", "requests_received"},
	{"mixed", "Mixed", "requests_received"},
	{"answers_received", "Answers received", "answers_received"},
}

func startTypeDirection(key string) (string, bool) {
	for _, t := range startTypes {
		if t.Key == key {
			return t.Direction, true
		}
	}
	return "", false
}

// startType checks the direction and the type staff picked, fills the direction in from
// the type when it was left out, and returns the type to store as the set's type
// (requests only; empty when none was picked).
func startType(in *createSetInput) (string, error) {
	if in.Type != "" {
		dir, ok := startTypeDirection(in.Type)
		if !ok {
			return "", unprocessable("type must be interrogatories, requests_for_production, requests_for_admission, mixed or answers_received", nil)
		}
		if in.Direction == "" {
			in.Direction = dir
		}
		if in.Direction != dir {
			return "", unprocessable("type "+in.Type+" doesn't go with direction "+in.Direction, nil)
		}
	}
	if in.Direction != "requests_received" && in.Direction != "answers_received" {
		return "", unprocessable("direction must be requests_received or answers_received", nil)
	}
	if in.Direction == "requests_received" {
		return in.Type, nil
	}
	return "", nil
}

// setForFile is the set a file already started in a direction, or "".
func (s *Server) setForFile(ctx context.Context, fileID, direction string) (string, error) {
	var id string
	err := s.c.DB.QueryRowContext(ctx, `
SELECT id FROM sets WHERE source_file_id = $1 AND direction = $2 ORDER BY created_at LIMIT 1`, fileID, direction).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// secondSetMessage is what staff read when a file already started a set.
const secondSetMessage = "This document already started a set, so Discovery opened that set instead of starting a second one."

// refuseSecondSet answers a start for a file that already has a set in that direction:
// a form goes to the set it started with a message saying so, and an agent gets 409
// with the set's id and page.
func (s *Server) refuseSecondSet(w http.ResponseWriter, r *http.Request, existing string) {
	if wantsPage(r) != "" {
		q := url.Values{"context": {contextToken(r)}, "message": {secondSetMessage}}
		http.Redirect(w, r, Prefix+"/sets/"+url.PathEscape(existing)+"?"+q.Encode(), http.StatusSeeOther)
		return
	}
	writeJSON(w, http.StatusConflict, map[string]any{"code": "set_exists", "message": secondSetMessage,
		"existing_set_id": existing, "existing_set_page": Prefix + "/sets/" + existing})
}

// fileStartLockKey maps a file and direction to a Postgres advisory-lock key.
func fileStartLockKey(fileID, direction string) int64 {
	sum := sha256.Sum256([]byte("discovery:file-start:" + fileID + ":" + direction))
	return int64(binary.BigEndian.Uint64(sum[:binary.Size(uint64(zero))]))
}

// withFileStartLock runs fn holding the lock for one file and direction.
func (s *Server) withFileStartLock(ctx context.Context, fileID, direction string, fn func(context.Context) error) error {
	conn, err := s.c.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	key := fileStartLockKey(fileID, direction)
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, key); err != nil {
		return err
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, key)
	}()
	return fn(ctx)
}

// startDeadlines are the deadlines a new set of requests starts with.
type startDeadlines struct {
	Received  time.Time
	FirmDue   string
	FirmID    string
	ClientDue string
	ClientID  string
	Firm      time.Time
	Client    time.Time
}

// startDeadlines makes the two core deadlines for a new set of requests, counted from
// the day the served file was uploaded in the firm's time zone.
func (s *Server) startDeadlines(ctx context.Context, v viewer, matterID, title string, f coreFile) (startDeadlines, error) {
	loc := s.firmLocation(ctx, v.Token)
	received, ok := receivedOn(f.CreatedAt, loc)
	if !ok {
		received = dateIn(s.now(), loc)
	}
	res := calcDeadlines(deadlineInput{Received: received, Basis: basisReceived}, s.deadlineRules(ctx))
	out := startDeadlines{Received: received, Firm: res.Firm, Client: res.Client,
		FirmDue: dateText(res.Firm), ClientDue: dateText(res.Client)}
	firmTitle := "Discovery response: " + title
	clientTitle := "Client answers due: " + title
	key := sha256.Sum256([]byte("discovery:start-deadlines:" + matterID + ":" + f.ID))
	if v.Token == "" {
		// Service-principal auto-start creates the pair through POST /api/v1/deadlines,
		// because /api/v1/deadlines:bulk requires a viewer context.
		var err error
		if out.FirmID, err = s.createDeadline(ctx, "", matterID, firmTitle, out.FirmDue, v.UserID, fmt.Sprintf("%x:firm", key)); err != nil {
			return out, err
		}
		if out.ClientID, err = s.createDeadline(ctx, "", matterID, clientTitle, out.ClientDue, v.UserID, fmt.Sprintf("%x:client", key)); err != nil {
			_ = s.call(ctx, http.MethodPatch, "/api/v1/deadlines/"+url.PathEscape(out.FirmID), "", map[string]any{"status": "waived"}, nil)
			return out, err
		}
		return out, nil
	}
	payload, err := json.Marshal(map[string]any{"items": []map[string]string{
		{"matter_id": matterID, "title": firmTitle, "due_on": out.FirmDue, "responsible_user_id": v.UserID},
		{"matter_id": matterID, "title": clientTitle, "due_on": out.ClientDue, "responsible_user_id": v.UserID},
	}})
	if err != nil {
		return out, err
	}
	// Core creates the pair in one transaction and replays the same start request
	// if its local set transaction needs to be retried.
	resp, err := s.request(ctx, http.MethodPost, "/api/v1/deadlines:bulk", v.Token, map[string]string{
		"Content-Type": "application/json", "Idempotency-Key": fmt.Sprintf("%x", key),
	}, bytes.NewReader(payload))
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	var batch struct {
		Data []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&batch); err != nil {
		return out, err
	}
	for _, deadline := range batch.Data {
		switch deadline.Title {
		case firmTitle:
			out.FirmID = deadline.ID
		case clientTitle:
			out.ClientID = deadline.ID
		}
	}
	if out.FirmID == "" || out.ClientID == "" || out.FirmID == out.ClientID {
		return out, errors.New("core did not return both discovery deadlines")
	}
	return out, nil
}

// insertStartedSet writes a new set, its deadlines and its text. Called holding the
// file's start lock.
func (s *Server) insertStartedSet(ctx context.Context, v viewer, id string, in createSetInput, override string, f coreFile, md string) error {
	now := s.now()
	title := "Discovery set"
	var due, deadlineID, overrideArg any
	if override != "" {
		overrideArg = override
	}
	var dl startDeadlines
	if in.Direction == "answers_received" {
		title = "Answers received"
	} else {
		// Requests received owe a response: a core deadline on the matter, linked to the
		// set, and a second one for the client's answers. Both count from the day the
		// served file was uploaded, in the firm's time zone, until processing reads the
		// certificate of service (applyService).
		var err error
		if dl, err = s.startDeadlines(ctx, v, in.MatterID, title, f); err != nil {
			return err
		}
		due, deadlineID = dl.FirmDue, dl.FirmID
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
INSERT INTO sets (id, matter_id, source_file_id, direction, set_type, type_override, status, title, response_deadline, deadline_id, created_by, created_at, updated_at)
VALUES ($1,$2,$3,$4,'unknown',$5,'processing',$6,$7::date,$8,$9,$10,$10)`,
		id, in.MatterID, in.FileID, in.Direction, overrideArg, title, due, deadlineID, v.UserID, now); err != nil {
		return err
	}
	if in.Direction == "requests_received" {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO set_deadlines (set_id, received_on, basis, firm_calculated, client_calculated, client_due_date, client_deadline_id, updated_at)
VALUES ($1, $2::date, 'received', $3::date, $4::date, $4::date, $5, $6)`,
			id, dateText(dl.Received), dateArg(dl.Firm), dateArg(dl.Client), dl.ClientID, now); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO set_texts (set_id, definitions, instructions, markdown_body, updated_at) VALUES ($1,'','',$2,$3)`,
		id, md, now); err != nil {
		return err
	}
	return tx.Commit()
}
