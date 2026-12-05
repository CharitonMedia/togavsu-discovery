package discovery

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu-discovery/internal/modkit"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestHandleEventQueuesAndDedupesAtomically(t *testing.T) {
	db := openEventDB(t)
	s := &Server{c: Config{
		DB:          db,
		ProcessSync: true,
		Now:         func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) },
	}}
	ev := modkit.EventPayload{ID: "ev-1", Action: "noop.action", RecordID: "f1"}
	handled, err := s.handleEvent(context.Background(), ev)
	if err != nil || !handled {
		t.Fatalf("first: handled=%v err=%v", handled, err)
	}
	var status string
	var n int
	if err := db.QueryRow(`SELECT COUNT(*), MAX(status) FROM received_events WHERE event_id = $1`, ev.ID).Scan(&n, &status); err != nil || n != 1 {
		t.Fatalf("delivery rows %d %v", n, err)
	}
	if status != "done" {
		t.Fatalf("status=%q, want done after successful sync act", status)
	}
	handled, err = s.handleEvent(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	if handled {
		t.Fatal("duplicate delivery must not act")
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM received_events WHERE event_id = $1`, ev.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("delivery rows after dup %d %v", n, err)
	}
}

func TestHandleEventReturnsBeforeBackgroundWork(t *testing.T) {
	db := openEventDB(t)
	s := &Server{c: Config{
		DB:          db,
		ProcessSync: false,
		Now:         func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) },
	}}
	ev := modkit.EventPayload{ID: "ev-async", Action: "noop.action", RecordID: "f1"}
	handled, err := s.handleEvent(context.Background(), ev)
	if err != nil || !handled {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
	var status string
	var n int
	if err := db.QueryRow(`SELECT COUNT(*), MAX(status) FROM received_events WHERE event_id = $1`, ev.ID).Scan(&n, &status); err != nil || n != 1 {
		t.Fatalf("claimed before return %d %v", n, err)
	}
	if status != "pending" {
		t.Fatalf("status=%q, want pending until the worker succeeds", status)
	}
}

func TestEventWorkerRetriesFailedEventWithoutNewWake(t *testing.T) {
	db := openEventDB(t)
	var calls atomic.Int32
	s := &Server{c: Config{
		DB:          db,
		ProcessSync: false,
		Now:         func() time.Time { return time.Now().UTC() },
		EventHandler: func(ctx context.Context, ev modkit.EventPayload) error {
			if calls.Add(1) == 1 {
				return errors.New("boom once")
			}
			return nil
		},
	}}
	s.startEventWorker()
	t.Cleanup(func() {
		if s.workerCancel != nil {
			s.workerCancel()
		}
	})
	ev := modkit.EventPayload{ID: "ev-timer-retry", Action: "file.updated", RecordID: "f1"}
	handled, err := s.handleEvent(context.Background(), ev)
	if err != nil || !handled {
		t.Fatalf("queue: handled=%v err=%v", handled, err)
	}
	deadline := time.Now().Add(eventBackoffDelay(1) + eventBackoffDelay(1) + eventBackoffDelay(1))
	for {
		var status string
		if err := db.QueryRow(`SELECT status FROM received_events WHERE event_id = $1`, ev.ID).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == "done" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("status=%q calls=%d; worker did not retry on its timer", status, calls.Load())
		}
		time.Sleep(eventBackoffDelay(1) / time.Duration(one<<2))
	}
	if calls.Load() < 2 {
		t.Fatalf("calls=%d, want at least 2 (fail then retry)", calls.Load())
	}
}

func TestFailingHandlerLeavesPendingThenLaterClaimCompletes(t *testing.T) {
	db := openEventDB(t)
	var calls atomic.Int32
	now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	s := &Server{c: Config{
		DB:          db,
		ProcessSync: true,
		Now:         func() time.Time { return now },
		EventHandler: func(ctx context.Context, ev modkit.EventPayload) error {
			if calls.Add(1) == 1 {
				return errors.New("boom")
			}
			return nil
		},
	}}
	ev := modkit.EventPayload{ID: "ev-retry", Action: "file.updated", RecordID: "f1"}
	handled, err := s.handleEvent(context.Background(), ev)
	if !handled {
		t.Fatal("expected handled")
	}
	if err == nil {
		t.Fatal("expected first act to fail")
	}
	var status string
	var attempts int
	var lastErr string
	var next sql.NullTime
	if err := db.QueryRow(`SELECT status, attempts, last_error, next_attempt_at FROM received_events WHERE event_id = $1`, ev.ID).
		Scan(&status, &attempts, &lastErr, &next); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || attempts != 1 || lastErr == "" || !next.Valid {
		t.Fatalf("after fail: status=%q attempts=%d last_error=%q next=%v", status, attempts, lastErr, next)
	}
	// Not due yet: claim must skip.
	did, err := s.claimAndProcessOne(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if did {
		t.Fatal("claim must skip rows not yet due")
	}
	now = next.Time
	if err := s.processEventByID(context.Background(), ev.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT status, attempts, last_error FROM received_events WHERE event_id = $1`, ev.ID).
		Scan(&status, &attempts, &lastErr); err != nil {
		t.Fatal(err)
	}
	if status != "done" || lastErr != "" {
		t.Fatalf("after reclaim: status=%q attempts=%d last_error=%q", status, attempts, lastErr)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls=%d, want 2", calls.Load())
	}
}

