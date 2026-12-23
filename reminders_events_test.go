package discovery

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// reminderFakeCore answers the few core calls the automatic start makes before it starts a set,
// and keeps every path it was asked for.
type reminderFakeCore struct {
	mu       sync.Mutex
	paths    []string
	settings map[string]string
	files    map[string]string // file id to category key
}

func (f *reminderFakeCore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.paths = append(f.paths, r.Method+" "+r.URL.Path)
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/api/v1/modules/"+ID+"/settings":
		var rows []map[string]string
		for k, v := range f.settings {
			rows = append(rows, map[string]string{"key": k, "value": v})
		}
		_ = json.NewEncoder(w).Encode(rows)
	case r.URL.Path == "/api/v1/doc-tender/categories":
		_, _ = w.Write([]byte(`{"data":[{"id":"cat-discovery","key":"discovery","active":true}],"page":{"next_cursor":null}}`))
	case strings.HasPrefix(r.URL.Path, "/api/v1/files/"):
		id := strings.TrimPrefix(r.URL.Path, "/api/v1/files/")
		cat, ok := f.files[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":"not_found","detail":"not found"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "matter_id": "matter-1", "category_id": cat, "created_at": "2026-12-18T15:00:00Z"})
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"code":"not_found","detail":"not in the fake"}`))
	}
}

func (f *reminderFakeCore) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...)
}

func autoStartTestServer(t *testing.T, f *reminderFakeCore) *Server {
	t.Helper()
	db := openProcessDB(t)
	if _, err := db.Exec(`CREATE TABLE file_auto_starts (file_id TEXT NOT NULL, direction TEXT NOT NULL, set_id TEXT NULL,
  started_at TIMESTAMPTZ NOT NULL, type_checked_by TEXT, type_checked_at TIMESTAMPTZ, deleted_by TEXT, deleted_at TIMESTAMPTZ,
  PRIMARY KEY (file_id, direction))`); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	s := processTestServer(db)
	s.c.Core, s.c.HTTP, s.c.Token = srv.URL, srv.Client(), "synthetic-module-token"
	return s
}

// A file that already started a set (by hand or automatically, even a set staff deleted)
// starts nothing and costs no core call; a record that isn't a readable file, a file that
// isn't discovery, and the setting turned off start nothing either.
func TestAutoStartSkips(t *testing.T) {
	f := &reminderFakeCore{settings: map[string]string{}, files: map[string]string{"file-pleading": "pleadings", "file-plain": ""}}
	s := autoStartTestServer(t, f)
	ctx := context.Background()
	seedProcessSet(t, s.c.DB, s, "ready", false, "INTERROGATORY NO. 1: One?\n") // source file-1
	if _, err := s.c.DB.Exec(`INSERT INTO file_auto_starts (file_id, direction, set_id, started_at, deleted_at) VALUES ('file-2', 'requests_received', NULL, now(), now())`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"file-1", "file-2", ""} {
		if err := s.autoStartFromFile(ctx, id); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if c := f.calls(); len(c) != 0 {
		t.Fatalf("a file that already started a set asked the core: %v", c)
	}
	// A category's id (doc_tender.category_updated names a category), a file filed as
	// something else and a file with no category: nothing starts, nothing fails.
	for _, id := range []string{"cat-discovery", "file-pleading", "file-plain"} {
		if err := s.autoStartFromFile(ctx, id); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
	var n int
	if err := s.c.DB.QueryRow(`SELECT COUNT(*) FROM sets`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("sets: %d %v", n, err)
	}
	// With auto_parse_on_tag off, a discovery file isn't even read.
	f.settings["auto_parse_on_tag"] = "false"
	f.files["file-discovery"] = "discovery"
	before := len(f.calls())
	if err := s.autoStartFromFile(ctx, "file-discovery"); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.calls()[before:] {
		if strings.Contains(c, "/files/") {
			t.Fatalf("with automatic starts off the file was read: %v", f.calls()[before:])
		}
	}
}

// Only one copy of the module runs a reminder check at a time; the others skip it.
func TestReminderCheckHoldsTheLock(t *testing.T) {
	db := openProcessDB(t)
	s := processTestServer(db)
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, reminderRunLockKey()); err != nil {
		t.Fatal(err)
	}
	run, err := s.runReminders(ctx)
	if err != nil || run.Ran {
		t.Fatalf("a second copy ran the check: %+v %v", run, err)
	}
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_unlock($1)`, reminderRunLockKey()); err != nil {
		t.Fatal(err)
	}
}

func TestReminderEveryHour(t *testing.T) {
	if got := reminderEvery(); got != time.Hour {
		t.Fatalf("the reminder check runs every %s", got)
	}
}
