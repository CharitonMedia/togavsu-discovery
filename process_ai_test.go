package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeCore serves the module settings and the deadline operations used by processing.
type fakeCore struct {
	mu       sync.Mutex
	settings map[string]string
	patches  map[string]map[string]any
}

func newFakeCore(t *testing.T, settings map[string]string) (*fakeCore, *httptest.Server) {
	t.Helper()
	fc := &fakeCore{settings: settings, patches: map[string]map[string]any{}}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/modules/"+ID+"/settings":
			var rows []map[string]string
			for k, v := range fc.settings {
				rows = append(rows, map[string]string{"key": k, "value": v})
			}
			_ = json.NewEncoder(w).Encode(rows)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/deadlines":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			fc.mu.Lock()
			fc.patches["dl-client"] = body
			fc.mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "dl-client"})
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/deadlines/"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			fc.mu.Lock()
			fc.patches[strings.TrimPrefix(r.URL.Path, "/api/v1/deadlines/")] = body
			fc.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "dl-1"})
		default:
			http.Error(w, `{"code":"not_found"}`, http.StatusNotFound)
		}
	}))
	t.Cleanup(ts.Close)
	return fc, ts
}

const servedRogs = `PLAINTIFF'S FIRST SET OF INTERROGATORIES
DEFINITIONS
A. "Identify" means to state the person's full name, address, telephone number and relationship to You.
INSTRUCTIONS
1. Answer each Interrogatory separately.
INTERROGATORIES
INTERROGATORY NO. 1: Identify each person answering these Interrogatories.
INTERROGATORY NO. 2: State the date of the first delivery.
INTERROGATORY NO. 3: Produce all documents since birth about the Supply Agreement.
CERTIFICATE OF SERVICE
The undersigned certifies that on October 1, 2026, a copy was served on counsel.
`

