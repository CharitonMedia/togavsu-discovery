package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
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
			return testResponseTemplate, nil
		},
	}}
	if _, err := db.Exec(`CREATE TABLE privilege_entries (id TEXT PRIMARY KEY, set_id TEXT, question_id TEXT, description TEXT, basis TEXT, created_at TIMESTAMPTZ);
CREATE TABLE questions (id TEXT PRIMARY KEY, number TEXT, sort_order INT)`); err != nil {
		t.Fatal(err)
	}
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
	}, coreMatter{Name: "Sample v. Placeholder", CaseNumber: "2026-0001", Court: "Testcounty"}, "Petitioner", false, false)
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

// No template ships (PRD-2 section 10): with no firm template loaded, the motion and
// letter refuse with the line that names the template to add, and the response falls
// back to the plain layout. Build 1's shipped Missouri motion text is gone from the code.
func TestNoTemplateShips(t *testing.T) {
	db := openTemplateDB(t)
	s := &Server{c: Config{DB: db, Now: func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) }}}
	setID := seedOpposing(t, db, s)
	set := setRow{ID: setID, Direction: "answers_received", SetType: "interrogatories", Title: "First Interrogatories", PartyRole: "Plaintiff"}
	for kind, want := range map[string]string{"motion": "Add your motion to compel template on the Setup screen.", "letter": "Add your Golden Rule letter template on the Setup screen."} {
		_, err := s.buildMotionOrLetter(context.Background(), "", set, coreMatter{}, kind)
		var ie *inputError
		if !isTemplateMissing(err) || !errors.As(err, &ie) || ie.Msg != want || ie.Status != http.StatusUnprocessableEntity {
			t.Fatalf("%s without a template: %v", kind, err)
		}
	}
	for _, slot := range templateSlots {
		if ok, err := s.templateReady(context.Background(), slot.Kind); err != nil || ok {
			t.Fatalf("%s ready=%v err=%v with nothing loaded", slot.Kind, ok, err)
		}
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, shipped := range []string{"Rule 56.01", "IN THE CIRCUIT COURT OF", "Motion to Compel Discovery", "I write in a good faith effort"} {
			if strings.Contains(string(b), shipped) {
				t.Errorf("%s still ships template text %q", f, shipped)
			}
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
				return testMotionTemplate, nil
			case "letter":
				return testLetterTemplate, nil
			default:
				return "", errors.New("unexpected " + kind)
			}
		},
	}}
	setID := seedOpposing(t, db, s)
	set := setRow{ID: setID, Direction: "answers_received", SetType: "interrogatories", Title: "First Interrogatories", PartyRole: "Plaintiff"}
	m := coreMatter{Name: "Sample v. Placeholder", CaseNumber: "26TC-CV00001", Court: "Testcounty"}
	motion, err := s.buildMotionOrLetter(context.Background(), "", set, m, "motion")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"[The firm's standard paragraph]", "Plaintiff's Motion to Compel", "compelling Defendant", "Case No. 26TC-CV00001",
		"COUNT I: BLANK OR DEFICIENT ANSWERS", "Interrogatory 3:\nState every payment.\nDeficiency: No answer was provided.",
		"Interrogatory 10:\nList all drivers.\nDeficiency: Missing: names of the other drivers. Says it will supplement.",
		"COUNT II: OBJECTIONS", "Interrogatory 2:\nIdentify your pricing.\nObjection: Defendant objects as overly broad.",
		"Answer given: Defendant objects as overly broad.",
	} {
		if !strings.Contains(motion, want) {
			t.Fatalf("motion missing %q:\n%s", want, motion)
		}
	}
	// The objected item is not also a Count I deficiency, and passes are never dumped raw.
	if strings.Contains(motion, "Interrogatory 2:\nIdentify your pricing.\nDeficiency") || strings.Contains(motion, "[inventory]") || strings.Contains(motion, "{{") {
		t.Fatalf("motion:\n%s", motion)
	}
	letter, err := s.buildMotionOrLetter(context.Background(), "", set, m, "letter")
	if err != nil {
		t.Fatal(err)
	}
	i3, i10 := strings.Index(letter, "Interrogatory 3:"), strings.Index(letter, "Interrogatory 10:")
	if i3 < 0 || i10 < i3 || !strings.Contains(letter, "Not answered.") || !strings.Contains(letter, "Incomplete: names of the other drivers") {
		t.Fatalf("letter items:\n%s", letter)
	}
	if !strings.Contains(letter, "January 2, 2026") || !strings.Contains(letter, blankRecipient) || !strings.Contains(letter, "Dear Counsel:") || strings.Contains(letter, "{{") {
		t.Fatalf("letter fields:\n%s", letter)
	}
	for _, out := range []string{motion, letter} {
		if strings.Contains(out, candorSentinel) {
			t.Fatalf("candor leaked:\n%s", out)
		}
	}
	lines, err := s.buildReport(context.Background(), set, m)
	if err != nil {
		t.Fatal(err)
	}
	report := strings.Join(lines, "\n")
	for _, want := range []string{"INVENTORY", "Interrogatory 3: blank", "SUFFICIENCY", "CONSISTENCY", "PEOPLE AND ORGANIZATIONS", "Quarry Sample Materials, Inc. (organization)", "ADMISSIONS", "Interrogatory 1: First delivery was April 14, 2025."} {
		if !strings.Contains(report, want) {
			t.Fatalf("report missing %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, candorSentinel) {
		t.Fatalf("candor leaked in report:\n%s", report)
	}
}

func TestMotionRefusesWhenNothingToCompel(t *testing.T) {
	db := openTemplateDB(t)
	s := &Server{c: Config{DB: db, Now: func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) },
		TemplateText: func(string) (string, error) { return "{{body}}", nil }}}
	setID := seedOpposing(t, db, s)
	if _, err := db.Exec(`DELETE FROM analyses WHERE set_id = $1 AND pass IN ('inventory','sufficiency')`, setID); err != nil {
		t.Fatal(err)
	}
	set := setRow{ID: setID, Direction: "answers_received"}
	for _, kind := range []string{"motion", "letter"} {
		_, err := s.buildMotionOrLetter(context.Background(), "", set, coreMatter{}, kind)
		var ie *inputError
		if !errors.As(err, &ie) || ie.Status != http.StatusUnprocessableEntity {
			t.Fatalf("%s err=%v", kind, err)
		}
	}
	set.Direction = "requests_received"
	if _, err := s.buildMotionOrLetter(context.Background(), "", set, coreMatter{}, "motion"); !errors.Is(err, errNotAnswersReceived) {
		t.Fatalf("requests_received motion err=%v", err)
	}
}

