package discovery

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu-discovery/internal/modkit"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestResponseTemplateUsesLibraryFileNotSetting(t *testing.T) {
	db := openTemplateDB(t)
	s := &Server{c: Config{
		DB:  db,
		Now: func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) },
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return nil, errors.New("no core in unit test")
		})},
		TemplateText: func(kind string) (string, error) {
			if kind != "response" {
				t.Fatalf("kind=%s", kind)
			}
			return defaultResponseTemplate, nil
		},
	}}
	fileID := s.id()
	now := s.now()
	if _, err := db.Exec(`INSERT INTO templates (id, kind, name, file_id, active, updated_at) VALUES ($1,'response','Response',$2,true,$3)`,
		s.id(), fileID, now); err != nil {
		t.Fatal(err)
	}
	var got string
	err := db.QueryRowContext(context.Background(), `
SELECT file_id FROM templates WHERE kind = 'response' AND active ORDER BY updated_at DESC LIMIT 1`).Scan(&got)
	if err != nil || got != fileID {
		t.Fatalf("template file_id=%q err=%v", got, err)
	}
	body, err := s.buildResponseDOCX(context.Background(), "", setRow{
		Title: "Interrogatories",
		Questions: []questionRow{{
			Number: "1", ExactText: "State your name.", ClientAnswer: "Avery Sample",
		}},
	}, coreMatter{Name: "Sample v. Placeholder", CaseNumber: "2026-0001", Court: "Testcounty"}, "Petitioner")
	if err != nil {
		t.Fatal(err)
	}
	text := docxPlainText(body)
	if !strings.Contains(text, "Petitioner") || !strings.Contains(text, "Avery Sample") {
		t.Fatalf("export missing role/answer: %s", text)
	}
}

func TestLibraryTemplateFailsWithoutSeamOrCore(t *testing.T) {
	db := openTemplateDB(t)
	s := &Server{c: Config{
		DB:  db,
		Now: func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) },
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return nil, errors.New("no core")
		})},
	}}
	_, err := s.libraryTemplateText(context.Background(), "", "response")
	if err == nil {
		t.Fatal("expected clear error when library publish fails")
	}
	if !strings.Contains(err.Error(), "template") {
		t.Fatalf("error=%v", err)
	}
}

func TestDefaultMotionTemplateStatesRule5601(t *testing.T) {
	if !strings.Contains(defaultMotionTemplate, "56.01(b)(1)") {
		t.Fatal("shipped motion template must state Rule 56.01(b)(1)")
	}
	for _, ph := range []string{"{{court}}", "{{case_number}}", "{{matter}}", "{{title}}", "{{role}}", "{{body}}"} {
		if !strings.Contains(defaultResponseTemplate, ph) {
			t.Fatalf("default response template missing %s", ph)
		}
	}
}

func TestMotionAndLetterUseLibraryTemplates(t *testing.T) {
	db := openTemplateDB(t)
	s := &Server{c: Config{
		DB:  db,
		Now: func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) },
		TemplateText: func(kind string) (string, error) {
			switch kind {
			case "motion":
				return defaultMotionTemplate, nil
			case "letter":
				return defaultLetterTemplate, nil
			default:
				return "", errors.New("unexpected " + kind)
			}
		},
	}}
	setID := s.id()
	if _, err := db.Exec(`CREATE TABLE analyses (
  id TEXT PRIMARY KEY, set_id TEXT NOT NULL, pass TEXT NOT NULL, status TEXT NOT NULL,
  result JSONB NOT NULL DEFAULT '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO analyses (id, set_id, pass, status, result) VALUES ($1,$2,'inventory','done','{"blank":1}')`,
		s.id(), setID); err != nil {
		t.Fatal(err)
	}
	motion, err := s.buildMotionOrLetter(context.Background(), "", setRow{ID: setID}, "motion")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(motion, "56.01(b)(1)") || !strings.Contains(motion, "[inventory]") {
		t.Fatalf("motion=%s", motion)
	}
	letter, err := s.buildMotionOrLetter(context.Background(), "", setRow{ID: setID}, "letter")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(letter, "GOLDEN RULE") || !strings.Contains(letter, "[inventory]") {
		t.Fatalf("letter=%s", letter)
	}
}

func openTemplateDB(t *testing.T) *sql.DB {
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
	schema := "mod_discovery_tmpl_" + modkit.RandomHex()[:12]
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
	if _, err := db.Exec(`CREATE TABLE templates (
  id TEXT PRIMARY KEY, kind TEXT NOT NULL, name TEXT NOT NULL, file_id TEXT NOT NULL,
  active BOOLEAN NOT NULL DEFAULT true, updated_at TIMESTAMPTZ NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	return db
}