func TestFailingEventBacksOffDoesNotBlockAndEndsFailed(t *testing.T) {
	db := openEventDB(t)
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	s := &Server{c: Config{
		DB:  db,
		Now: func() time.Time { return now },
		EventHandler: func(ctx context.Context, ev modkit.EventPayload) error {
			if ev.ID == "ev-bad" {
				return errors.New("always fail")
			}
			return nil
		},
	}}
	bad := modkit.EventPayload{ID: "ev-bad", Action: "file.updated", RecordID: "f-bad"}
	good := modkit.EventPayload{ID: "ev-good", Action: "file.updated", RecordID: "f-good"}
	if handled, err := s.handleEvent(context.Background(), bad); err != nil || !handled {
		t.Fatalf("queue bad: handled=%v err=%v", handled, err)
	}
	if handled, err := s.handleEvent(context.Background(), good); err != nil || !handled {
		t.Fatalf("queue good: handled=%v err=%v", handled, err)
	}
	// Drive claims: bad fails with backoff; good must still complete.
	didBad, err := s.claimAndProcessOne(context.Background())
	if !didBad || err == nil {
		t.Fatalf("bad claim: did=%v err=%v", didBad, err)
	}
	var badStatus string
	var badAttempts int
	var badNext sql.NullTime
	if err := db.QueryRow(`SELECT status, attempts, next_attempt_at FROM received_events WHERE event_id = $1`, bad.ID).
		Scan(&badStatus, &badAttempts, &badNext); err != nil {
		t.Fatal(err)
	}
	if badStatus != "pending" || badAttempts != 1 || !badNext.Valid {
		t.Fatalf("bad after first fail: status=%q attempts=%d next=%v", badStatus, badAttempts, badNext)
	}
	didGood, err := s.claimAndProcessOne(context.Background())
	if err != nil || !didGood {
		t.Fatalf("good must proceed while bad backs off: did=%v err=%v", didGood, err)
	}
	var goodStatus string
	if err := db.QueryRow(`SELECT status FROM received_events WHERE event_id = $1`, good.ID).Scan(&goodStatus); err != nil {
		t.Fatal(err)
	}
	if goodStatus != "done" {
		t.Fatalf("good status=%q, want done", goodStatus)
	}
	// Exhaust retries on the bad event.
	for badAttempts < maxEventAttempts {
		now = badNext.Time
		did, err := s.claimAndProcessOne(context.Background())
		if !did {
			t.Fatalf("expected to claim bad at attempt boundary, attempts=%d", badAttempts)
		}
		if err == nil {
			t.Fatal("expected failure")
		}
		if err := db.QueryRow(`SELECT status, attempts, next_attempt_at FROM received_events WHERE event_id = $1`, bad.ID).
			Scan(&badStatus, &badAttempts, &badNext); err != nil {
			t.Fatal(err)
		}
	}
	if badStatus != "failed" || badAttempts != maxEventAttempts {
		t.Fatalf("final bad: status=%q attempts=%d want failed/%d", badStatus, badAttempts, maxEventAttempts)
	}
}