const candorSentinel = "CANDOR-SENTINEL-reads-as-evasive"

// Synthetic firm templates for tests (text form, as a firm library file can be). No
// template ships with the module; these stand in for the ones a firm uploads.
const testResponseTemplate = `{{court}}
Case No. {{case_number}}
{{matter}}
{{title}}
{{role}}'s {{heading}}

{{body}}

_________________________________
{{signature}}

CERTIFICATE OF SERVICE
[Test firm's certificate text]`

const testMotionTemplate = `{{court}}
Case No. {{case_number}}
{{matter}}

{{role}}'s Motion to Compel

{{role}} asks the Court for an order compelling {{opposing_role}} to answer {{title}}.

[The firm's standard paragraph]

{{body}}

_________________________________
Attorney for {{role}}`

const testLetterTemplate = `{{date}}

{{via}}

{{recipient}}

Re: {{matter}}
Case No. {{case_number}}
{{title}}

Dear {{salutation}}:

These are the problems with {{opposing_role}}'s answers to {{title}}:

{{body}}
[The firm's closing paragraph]

_________________________________
Attorney for {{role}}`

// seedOpposing writes a small answers-received set (synthetic fixture firm) with its passes.
func seedOpposing(t *testing.T, db *sql.DB, s *Server) string {
	t.Helper()
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS analyses (id TEXT PRIMARY KEY, set_id TEXT NOT NULL, pass TEXT NOT NULL, status TEXT NOT NULL, result JSONB NOT NULL DEFAULT '{}')`,
		`CREATE TABLE IF NOT EXISTS questions (id TEXT PRIMARY KEY, set_id TEXT NOT NULL, number TEXT NOT NULL, sort_order INT NOT NULL, exact_text TEXT NOT NULL DEFAULT '', client_answer TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE IF NOT EXISTS people_found (id TEXT PRIMARY KEY, set_id TEXT NOT NULL, name TEXT NOT NULL, kind TEXT NOT NULL, role_hint TEXT NOT NULL DEFAULT '', context TEXT NOT NULL DEFAULT '')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	setID := s.id()
	qs := []struct{ n, q, a string }{
		{"1", "INTERROGATORY NO. 1: State the date of first delivery.", "April 14, 2025."},
		{"2", "INTERROGATORY NO. 2: Identify your pricing.", "Defendant objects as overly broad."},
		{"3", "INTERROGATORY NO. 3: State every payment.", ""},
		{"10", "INTERROGATORY NO. 10: List all drivers.", "Dwayne Mockley. Will supplement."},
	}
	for i, q := range qs {
		if _, err := db.Exec(`INSERT INTO questions (id, set_id, number, sort_order, exact_text, client_answer) VALUES ($1,$2,$3,$4,$5,$6)`,
			s.id(), setID, q.n, i, q.q, q.a); err != nil {
			t.Fatal(err)
		}
	}
	passes := map[string]string{
		"inventory":   `{"items":[{"question_number":"1","state":"answered"},{"question_number":"2","state":"objected","objection":{"grounds":"overbroad","text":"Defendant objects as overly broad."}},{"question_number":"3","state":"blank"},{"question_number":10,"state":"answered"}]}`,
		"sufficiency": `{"items":[{"question_number":"1","meets_call":true},{"question_number":"2","meets_call":false,"completeness":"refused","missing":"pricing"},{"question_number":"10","meets_call":false,"completeness":"partial","missing":"names of the other drivers.","why":"Says it will supplement."}]}`,
		"consistency": `{"conflicts":[]}`,
		"candor":      `{"internal":true,"items":[{"question_number":"10","quote":"Will supplement.","reason":"` + candorSentinel + `"}]}`,
		"admissions":  `{"admissions":[{"question_number":"1","quote":"April 14, 2025.","fact":"First delivery was April 14, 2025."}]}`,
	}
	for pass, res := range passes {
		if _, err := db.Exec(`INSERT INTO analyses (id, set_id, pass, status, result) VALUES ($1,$2,$3,'done',$4)`, s.id(), setID, pass, res); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO people_found (id, set_id, name, kind, role_hint, context) VALUES ($1,$2,'Quarry Sample Materials, Inc.','organization','','Interrogatory 1')`, s.id(), setID); err != nil {
		t.Fatal(err)
	}
	return setID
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
  active BOOLEAN NOT NULL DEFAULT true, updated_at TIMESTAMPTZ NOT NULL,
  origin TEXT NOT NULL DEFAULT 'build1', file_name TEXT NOT NULL DEFAULT '', fields TEXT[] NOT NULL DEFAULT '{}', uploaded_by TEXT NULL);
CREATE TABLE setup_attorneys (id TEXT PRIMARY KEY, name TEXT NOT NULL, bar_number TEXT NOT NULL DEFAULT '',
  email TEXT NOT NULL DEFAULT '', phone TEXT NOT NULL DEFAULT '', sort_order INTEGER NOT NULL DEFAULT 0,
  updated_by TEXT NULL, updated_at TIMESTAMPTZ NOT NULL);
CREATE TABLE setup_caption (id TEXT PRIMARY KEY, layout TEXT NOT NULL, heading TEXT NOT NULL DEFAULT '',
  case_label TEXT NOT NULL DEFAULT '', upper_names BOOLEAN NOT NULL DEFAULT true, updated_by TEXT NULL, updated_at TIMESTAMPTZ NOT NULL);
CREATE TABLE setup_checks (item TEXT PRIMARY KEY, checked_values JSONB NOT NULL DEFAULT '{}', checked_by TEXT NULL, checked_at TIMESTAMPTZ NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	return db
}

// The Golden Rule letter is addressed to the matter's opposing counsel party, with that
// contact's current address and email (synthetic fixture firm).
func TestLetterAddressedToOpposingCounsel(t *testing.T) {
	db := openTemplateDB(t)
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := map[string]any{"next_cursor": nil}
		switch r.URL.Path {
		case "/api/v1/matter-parties":
			if r.URL.Query().Get("matter_id") != "m-1" {
				t.Errorf("parties query %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"page": page, "data": []map[string]any{
				{"id": "p-1", "matter_id": "m-1", "contact_id": "c-client", "role": "client", "primary": true},
				{"id": "p-2", "matter_id": "m-1", "contact_id": "c-oc", "role": "opposing counsel", "primary": true},
			}})
		case "/api/v1/contacts/c-oc":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "c-oc", "full_name": "Riley Placeholder"})
		case "/api/v1/contact-addresses":
			_ = json.NewEncoder(w).Encode(map[string]any{"page": page, "data": []map[string]any{
				{"id": "a-old", "contact_id": "c-oc", "primary": true, "line1": "1 Old Road", "city": "Testcounty", "region": "MO", "postal_code": "65000", "effective_to": "2025-01-01"},
				{"id": "a-1", "contact_id": "c-oc", "primary": true, "line1": "2 Example Street", "city": "Testcounty", "region": "MO", "postal_code": "65001"},
			}})
		case "/api/v1/contact-emails":
			_ = json.NewEncoder(w).Encode(map[string]any{"page": page, "data": []map[string]any{
				{"id": "e-1", "contact_id": "c-oc", "primary": true, "email": "riley@example.com"},
			}})
		default:
			http.Error(w, `{"code":"not_found"}`, http.StatusNotFound)
		}
	}))
	t.Cleanup(core.Close)
	s := &Server{c: Config{DB: db, Core: core.URL, HTTP: core.Client(),
		Now:          func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) },
		TemplateText: func(string) (string, error) { return testLetterTemplate, nil }}}
	setID := seedOpposing(t, db, s)
	set := setRow{ID: setID, MatterID: "m-1", Direction: "answers_received", SetType: "interrogatories", Title: "First Interrogatories", PartyRole: "Petitioner"}
	letter, err := s.buildMotionOrLetter(context.Background(), "", set, coreMatter{Name: "Sample v. Placeholder"}, "letter")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Via Email: riley@example.com, and First Class Mail", "Riley Placeholder\n2 Example Street\nTestcounty, MO 65001", "Dear Riley Placeholder:", "Respondent's answers", "Attorney for Petitioner"} {
		if !strings.Contains(letter, want) {
			t.Fatalf("letter missing %q:\n%s", want, letter)
		}
	}
	if strings.Contains(letter, "1 Old Road") || strings.Contains(letter, blankRecipient) {
		t.Fatalf("letter:\n%s", letter)
	}
}
