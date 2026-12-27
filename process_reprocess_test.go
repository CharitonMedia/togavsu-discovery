package discovery

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu-discovery/internal/modkit"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestReprocessKeepsSharedStatus(t *testing.T) {
	db := openProcessDB(t)
	s := processTestServer(db)
	setID := seedProcessSet(t, db, s, "shared", true, "INTERROGATORY NO. 1: One?\n\nINTERROGATORY NO. 2: Two?\n")
	if err := s.runProcessing(context.Background(), "", setID); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := db.QueryRow(`SELECT status FROM sets WHERE id = $1`, setID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "shared" {
		t.Fatalf("status=%q, want shared (never reset shared/in_progress to ready)", status)
	}
}

func TestReprocessKeepsRequestWithClientQuestion(t *testing.T) {
	db := openProcessDB(t)
	s := processTestServer(db)
	ctx := context.Background()
	setID := seedProcessSet(t, db, s, "shared", true, "INTERROGATORY NO. 1: One?\n\nINTERROGATORY NO. 2: Two?\n\nINTERROGATORY NO. 3: Three?\n")
	if err := s.runProcessing(ctx, "", setID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO client_questions (id, question_id) SELECT 'ask', id FROM questions WHERE set_id = $1 AND number = '2'`, setID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE set_texts SET markdown_body = 'INTERROGATORY NO. 1: Updated?' WHERE set_id = $1`, setID); err != nil {
		t.Fatal(err)
	}
	if err := s.runProcessing(ctx, "", setID); err != nil {
		t.Fatal(err)
	}
	var preserved, removed bool
	if err := db.QueryRow(`
SELECT EXISTS (SELECT 1 FROM client_questions a JOIN questions q ON q.id = a.question_id
               WHERE a.id = 'ask' AND q.set_id = $1 AND q.number = '2'),
       NOT EXISTS (SELECT 1 FROM questions WHERE set_id = $1 AND number = '3')`, setID).Scan(&preserved, &removed); err != nil {
		t.Fatal(err)
	}
	if !preserved || !removed {
		t.Fatalf("request with Q&A preserved=%t, unreferenced request removed=%t", preserved, removed)
	}
}

