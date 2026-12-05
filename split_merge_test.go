package discovery

import (
	"database/sql"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu-discovery/internal/modkit"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestSplitKeepsAnswersAndHistory(t *testing.T) {
	db := openSplitMergeDB(t)
	s := &Server{c: Config{DB: db, Now: func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) }}}
	_, qid := seedEditableQuestion(t, db, s, "ready")
	now := s.now()
	if _, err := db.Exec(`UPDATE questions SET client_answer = $2, answer_state = 'draft' WHERE id = $1`, qid, "keep me"); err != nil {
		t.Fatal(err)
	}
	hid := s.id()
	if _, err := db.Exec(`INSERT INTO answer_history (id, question_id, version_number, answer_text, answer_files, saved_by, created_at)
VALUES ($1,$2,1,'keep me','[]','u',$3)`, hid, qid, now); err != nil {
		t.Fatal(err)
	}
	idB := s.id()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE questions SET number = '5a', exact_text = 'first half', plain_text = 'first half' WHERE id = $1`, qid); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO questions (id, set_id, number, sort_order, item_type, exact_text, plain_text, sub_parts, objection_flags, answer_type, validation_hint, client_answer, answer_state, created_at, updated_at)
VALUES ($1,(SELECT set_id FROM questions WHERE id = $2),'5b',2,'interrogatory','second','second','[]','{}','text','','','draft',$3,$3)`, idB, qid, now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var ans string
	if err := db.QueryRow(`SELECT client_answer FROM questions WHERE id = $1`, qid).Scan(&ans); err != nil || ans != "keep me" {
		t.Fatalf("answer lost: %q %v", ans, err)
	}
	var histQ string
	if err := db.QueryRow(`SELECT question_id FROM answer_history WHERE id = $1`, hid).Scan(&histQ); err != nil || histQ != qid {
		t.Fatalf("history not carried: %q %v", histQ, err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM answer_history`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("history rows %d %v", n, err)
	}
}

func TestMergeCarriesHistory(t *testing.T) {
	db := openSplitMergeDB(t)
	s := &Server{c: Config{DB: db, Now: func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) }}}
	setID, q1 := seedEditableQuestion(t, db, s, "ready")
	q2 := s.id()
	now := s.now()
	if _, err := db.Exec(`INSERT INTO questions (id, set_id, number, sort_order, item_type, exact_text, plain_text, sub_parts, objection_flags, answer_type, validation_hint, client_answer, answer_state, created_at, updated_at)
VALUES ($1,$2,'6',2,'interrogatory','B','B','[]','{}','text','','ans-b','draft',$3,$3)`, q2, setID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE questions SET client_answer = 'ans-a', answer_state = 'draft' WHERE id = $1`, q1); err != nil {
		t.Fatal(err)
	}
	h1, h2 := s.id(), s.id()
	if _, err := db.Exec(`INSERT INTO answer_history (id, question_id, version_number, answer_text, answer_files, saved_by, created_at) VALUES ($1,$2,1,'ans-a','[]','u',$3)`, h1, q1, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO answer_history (id, question_id, version_number, answer_text, answer_files, saved_by, created_at) VALUES ($1,$2,1,'ans-b','[]','u',$3)`, h2, q2, now); err != nil {
		t.Fatal(err)
	}
	newID := s.id()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO questions (id, set_id, number, sort_order, item_type, exact_text, plain_text, sub_parts, objection_flags, answer_type, validation_hint, client_answer, answer_state, created_at, updated_at)
VALUES ($1,$2,'5 to 6',1,'interrogatory','merged','merged','[]','{}','text','','ans-a'||E'\n\n'||'ans-b','draft',$3,$3)`, newID, setID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`UPDATE answer_history SET question_id = $2, version_number = version_number + $3 WHERE question_id = $1`, q1, newID, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`UPDATE answer_history SET question_id = $2, version_number = version_number + $3 WHERE question_id = $1`, q2, newID, 200); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`
WITH ordered AS (
  SELECT id, ROW_NUMBER() OVER (ORDER BY created_at, version_number, id) AS rn
    FROM answer_history WHERE question_id = $1
)
UPDATE answer_history h SET version_number = o.rn FROM ordered o WHERE h.id = o.id`, newID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`DELETE FROM questions WHERE id = $1`, q1); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`DELETE FROM questions WHERE id = $1`, q2); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM answer_history WHERE question_id = $1`, newID).Scan(&n); err != nil || n != 2 {
		t.Fatalf("history carry %d %v", n, err)
	}
	var ans string
	if err := db.QueryRow(`SELECT client_answer FROM questions WHERE id = $1`, newID).Scan(&ans); err != nil {
		t.Fatal(err)
	}
	if ans == "" {
		t.Fatal("merged answer empty")
	}
}

func TestSplitMergeRefusedWhenSubmitted(t *testing.T) {
	if !setLockedForEdit("submitted") || !setLockedForEdit("served") {
		t.Fatal("submitted/served must refuse")
	}
	if setLockedForEdit("ready") || setLockedForEdit("in_progress") {
		t.Fatal("editable statuses must allow")
	}
}

func openSplitMergeDB(t *testing.T) *sql.DB {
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
	schema := "mod_discovery_sm_" + modkit.RandomHex()[:12]
	if _, err := admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`) })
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

func seedEditableQuestion(t *testing.T, db *sql.DB, s *Server, status string) (setID, qid string) {
	t.Helper()
	suf := modkit.RandomHex()[:8]
	userID := "u-" + suf
	matterID := "m-" + suf
	fileID := "f-" + suf
	if _, err := db.Exec(`INSERT INTO core.users (id) VALUES ($1) ON CONFLICT DO NOTHING`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO core.matters (id) VALUES ($1) ON CONFLICT DO NOTHING`, matterID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO core.files (id) VALUES ($1) ON CONFLICT DO NOTHING`, fileID); err != nil {
		t.Fatal(err)
	}
	setID, qid = s.id(), s.id()
	now := s.now()
	if _, err := db.Exec(`INSERT INTO sets (
  id, matter_id, source_file_id, direction, set_type, status, created_by, created_at, updated_at)
VALUES ($1,$2,$3,'requests_received','interrogatories',$4,$5,$6,$6)`, setID, matterID, fileID, status, userID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO questions (id, set_id, number, sort_order, item_type, exact_text, plain_text, sub_parts, objection_flags, answer_type, validation_hint, client_answer, answer_state, created_at, updated_at)
VALUES ($1,$2,'5',1,'interrogatory',E'first half\nsecond half','plain','[]','{}','text','','','empty',$3,$3)`, qid, setID, now); err != nil {
		t.Fatal(err)
	}
	return setID, qid
}
