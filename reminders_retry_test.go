package discovery

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu-discovery/internal/modkit"
)

// retryTestDB is a module schema with the two tables the retries keep, without the core
// references.
func retryTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db := openProcessDB(t)
	for _, q := range []string{
		`CREATE TABLE set_reminders (set_id TEXT NOT NULL, remind_on DATE NOT NULL, days_before INTEGER NOT NULL, due_on DATE NOT NULL,
  items JSONB NOT NULL DEFAULT '[]', email_status TEXT NOT NULL DEFAULT 'sending', email_message TEXT NOT NULL DEFAULT '',
  text_status TEXT NOT NULL DEFAULT 'sending', text_message TEXT NOT NULL DEFAULT '', sent_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (set_id, remind_on))`,
		`CREATE TABLE deadline_waivers (deadline_id TEXT PRIMARY KEY, set_id TEXT NOT NULL, matter_id TEXT NOT NULL,
  requested_by TEXT NOT NULL, requested_at TIMESTAMPTZ NOT NULL, tries INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '', last_tried_at TIMESTAMPTZ NULL)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func reminderRow(t *testing.T, db *sql.DB, setID, day string) (email, emailMsg, text, textMsg, items string) {
	t.Helper()
	if err := db.QueryRow(`SELECT email_status, email_message, text_status, text_message, items::text FROM set_reminders
 WHERE set_id = $1 AND remind_on = $2::date`, setID, day).Scan(&email, &emailMsg, &text, &textMsg, &items); err != nil {
		t.Fatal(err)
	}
	return
}

// A reminder day is claimed whole once; after that a check gets only the channels that
// failed, never one that went or one another check is sending. A later reminder day lets
// an earlier day's failed channel go without a second try, and says why.
func TestClaimReminderRetriesOnlyFailedChannels(t *testing.T) {
	db := retryTestDB(t)
	s := processTestServer(db)
	ctx := context.Background()
	due := time.Date(2026, 1, 9, 0, 0, 0, 0, time.UTC)
	seven := reminderMark{DaysBefore: 7, On: due.AddDate(0, 0, -7)}
	first := []byte(`[{"question_id":"q1"},{"question_id":"q2"}]`)

	c, err := s.claimReminder(ctx, "set-1", seven, due, first)
	if err != nil || !c.Email || !c.Text {
		t.Fatalf("a new day: %+v %v", c, err)
	}
	// The email went; the text failed.
	if _, err := db.Exec(`UPDATE set_reminders SET email_status = 'sent', text_status = 'failed', text_message = 'The text didn''t go.'`); err != nil {
		t.Fatal(err)
	}
	// The day doesn't count as sent while the text waits on a retry.
	var counted int
	if err := db.QueryRow(`SELECT COUNT(*) FROM set_reminders WHERE set_id = 'set-1' AND email_status <> 'failed' AND text_status <> 'failed'`).Scan(&counted); err != nil || counted != 0 {
		t.Fatalf("a day with a failed channel counts as sent: %d %v", counted, err)
	}

	c, err = s.claimReminder(ctx, "set-1", seven, due, []byte(`[{"question_id":"q2"}]`))
	if err != nil || c.Email || !c.Text || c.PrevEmail.Status != chSent || c.PrevText.Status != chFailed {
		t.Fatalf("the retry: %+v %v", c, err)
	}
	email, _, text, _, items := reminderRow(t, db, "set-1", dateText(seven.On))
	if email != chSent || text != chSending || !strings.Contains(items, "q1") {
		t.Fatalf("after the retry claim: email %s, text %s, items %s (the email went, so the list stays)", email, text, items)
	}
	// While the text is sending, another check takes nothing.
	if c, err = s.claimReminder(ctx, "set-1", seven, due, first); err != nil || c.Email || c.Text {
		t.Fatalf("a second check during the retry: %+v %v", c, err)
	}
	// Once a sending claim is stale (abandoned after a stop or timeout), a later check
	// recovers only that unfinished channel and leaves the already-sent email alone.
	if _, err := db.Exec(`UPDATE set_reminders SET sent_at = $1 WHERE set_id = 'set-1' AND remind_on = $2::date`,
		s.now().Add(-reminderClaimStale()-time.Minute), dateText(seven.On)); err != nil {
		t.Fatal(err)
	}
	if c, err = s.claimReminder(ctx, "set-1", seven, due, first); err != nil || c.Email || !c.Text || c.PrevEmail.Status != chSent || c.PrevText.Status != chSending {
		t.Fatalf("recovering a stale sending claim: %+v %v", c, err)
	}

	// Nothing reached the client on a day: the retry lists what is open now.
	if _, err := db.Exec(`UPDATE set_reminders SET email_status = 'failed', text_status = 'failed'`); err != nil {
		t.Fatal(err)
	}
	if c, err = s.claimReminder(ctx, "set-1", seven, due, []byte(`[{"question_id":"q3"}]`)); err != nil || !c.Email || !c.Text {
		t.Fatalf("retry of a day where nothing went: %+v %v", c, err)
	}
	if _, _, _, _, items = reminderRow(t, db, "set-1", dateText(seven.On)); !strings.Contains(items, "q3") || strings.Contains(items, "q1") {
		t.Fatalf("the day's list wasn't brought up to date: %s", items)
	}

	// The text fails again and the next reminder's day comes: the earlier text is let go.
	if _, err := db.Exec(`UPDATE set_reminders SET email_status = 'sent', text_status = 'failed'`); err != nil {
		t.Fatal(err)
	}
	three := reminderMark{DaysBefore: 3, On: due.AddDate(0, 0, -3)}
	if c, err = s.claimReminder(ctx, "set-1", three, due, first); err != nil || !c.Email || !c.Text {
		t.Fatalf("the next day: %+v %v", c, err)
	}
	email, _, text, msg, _ := reminderRow(t, db, "set-1", dateText(seven.On))
	if email != chSent || text != chNotSent || msg != msgLaterDay {
		t.Fatalf("the earlier day after the next one was claimed: email %s, text %s %q", email, text, msg)
	}

	// With nothing open, a channel waiting on a retry is settled for that day only.
	if _, err := db.Exec(`UPDATE set_reminders SET text_status = 'failed' WHERE remind_on = $1::date`, dateText(three.On)); err != nil {
		t.Fatal(err)
	}
	if err := settleRetries(ctx, db, "set-1", dateText(three.On), false, msgNothingOpen); err != nil {
		t.Fatal(err)
	}
	if _, _, text, msg, _ = reminderRow(t, db, "set-1", dateText(three.On)); text != chNotSent || msg != msgNothingOpen {
		t.Fatalf("nothing open: text %s %q", text, msg)
	}
}

// waiverFakeCore answers deadline PATCH calls: some deadlines are gone, and a flaky one
// fails until it is told to work.
type waiverFakeCore struct {
	mu     sync.Mutex
	works  bool
	waived []string
	ctx    []string
}

func (f *waiverFakeCore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/deadlines/")
	switch {
	case r.Method != http.MethodPatch || id == r.URL.Path || id == "deadline-gone":
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"code":"not_found","detail":"not found"}`))
	case id == "deadline-flaky" && !f.works:
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"code":"unavailable","detail":"synthetic outage"}`))
	default:
		f.waived = append(f.waived, id)
		f.ctx = append(f.ctx, r.Header.Get(modkit.ContextHeader))
		_, _ = w.Write([]byte(`{"id":"` + id + `","status":"waived"}`))
	}
}

// A deadline waiver the core doesn't take stays recorded and goes on a later try; one
// that goes, or whose deadline is gone, leaves the table. A try for one set leaves other
// sets' waivers alone.
func TestWaiveOutstandingKeepsFailedWaivers(t *testing.T) {
	db := retryTestDB(t)
	f := &waiverFakeCore{}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	s := processTestServer(db)
	s.c.Core, s.c.HTTP, s.c.Token = srv.URL, srv.Client(), "synthetic-module-token"
	ctx := context.Background()
	for _, row := range [][2]string{{"deadline-ok", "set-1"}, {"deadline-gone", "set-1"}, {"deadline-flaky", "set-1"}, {"deadline-other", "set-2"}} {
		if _, err := db.Exec(`INSERT INTO deadline_waivers (deadline_id, set_id, matter_id, requested_by, requested_at) VALUES ($1, $2, 'matter-1', 'user-staff', $3)`,
			row[0], row[1], s.now()); err != nil {
			t.Fatal(err)
		}
	}

	waiting, err := s.waiveOutstanding(ctx, "synthetic-person-context", "set-1")
	if err != nil || waiting != 1 {
		t.Fatalf("first try: %d waiting, %v", waiting, err)
	}
	var left []string
	rows, err := db.Query(`SELECT deadline_id FROM deadline_waivers ORDER BY deadline_id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		left = append(left, id)
	}
	rows.Close()
	if strings.Join(left, ",") != "deadline-flaky,deadline-other" {
		t.Fatalf("waivers left after the first try: %v", left)
	}
	var tries int
	var lastErr string
	if err := db.QueryRow(`SELECT tries, last_error FROM deadline_waivers WHERE deadline_id = 'deadline-flaky'`).Scan(&tries, &lastErr); err != nil || tries != 1 || lastErr == "" {
		t.Fatalf("the failed waiver's record: %d %q %v", tries, lastErr, err)
	}

	// The hourly check, as the module, tries every waiver left.
	f.mu.Lock()
	f.works = true
	f.mu.Unlock()
	if waiting, err = s.waiveOutstanding(ctx, "", ""); err != nil || waiting != 0 {
		t.Fatalf("the hourly try: %d waiting, %v", waiting, err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM deadline_waivers`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d waivers left after they all went: %v", n, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.Join(f.waived, ",") != "deadline-ok,deadline-flaky,deadline-other" {
		t.Fatalf("waived: %v", f.waived)
	}
	if f.ctx[0] != "synthetic-person-context" || f.ctx[1] != "" {
		t.Fatalf("the delete waives as the person and the hourly check as the module: %q", f.ctx)
	}
}