func TestReprocessNeverSharedReturnsReady(t *testing.T) {
	db := openProcessDB(t)
	s := processTestServer(db)
	setID := seedProcessSet(t, db, s, "processing", false, "INTERROGATORY NO. 1: One?\n\nINTERROGATORY NO. 2: Two?\n")
	if err := s.runProcessing(context.Background(), "", setID); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := db.QueryRow(`SELECT status FROM sets WHERE id = $1`, setID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "ready" {
		t.Fatalf("status=%q, want ready", status)
	}
}

func TestReprocessKeepsSplitQuestions(t *testing.T) {
	db := openProcessDB(t)
	s := processTestServer(db)
	setID := seedProcessSet(t, db, s, "ready", false, "INTERROGATORY NO. 5: First half\nSecond half\n\nINTERROGATORY NO. 6: Next?\n")
	if err := s.runProcessing(context.Background(), "", setID); err != nil {
		t.Fatal(err)
	}
	var q5 string
	if err := db.QueryRow(`SELECT id FROM questions WHERE set_id = $1 AND number = '5'`, setID).Scan(&q5); err != nil {
		t.Fatal(err)
	}
	now := s.now()
	idB := s.id()
	if _, err := db.Exec(`UPDATE questions SET number = '5a', exact_text = 'First half', plain_text = 'First half', origin = 'staff' WHERE id = $1`, q5); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO questions (id, set_id, number, sort_order, item_type, exact_text, plain_text, sub_parts, objection_flags, answer_type, validation_hint, client_answer, answer_state, origin, created_at, updated_at)
VALUES ($1,$2,'5b',2,'interrogatory','Second half','Second half','[]','{}','text','','','empty','staff',$3,$3)`, idB, setID, now); err != nil {
		t.Fatal(err)
	}
	if err := s.runProcessing(context.Background(), "", setID); err != nil {
		t.Fatal(err)
	}
	var n5a, n5b, n5 int
	_ = db.QueryRow(`SELECT COUNT(*) FROM questions WHERE set_id = $1 AND number = '5a'`, setID).Scan(&n5a)
	_ = db.QueryRow(`SELECT COUNT(*) FROM questions WHERE set_id = $1 AND number = '5b'`, setID).Scan(&n5b)
	_ = db.QueryRow(`SELECT COUNT(*) FROM questions WHERE set_id = $1 AND number = '5'`, setID).Scan(&n5)
	if n5a != 1 || n5b != 1 {
		t.Fatalf("split lost: 5a=%d 5b=%d", n5a, n5b)
	}
	if n5 != 0 {
		t.Fatalf("reprocess re-inserted parent 5 (count=%d)", n5)
	}
}

func TestReprocessRefreshesParserLetterSuffixKeepsStaff(t *testing.T) {
	db := openProcessDB(t)
	s := processTestServer(db)
	// Document uses sub-part numbering 1a from the parser, plus a staff split 2a/2b.
	setID := seedProcessSet(t, db, s, "ready", false, "INTERROGATORY NO. 1a: Parser one-a?\n\nINTERROGATORY NO. 2: Staff base\n")
	if err := s.runProcessing(context.Background(), "", setID); err != nil {
		t.Fatal(err)
	}
	var origin1a string
	if err := db.QueryRow(`SELECT origin FROM questions WHERE set_id = $1 AND number = '1a'`, setID).Scan(&origin1a); err != nil {
		t.Fatal(err)
	}
	if origin1a != "parser" {
		t.Fatalf("1a origin=%q, want parser", origin1a)
	}
	var q2 string
	if err := db.QueryRow(`SELECT id FROM questions WHERE set_id = $1 AND number = '2'`, setID).Scan(&q2); err != nil {
		t.Fatal(err)
	}
	now := s.now()
	idB := s.id()
	if _, err := db.Exec(`UPDATE questions SET number = '2a', exact_text = 'Staff half a', plain_text = 'Staff half a', origin = 'staff' WHERE id = $1`, q2); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO questions (id, set_id, number, sort_order, item_type, exact_text, plain_text, sub_parts, objection_flags, answer_type, validation_hint, client_answer, answer_state, origin, created_at, updated_at)
VALUES ($1,$2,'2b',3,'interrogatory','Staff half b','Staff half b','[]','{}','text','','','empty','staff',$3,$3)`, idB, setID, now); err != nil {
		t.Fatal(err)
	}
	// Change markdown so 1a text updates on reprocess.
	if _, err := db.Exec(`UPDATE set_texts SET markdown_body = $2 WHERE set_id = $1`, setID,
		"INTERROGATORY NO. 1a: Parser one-a refreshed?\n\nINTERROGATORY NO. 2: Staff base\n"); err != nil {
		t.Fatal(err)
	}
	if err := s.runProcessing(context.Background(), "", setID); err != nil {
		t.Fatal(err)
	}
	var text1a string
	if err := db.QueryRow(`SELECT exact_text FROM questions WHERE set_id = $1 AND number = '1a'`, setID).Scan(&text1a); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text1a, "refreshed") {
		t.Fatalf("parser 1a not refreshed: %q", text1a)
	}
	var n2a, n2b, n2 int
	_ = db.QueryRow(`SELECT COUNT(*) FROM questions WHERE set_id = $1 AND number = '2a' AND origin = 'staff'`, setID).Scan(&n2a)
	_ = db.QueryRow(`SELECT COUNT(*) FROM questions WHERE set_id = $1 AND number = '2b' AND origin = 'staff'`, setID).Scan(&n2b)
	_ = db.QueryRow(`SELECT COUNT(*) FROM questions WHERE set_id = $1 AND number = '2'`, setID).Scan(&n2)
	if n2a != 1 || n2b != 1 || n2 != 0 {
		t.Fatalf("staff split not kept: 2a=%d 2b=%d 2=%d", n2a, n2b, n2)
	}
}

func TestFilterLibraryFlagsDropsUnknown(t *testing.T) {
	lib := map[string]bool{"overbroad": true, "vague": true}
	got := filterLibraryFlags([]string{"overbroad", "not_a_real_flag", "vague", "overbroad"}, lib)
	if len(got) != 2 || got[0] != "overbroad" || got[1] != "vague" {
		t.Fatalf("got %#v", got)
	}
}

