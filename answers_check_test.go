package discovery

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu-discovery/internal/modkit"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestLocalCheckIdentifyShort(t *testing.T) {
	status, _, missing := localCheck(
		`Identify each person answering these Interrogatories.`,
		`D. "Identify," when used with respect to a natural person, means to state the person's full name, last known residential and business address, telephone number, and relationship to You.`,
		`Apply the document's definition of "Identify".`,
		"Dale",
	)
	if status != "needs_attention" {
		t.Fatalf("status %s", status)
	}
	if missing == "" {
		t.Fatal("expected missing elements")
	}
}

func TestCheckAnswerAIInvalidIsUnchecked(t *testing.T) {
	s, setID, qid := newCheckAnswerFixture(t, func(ctx context.Context, tok, task, matterID string, input map[string]any) (string, error) {
		return `{"status":"maybe","message":"nope"}`, nil
	})
	status, _, _ := s.checkAnswer(context.Background(), "", setID, qid, "an answer")
	if status != "unchecked" {
		t.Fatalf("got %s, want unchecked", status)
	}
}

func TestCheckAnswerAIErrorNeverPass(t *testing.T) {
	s, setID, qid := newCheckAnswerFixture(t, func(ctx context.Context, tok, task, matterID string, input map[string]any) (string, error) {
		return "", errors.New("provider down")
	})
	status, _, _ := s.checkAnswer(context.Background(), "", setID, qid,
		"Dale Sample, 1 Test Way, Testville MO 65001, 555-0100, President of Northfield Sample Logistics, Inc.")
	if status == "pass" {
		t.Fatal("AI error must never yield pass")
	}
	if status != "unchecked" {
		t.Fatalf("got %s, want unchecked", status)
	}
}

func newCheckAnswerFixture(t *testing.T, ai func(ctx context.Context, tok, task, matterID string, input map[string]any) (string, error)) (*Server, string, string) {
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
	schema := "mod_discovery_check_" + modkit.RandomHex()[:12]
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
		`CREATE TABLE sets (id TEXT PRIMARY KEY, matter_id TEXT NOT NULL)`,
		`CREATE TABLE set_texts (set_id TEXT PRIMARY KEY, definitions TEXT NOT NULL DEFAULT '', instructions TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE questions (id TEXT PRIMARY KEY, set_id TEXT NOT NULL, exact_text TEXT NOT NULL, validation_hint TEXT NOT NULL DEFAULT '')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{c: Config{
		DB: db,
		Now: func() time.Time {
			return time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
		},
		AICall: ai,
	}}
	setID, qid := s.id(), s.id()
	if _, err := db.Exec(`INSERT INTO sets (id, matter_id) VALUES ($1, $2)`, setID, "matter-check"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO set_texts (set_id, definitions) VALUES ($1, $2)`, setID,
		`D. "Identify," when used with respect to a natural person, means to state the person's full name, address, telephone number, and relationship to You.`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO questions (id, set_id, exact_text, validation_hint) VALUES ($1,$2,$3,$4)`,
		qid, setID, `Identify each person answering these Interrogatories.`, `Apply Identify.`); err != nil {
		t.Fatal(err)
	}
	return s, setID, qid
}