func TestDeadlineRecomputeRepairsPartialCoreUpdate(t *testing.T) {
	ctx := context.Background()
	db := openProcessDB(t)
	fc, ts := newFakeCore(t, nil)
	s := processTestServer(db)
	s.c.Core = ts.URL
	rejectClient := true
	s.c.HTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme+"://"+r.URL.Host != ts.URL {
			return nil, errors.New("deadline test refuses requests outside the local core")
		}
		if rejectClient && r.Method == http.MethodPatch && r.URL.Path == "/api/v1/deadlines/dl-client" {
			return nil, errors.New("temporary client calendar failure")
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	id := seedProcessSet(t, db, s, "ready", false, servedRogs)
	if _, err := db.Exec(`UPDATE sets SET date_served = '2026-10-01', response_deadline = '2026-10-31', deadline_id = 'dl-1' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO set_deadlines (set_id, firm_override, client_due_date, client_deadline_id, updated_at)
VALUES ($1, '2026-11-03', '2026-10-26', 'dl-client', $2)`, id, s.now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.recomputeDeadlines(ctx, "", id); err == nil {
		t.Fatal("expected the client deadline update to fail")
	}
	fc.mu.Lock()
	firmDue := fc.patches["dl-1"]["due_on"]
	fc.mu.Unlock()
	if firmDue != "2026-11-03" {
		t.Fatalf("first firm calendar date = %v", firmDue)
	}
	if _, err := db.Exec(`UPDATE set_deadlines SET firm_override = NULL WHERE set_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	rejectClient = false
	if _, err := s.recomputeDeadlines(ctx, "", id); err != nil {
		t.Fatal(err)
	}
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if fc.patches["dl-1"]["due_on"] != "2026-10-31" || fc.patches["dl-client"]["due_on"] != "2026-10-26" {
		t.Fatalf("calendar was not reconciled: %#v", fc.patches)
	}
}

// MOD-DSC-02 with a model: the questions task runs per chunk of chunk_size items with the
// library keys in its prompt, its plain text, answer type and hint land on the questions,
// and the metadata task's served date moves the response deadline to served + response_days.
func TestRequestsAIChunksMetadataAndDeadline(t *testing.T) {
	db := openProcessDB(t)
	fc, ts := newFakeCore(t, map[string]string{"chunk_size": "2", "response_days": "30"})
	var mu sync.Mutex
	var chunks []string
	var system string
	s := processTestServer(db)
	s.c.Core, s.c.HTTP = ts.URL, ts.Client()
	s.c.AICall = func(ctx context.Context, tok, task, matterID string, input map[string]any) (string, error) {
		prompt, _ := input["prompt"].(string)
		switch task {
		case aiTaskMetadata:
			return "```json\n{\"title\":\"Plaintiff's First Set of Interrogatories\",\"type\":\"interrogatories\",\"serving_party\":\"Plaintiff\",\"date_served\":\"2026-10-02\"}\n```", nil
		case aiTaskQuestions:
			mu.Lock()
			chunks = append(chunks, prompt)
			system, _ = input["system"].(string)
			mu.Unlock()
			var qs []string
			for _, n := range []string{"1", "2", "3"} {
				if strings.Contains(prompt, `<item number="`+n+`">`) {
					qs = append(qs, `{"number":`+n+`,"plain_text":"Plain `+n+`","answer_type":"date","validation_hint":"Hint `+n+`","objection_flags":["overbroad,not_a_key"]}`)
				}
			}
			return `{"questions":[` + strings.Join(qs, ",") + `]}`, nil
		}
		return "", errors.New("unexpected task " + task)
	}
	now := s.now()
	if _, err := db.Exec(`INSERT INTO objections (id, key, label, body, sort_order, active, updated_at) VALUES ('o1','overbroad','Overbroad','b',1,true,$1)`, now); err != nil {
		t.Fatal(err)
	}
	setID := seedProcessSet(t, db, s, "processing", false, servedRogs)
	if _, err := db.Exec(`UPDATE sets SET deadline_id = 'dl-1' WHERE id = $1`, setID); err != nil {
		t.Fatal(err)
	}
	if err := s.runProcessing(context.Background(), "", setID); err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 || !strings.Contains(chunks[0], `<item number="2">`) || strings.Contains(chunks[0], `<item number="3">`) {
		t.Fatalf("want two chunks of chunk_size 2, got %d: %q", len(chunks), chunks)
	}
	if !strings.Contains(chunks[0], "<definitions>") || !strings.Contains(chunks[0], "<instructions>") {
		t.Fatalf("chunk prompt lacks definitions or instructions: %s", chunks[0])
	}
	if !strings.Contains(system, "overbroad") || !strings.Contains(system, "plain_text") {
		t.Fatalf("questions system prompt: %q", system)
	}
	rows, err := db.Query(`SELECT number, plain_text, answer_type, validation_hint, objection_flags FROM questions WHERE set_id = $1 ORDER BY sort_order`, setID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var num, plain, at, hint string
		var flags []string
		if err := rows.Scan(&num, &plain, &at, &hint, textArray(&flags)); err != nil {
			t.Fatal(err)
		}
		n++
		if plain != "Plain "+num || at != "date" || hint != "Hint "+num {
			t.Fatalf("question %s not enriched: %q %q %q", num, plain, at, hint)
		}
		for _, f := range flags {
			if f != "overbroad" {
				t.Fatalf("flag outside the library kept: %v", flags)
			}
		}
	}
	if n != 3 {
		t.Fatalf("%d questions", n)
	}
	var title, served, due string
	if err := db.QueryRow(`SELECT title, to_char(date_served,'YYYY-MM-DD'), to_char(response_deadline,'YYYY-MM-DD') FROM sets WHERE id = $1`, setID).Scan(&title, &served, &due); err != nil {
		t.Fatal(err)
	}
	if title != "Plaintiff's First Set of Interrogatories" || served != "2026-10-02" || due != "2026-11-01" {
		t.Fatalf("title %q served %q due %q", title, served, due)
	}
	if got := fc.patches["dl-1"]; got == nil || got["due_on"] != "2026-11-01" {
		t.Fatalf("core deadline not moved: %#v", fc.patches)
	}
	if got := fc.patches["dl-client"]; got == nil || got["due_on"] != "2026-10-27" {
		t.Fatalf("client deadline not created: %#v", fc.patches)
	}
	var metaStatus, qStatus string
	_ = db.QueryRow(`SELECT status FROM analyses WHERE set_id = $1 AND pass = 'metadata'`, setID).Scan(&metaStatus)
	_ = db.QueryRow(`SELECT status FROM analyses WHERE set_id = $1 AND pass = 'questions'`, setID).Scan(&qStatus)
	if metaStatus != "done" || qStatus != "done" {
		t.Fatalf("metadata %s questions %s", metaStatus, qStatus)
	}
}

// Without a model the rule-based split and the certificate's served date stand, and the
// AI passes show failed (Retry) instead of passing silently.
func TestRequestsWithoutAIKeepRulesAndShowRetry(t *testing.T) {
	db := openProcessDB(t)
	_, ts := newFakeCore(t, map[string]string{"chunk_size": "15", "response_days": "30"})
	s := processTestServer(db)
	s.c.Core, s.c.HTTP = ts.URL, ts.Client()
	setID := seedProcessSet(t, db, s, "processing", false, servedRogs)
	if err := s.runProcessing(context.Background(), "", setID); err != nil {
		t.Fatal(err)
	}
	var served, due, status string
	if err := db.QueryRow(`SELECT to_char(date_served,'YYYY-MM-DD'), to_char(response_deadline,'YYYY-MM-DD'), status FROM sets WHERE id = $1`, setID).Scan(&served, &due, &status); err != nil {
		t.Fatal(err)
	}
	if served != "2026-10-01" || due != "2026-10-31" || status != "ready" {
		t.Fatalf("served %q due %q status %q", served, due, status)
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM questions WHERE set_id = $1`, setID).Scan(&n)
	if n != 3 {
		t.Fatalf("%d questions", n)
	}
	var meta, qs string
	_ = db.QueryRow(`SELECT status FROM analyses WHERE set_id = $1 AND pass = 'metadata'`, setID).Scan(&meta)
	_ = db.QueryRow(`SELECT status FROM analyses WHERE set_id = $1 AND pass = 'questions'`, setID).Scan(&qs)
	if meta != "failed" || qs != "failed" {
		t.Fatalf("metadata %s questions %s; want failed with Retry", meta, qs)
	}
}

const receivedAnswers = `DEFENDANT'S ANSWERS TO PLAINTIFF'S FIRST SET OF INTERROGATORIES
INTERROGATORY NO. 1: Identify each person answering.
ANSWER: Lena Placeholder, Vice President of Operations, Quarry Sample Materials, Inc.
INTERROGATORY NO. 2: Identify all other customers.
ANSWER: Defendant objects to this Interrogatory as overly broad.
INTERROGATORY NO. 3: Identify each trial witness.
ANSWER:
`

// MOD-DSC-10 and 11 with a model: answers received split each question from its answer,
// each pass gets the items and saves its own result, people keeps organizations, and a
// failed pass shows Retry while the others stand.
func TestAnswersReceivedSplitAndPasses(t *testing.T) {
	db := openProcessDB(t)
	s := processTestServer(db)
	var prompts sync.Map
	s.c.AICall = func(ctx context.Context, tok, task, matterID string, input map[string]any) (string, error) {
		prompts.Store(task, input["prompt"])
		switch task {
		case aiTaskInventory:
			return `{"items":[{"question_number":"1","state":"answered","objection":null,"answer_summary":"names Lena"},{"question_number":2,"state":"objected","objection":{"grounds":"overly broad","text":"Defendant objects to this Interrogatory as overly broad."}}]}`, nil
		case aiTaskPeople:
			return `{"people":[{"name":"Lena Placeholder","kind":"person","question_number":"1","quote":"Lena Placeholder, Vice President","role_hint":"Defendant's VP","contact":""},{"name":"Quarry Sample Materials, Inc.","kind":"organization","question_number":"1","quote":"Quarry Sample Materials, Inc.","role_hint":"Defendant","contact":""}]}`, nil
		case aiTaskSufficiency:
			return `{"items":[{"question_number":"3","meets_call":false,"completeness":"refused","missing":"any witness","why":"No answer."}]}`, nil
		case aiTaskConsistency:
			return "", errors.New("provider down")
		case aiTaskCandor:
			return `{"items":[]}`, nil
		case aiTaskAdmissions:
			return `{"admissions":[{"question_number":"1","quote":"Lena Placeholder, Vice President","fact":"Lena Placeholder answered."}]}`, nil
		}
		return "", errors.New("unexpected task " + task)
	}
	setID := seedProcessSet(t, db, s, "processing", false, receivedAnswers)
	if _, err := db.Exec(`UPDATE sets SET direction = 'answers_received' WHERE id = $1`, setID); err != nil {
		t.Fatal(err)
	}
	if err := s.runProcessing(context.Background(), "", setID); err != nil {
		t.Fatal(err)
	}
	var q2, a2 string
	if err := db.QueryRow(`SELECT exact_text, client_answer FROM questions WHERE set_id = $1 AND number = '2'`, setID).Scan(&q2, &a2); err != nil {
		t.Fatal(err)
	}
	if q2 != "Identify all other customers." || a2 != "Defendant objects to this Interrogatory as overly broad." {
		t.Fatalf("split: %q / %q", q2, a2)
	}
	p, _ := prompts.Load(aiTaskSufficiency)
	if ps, _ := p.(string); !strings.Contains(ps, "<answer>\nDefendant objects") || !strings.Contains(ps, "(no answer given)") {
		t.Fatalf("sufficiency prompt lacks items: %v", p)
	}
	status := map[string]string{}
	result := map[string]map[string]any{}
	rows, err := db.Query(`SELECT pass, status, result FROM analyses WHERE set_id = $1`, setID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var pass, st string
		var raw []byte
		if err := rows.Scan(&pass, &st, &raw); err != nil {
			t.Fatal(err)
		}
		status[pass] = st
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		result[pass] = m
	}
	_ = rows.Close()
	for _, pass := range []string{"inventory", "people", "sufficiency", "candor", "admissions"} {
		if status[pass] != "done" {
			t.Fatalf("%s: %s", pass, status[pass])
		}
	}
	var overall string
	if err := db.QueryRow("SELECT status FROM sets WHERE id=$1", setID).Scan(&overall); err != nil || overall != "failed" {
		t.Fatalf("incomplete analysis %s %v", overall, err)
	}
	if status["consistency"] != "failed" {
		t.Fatalf("consistency %s; want failed", status["consistency"])
	}
	inv, _ := result["inventory"]["items"].([]any)
	if len(inv) != 3 || inv[2].(map[string]any)["state"] != "blank" {
		t.Fatalf("inventory must cover every item, the skipped blank one by rule: %#v", inv)
	}
	if result["candor"]["internal"] != true {
		t.Fatal("candor not marked internal")
	}
	var orgs int
	_ = db.QueryRow(`SELECT COUNT(*) FROM people_found WHERE set_id = $1 AND kind = 'organization'`, setID).Scan(&orgs)
	if orgs != 1 {
		t.Fatalf("organizations: %d", orgs)
	}
}

func TestStandaloneDiscoveryHeadings(t *testing.T) {
	items := splitQuestions("Request 1\n\nIdentify all witnesses.\nRequest 2\nProduce all exhibits.")
	if len(items) != 2 || items[0].ExactText != "Identify all witnesses." || items[1].Number != "2" {
		t.Fatal(items)
	}
	if len(splitQuestions("Request 1 is disputed.")) != 0 || len(splitQuestions("Request 1")) != 0 {
		t.Fatal("unrelated sentence or empty heading")
	}
	for _, input := range []string{"Response 1\n\nAvery Sample.", "Request 1\nName?\nResponse 1\nAvery Sample."} {
		items := answerItems(input)
		if len(items) != 1 {
			t.Fatal(items)
		}
		_, answer := splitAnswer(items[0].ExactText)
		if answer != "Avery Sample." {
			t.Fatalf("%s: %v", input, items)
		}
	}
}
func TestNoFalseAnalysis(t *testing.T) {
	db := openProcessDB(t)
	s := processTestServer(db)
	id := seedProcessSet(t, db, s, "processing", false, "No numbered responses")
	if _, err := db.Exec("UPDATE sets SET direction='answers_received' WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	if err := s.runProcessing(context.Background(), "", id); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := db.QueryRow("SELECT status FROM sets WHERE id=$1", id).Scan(&status); err != nil || status != "failed" {
		t.Fatalf("%s %v", status, err)
	}
}

func TestNumberedAnswerPairsAndKinds(t *testing.T) {
	items := answerItems("1. Identify all witnesses.\nRESPONSE 1: Avery Sample.\n2. State the date.\nRESPONSE 2: October 1.")
	if len(items) != 2 {
		t.Fatal(items)
	}
	for i, want := range [][2]string{{"Identify all witnesses.", "Avery Sample."}, {"State the date.", "October 1."}} {
		q, a := splitAnswer(items[i].ExactText)
		if q != want[0] || a != want[1] {
			t.Fatal(q, a)
		}
	}
	for heading, kind := range map[string]string{"INTERROGATORIES": "interrogatory", "REQUESTS FOR PRODUCTION": "request_for_production", "REQUESTS FOR ADMISSION": "request_for_admission"} {
		items := answerItems("RESPONSES TO " + heading + "\nResponse 1\nAvery Sample.")
		if len(items) != 1 || items[0].ItemType != kind {
			t.Fatal(items)
		}
	}
}