func TestMergedFlagsDropDeactivatedLibraryKeys(t *testing.T) {
	db := openProcessDB(t)
	s := &Server{c: Config{
		DB: db,
		Now: func() time.Time {
			return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
		},
		AICall: func(ctx context.Context, tok, task, matterID string, input map[string]any) (string, error) {
			if task == aiTaskQuestions {
				return `{"questions":[{"number":"1","objection_flags":["overbroad","vague"]}]}`, nil
			}
			return `{}`, nil
		},
	}}
	now := s.now()
	if _, err := db.Exec(`INSERT INTO objections (id, key, label, body, sort_order, active, updated_at) VALUES
 ('o1','overbroad','Overbroad','body',1,true,$1),
 ('o2','vague','Vague','body',2,false,$1)`, now); err != nil {
		t.Fatal(err)
	}
	setID := seedProcessSet(t, db, s, "processing", false, "INTERROGATORY NO. 1: Produce all documents since birth that are vague.\n")
	if err := s.runProcessing(context.Background(), "", setID); err != nil {
		t.Fatal(err)
	}
	var flags []string
	if err := db.QueryRow(`SELECT objection_flags FROM questions WHERE set_id = $1 AND number = '1'`, setID).Scan(textArray(&flags)); err != nil {
		t.Fatal(err)
	}
	for _, f := range flags {
		if f == "vague" {
			t.Fatalf("deactivated library flag kept: %#v", flags)
		}
	}
	found := false
	for _, f := range flags {
		if f == "overbroad" {
			found = true
		}
	}
	if !found {
		t.Fatalf("active library flag missing: %#v", flags)
	}
}

func TestObjectionFlagsFromAIKeepLibraryKeysOnly(t *testing.T) {
	db := openProcessDB(t)
	s := &Server{c: Config{
		DB: db,
		Now: func() time.Time {
			return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
		},
		AICall: func(ctx context.Context, tok, task, matterID string, input map[string]any) (string, error) {
			if task == aiTaskQuestions {
				return `{"questions":[{"number":"1","objection_flags":["overbroad","made_up_flag"]}]}`, nil
			}
			return `{}`, nil
		},
	}}
	now := s.now()
	if _, err := db.Exec(`INSERT INTO objections (id, key, label, body, sort_order, active, updated_at) VALUES ('o1','overbroad','Overbroad','body',1,true,$1)`, now); err != nil {
		t.Fatal(err)
	}
	setID := seedProcessSet(t, db, s, "processing", false, "INTERROGATORY NO. 1: Produce all documents since birth.\n")
	if err := s.runProcessing(context.Background(), "", setID); err != nil {
		t.Fatal(err)
	}
	var flags []string
	if err := db.QueryRow(`SELECT objection_flags FROM questions WHERE set_id = $1 AND number = '1'`, setID).Scan(textArray(&flags)); err != nil {
		t.Fatal(err)
	}
	for _, f := range flags {
		if f == "made_up_flag" {
			t.Fatalf("unknown AI flag kept: %#v", flags)
		}
	}
	found := false
	for _, f := range flags {
		if f == "overbroad" {
			found = true
		}
	}
	if !found {
		t.Fatalf("library flag missing: %#v", flags)
	}
}

func processTestServer(db *sql.DB) *Server {
	return &Server{c: Config{
		DB: db,
		Now: func() time.Time {
			return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
		},
		AICall: func(ctx context.Context, tok, task, matterID string, input map[string]any) (string, error) {
			return "", errors.New("no AI in unit test")
		},
	}}
}