func TestFileTrashedMarksOnlyUnsubmittedSourceTrashed(t *testing.T) {
	db := openEventDB(t)
	s := &Server{c: Config{
		DB:          db,
		ProcessSync: true,
		Now:         func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) },
	}}
	now := s.now()
	suf := modkit.RandomHex()[:8]
	userID := "u-" + suf
	matterID := "m-" + suf
	fileID := "file-trash-" + suf
	if _, err := db.Exec(`INSERT INTO core.users (id) VALUES ($1)`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO core.matters (id) VALUES ($1)`, matterID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO core.files (id) VALUES ($1)`, fileID); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		id, status string
	}{
		{"set-ready-" + suf, "ready"},
		{"set-submitted-" + suf, "submitted"},
		{"set-firm-" + suf, "firm_reviewed"},
	} {
		if _, err := db.Exec(`INSERT INTO sets (
  id, matter_id, source_file_id, direction, set_type, status, created_by, created_at, updated_at)
VALUES ($1,$2,$3,'requests_received','interrogatories',$4,$5,$6,$6)`, row.id, matterID, fileID, row.status, userID, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.markSourceTrashed(context.Background(), fileID); err != nil {
		t.Fatal(err)
	}
	var ready, submitted, firm string
	_ = db.QueryRow(`SELECT status FROM sets WHERE id = $1`, "set-ready-"+suf).Scan(&ready)
	_ = db.QueryRow(`SELECT status FROM sets WHERE id = $1`, "set-submitted-"+suf).Scan(&submitted)
	_ = db.QueryRow(`SELECT status FROM sets WHERE id = $1`, "set-firm-"+suf).Scan(&firm)
	if ready != "source_trashed" {
		t.Fatalf("ready=%q, want source_trashed", ready)
	}
	if submitted != "submitted" || firm != "firm_reviewed" {
		t.Fatalf("submitted=%q firm=%q; review flags must stay", submitted, firm)
	}
}

func openEventDB(t *testing.T) *sql.DB {
	t.Helper()
	base := os.Getenv("TOGAVSU_TEST_DATABASE_URL")
	if base == "" {
		t.Fatal("TOGAVSU_TEST_DATABASE_URL is required")
	}
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	schema := "mod_discovery_ev_" + modkit.RandomHex()[:12]
	if _, err := admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`) })
	// Stub core tables the migrations reference (ON DELETE RESTRICT FKs). Drop only
	// tables this helper created so parallel suites that share core are left alone.
	if _, err := admin.Exec(`CREATE SCHEMA IF NOT EXISTS core`); err != nil {
		t.Fatal(err)
	}
	type stub struct {
		name, ddl string
	}
	stubs := []stub{
		{"users", `CREATE TABLE core.users (id TEXT PRIMARY KEY)`},
		{"matters", `CREATE TABLE core.matters (id TEXT PRIMARY KEY)`},
		{"files", `CREATE TABLE core.files (id TEXT PRIMARY KEY)`},
		{"deadlines", `CREATE TABLE core.deadlines (id TEXT PRIMARY KEY)`},
		{"contacts", `CREATE TABLE core.contacts (id TEXT PRIMARY KEY)`},
	}
	var created []string
	for _, st := range stubs {
		var exists bool
		if err := admin.QueryRow(`
SELECT EXISTS (
  SELECT 1 FROM information_schema.tables
   WHERE table_schema = 'core' AND table_name = $1
)`, st.name).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists {
			continue
		}
		if _, err := admin.Exec(st.ddl); err != nil {
			t.Fatal(err)
		}
		created = append(created, st.name)
	}
	t.Cleanup(func() {
		for i := len(created) - one; i >= zero; i-- {
			_, _ = admin.Exec(`DROP TABLE IF EXISTS core.` + created[i] + ` CASCADE`)
		}
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	applyPackageMigrations(t, db)
	return db
}

func applyPackageMigrations(t *testing.T, db *sql.DB) {
	t.Helper()
	root := filepath.Join("package", "migrations")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".sql" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(raw)); err != nil {
			t.Fatalf("migration %s: %v", e.Name(), err)
		}
	}
}