func openProcessDB(t *testing.T) *sql.DB {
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
	schema := "mod_discovery_proc_" + modkit.RandomHex()[:12]
	if _, err := admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`) })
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
	for _, stmt := range []string{
		`CREATE TABLE sets (
  id TEXT PRIMARY KEY, matter_id TEXT NOT NULL, source_file_id TEXT NOT NULL DEFAULT '',
  direction TEXT NOT NULL DEFAULT 'requests_received', set_type TEXT NOT NULL DEFAULT 'interrogatories',
  type_override TEXT, status TEXT NOT NULL, title TEXT NOT NULL DEFAULT '', serving_party TEXT NOT NULL DEFAULT '',
  shared_at TIMESTAMPTZ, date_served DATE, response_deadline DATE, deadline_id TEXT,
  parse_flag TEXT NOT NULL DEFAULT '', parse_missed TEXT[] NOT NULL DEFAULT '{}',
  parse_reviewed_by TEXT, parse_reviewed_at TIMESTAMPTZ,
  created_by TEXT NOT NULL DEFAULT 'user-1',
  created_at TIMESTAMPTZ NOT NULL, updated_at TIMESTAMPTZ NOT NULL)`,
		`CREATE TABLE set_deadlines (set_id TEXT PRIMARY KEY, received_on DATE, service_method TEXT NOT NULL DEFAULT '', basis TEXT NOT NULL DEFAULT 'received', basis_needs_pick BOOLEAN NOT NULL DEFAULT false, basis_picked_by TEXT, basis_picked_at TIMESTAMPTZ, firm_calculated DATE, legacy_firm_due DATE, firm_override DATE, firm_override_by TEXT, firm_override_at TIMESTAMPTZ, firm_override_reason TEXT, client_calculated DATE, client_due_date DATE, client_override DATE, client_override_by TEXT, client_override_at TIMESTAMPTZ, client_override_reason TEXT, client_deadline_id TEXT, updated_at TIMESTAMPTZ NOT NULL)`,
		`CREATE TABLE people_found (id TEXT PRIMARY KEY, set_id TEXT NOT NULL, name TEXT NOT NULL, kind TEXT NOT NULL, role_hint TEXT NOT NULL DEFAULT '', context TEXT NOT NULL DEFAULT '', contact_id TEXT, created_at TIMESTAMPTZ NOT NULL)`,
		`CREATE TABLE set_texts (set_id TEXT PRIMARY KEY, definitions TEXT NOT NULL DEFAULT '', instructions TEXT NOT NULL DEFAULT '', markdown_body TEXT NOT NULL DEFAULT '', updated_at TIMESTAMPTZ NOT NULL)`,
		`CREATE TABLE questions (
  id TEXT PRIMARY KEY, set_id TEXT NOT NULL, number TEXT NOT NULL, sort_order INT NOT NULL,
  item_type TEXT NOT NULL, exact_text TEXT NOT NULL, plain_text TEXT NOT NULL DEFAULT '',
  sub_parts JSONB NOT NULL DEFAULT '[]', objection_flags TEXT[] NOT NULL DEFAULT '{}',
  answer_type TEXT NOT NULL DEFAULT 'text', validation_hint TEXT NOT NULL DEFAULT '',
  client_answer TEXT NOT NULL DEFAULT '', answer_state TEXT NOT NULL DEFAULT 'empty',
  origin TEXT NOT NULL DEFAULT 'parser',
  created_at TIMESTAMPTZ NOT NULL, updated_at TIMESTAMPTZ NOT NULL, UNIQUE(set_id, number))`,
		`CREATE TABLE answer_history (id TEXT PRIMARY KEY, question_id TEXT NOT NULL REFERENCES questions(id) ON DELETE CASCADE, version_number INT NOT NULL, answer_text TEXT NOT NULL, answer_files JSONB NOT NULL DEFAULT '[]', saved_by TEXT NOT NULL, created_at TIMESTAMPTZ NOT NULL)`,
		`CREATE TABLE firm_answers (id TEXT PRIMARY KEY, question_id TEXT NOT NULL REFERENCES questions(id) ON DELETE CASCADE, version_number INT NOT NULL, answer_text TEXT NOT NULL, authored_by TEXT NOT NULL, created_at TIMESTAMPTZ NOT NULL)`,
		`CREATE TABLE privilege_entries (id TEXT PRIMARY KEY, question_id TEXT REFERENCES questions(id) ON DELETE CASCADE)`,
		`CREATE TABLE client_questions (id TEXT PRIMARY KEY, question_id TEXT NOT NULL REFERENCES questions(id))`,
		`CREATE TABLE analyses (id TEXT PRIMARY KEY, set_id TEXT NOT NULL, pass TEXT NOT NULL, status TEXT NOT NULL, result JSONB, error_message TEXT DEFAULT '', started_at TIMESTAMPTZ, finished_at TIMESTAMPTZ, UNIQUE(set_id, pass))`,
		`CREATE TABLE objections (id TEXT PRIMARY KEY, key TEXT UNIQUE NOT NULL, label TEXT NOT NULL, body TEXT NOT NULL, sort_order INT NOT NULL, active BOOLEAN NOT NULL DEFAULT true, updated_at TIMESTAMPTZ NOT NULL)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func seedProcessSet(t *testing.T, db *sql.DB, s *Server, status string, shared bool, md string) string {
	t.Helper()
	setID := s.id()
	now := s.now()
	var sharedAt any
	if shared {
		sharedAt = now
	}
	if _, err := db.Exec(`INSERT INTO sets (id, matter_id, source_file_id, direction, set_type, status, shared_at, created_at, updated_at)
VALUES ($1,'matter-1','file-1','requests_received','interrogatories',$2,$3,$4,$4)`, setID, status, sharedAt, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO set_texts (set_id, markdown_body, updated_at) VALUES ($1,$2,$3)`, setID, md, now); err != nil {
		t.Fatal(err)
	}
	return setID
}
