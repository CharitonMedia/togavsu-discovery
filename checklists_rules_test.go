package discovery

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu-discovery/internal/modkit"
)

// Synthetic local rules for the Testcounty Circuit Court, with a table of contents the
// splitter has to see past.
const testRulesMD = `# Local Rules of the Circuit Court of Testcounty

Contents
Rule 1 Scope
Rule 33.01 Interrogatories

## Rule 1 Scope

These rules apply to every case filed in the Circuit Court of Testcounty.

## Rule 33.01 Interrogatories

(a) A party answers interrogatories within thirty (30) days after service.
(b) A copy of each discovery request is not filed with the court.

**Rule 37.1** Motions to compel

Before filing a motion to compel, counsel shall meet and confer in a good faith effort to resolve the dispute.

Rule 50 - Courtroom decorum
Phones are silenced in the courtroom.
`

func TestSplitLocalRules(t *testing.T) {
	rules := splitLocalRules(testRulesMD)
	var nums []string
	for _, r := range rules {
		nums = append(nums, r.Number)
	}
	if want := []string{"1", "33.01", "37.1", "50"}; !reflect.DeepEqual(nums, want) {
		t.Fatalf("numbers %v, want %v", nums, want)
	}
	byNum := map[string]localRule{}
	for _, r := range rules {
		byNum[r.Number] = r
	}
	if r := byNum["33.01"]; r.Heading != "Interrogatories" || !strings.Contains(r.Text, "(b) A copy of each discovery request") ||
		!reflect.DeepEqual(r.Topics, []string{topicDiscovery, topicDeadlines}) {
		t.Errorf("rule 33.01: %+v", r)
	}
	if r := byNum["37.1"]; r.Heading != "Motions to compel" || !reflect.DeepEqual(r.Topics, []string{topicCompel, topicConfer}) {
		t.Errorf("rule 37.1: %+v", r)
	}
	if r := byNum["50"]; r.Heading != "Courtroom decorum" || r.Text != "Phones are silenced in the courtroom." || !reflect.DeepEqual(r.Topics, []string{topicOther}) {
		t.Errorf("rule 50: %+v", r)
	}
	if r := byNum["1"]; !strings.HasPrefix(r.Text, "These rules apply") {
		t.Errorf("the table of contents copy of rule 1 won: %+v", r)
	}
}

func TestSplitLocalRulesOtherShapes(t *testing.T) {
	dotted := "Local practice\n\n1.01 Filing\nFile papers with the clerk.\n\n1.02 Service\nServe every party.\n"
	got := splitLocalRules(dotted)
	if len(got) != 2 || got[0].Number != "1.01" || got[0].Heading != "Filing" || got[1].Text != "Serve every party." {
		t.Errorf("dotted numbers: %+v", got)
	}
	headings := "## 4. Discovery\nDepositions need ten days notice.\n## 5. Trial\nTrials start at nine.\n"
	got = splitLocalRules(headings)
	if len(got) != 2 || got[0].Number != "4" || got[0].Heading != "Discovery" || got[1].Number != "5" {
		t.Errorf("numbered headings: %+v", got)
	}
	long := "Rule 7 " + strings.Repeat("A party who wants more time files a motion before the time runs out. ", 4) + "\nMore text.\n"
	got = splitLocalRules("## " + long)
	if len(got) != 1 || got[0].Heading != "" || !strings.HasPrefix(got[0].Text, "A party who wants more time") {
		t.Errorf("a long first line becomes the text: %+v", got)
	}
	plainInts := "Local Rules of Testcounty\n\n1. Scope\nThese rules apply to civil actions.\n\n2. Discovery\nDepositions require ten days notice.\n"
	got = splitLocalRules(plainInts)
	if len(got) != 2 || got[0].Number != "1" || got[0].Heading != "Scope" || got[0].Text != "These rules apply to civil actions." ||
		got[1].Number != "2" || got[1].Heading != "Discovery" || got[1].Text != "Depositions require ten days notice." ||
		!reflect.DeepEqual(got[1].Topics, []string{topicDiscovery}) {
		t.Errorf("plain-text integer headings: %+v", got)
	}
	if got := splitLocalRules("No numbered rules here.\nJust prose."); got != nil {
		t.Errorf("prose split into %+v", got)
	}
	if got := splitLocalRules("2026 Local Rules\nNo numbered rules here.\nJust prose."); got != nil {
		t.Errorf("prose with leading year split into %+v", got)
	}
}

func TestTopicsAndCourtKey(t *testing.T) {
	if got := cleanTopics([]string{"Deadlines", "nonsense", "discovery", "other"}, ""); !reflect.DeepEqual(got, []string{topicDiscovery, topicDeadlines}) {
		t.Errorf("clean topics %v", got)
	}
	if got := cleanTopics(nil, "Depositions are taken in the courthouse."); !reflect.DeepEqual(got, []string{topicDiscovery}) {
		t.Errorf("tagged topics %v", got)
	}
	if courtKey("  Circuit   Court. ") != "circuit court" || courtKey("") != "" {
		t.Errorf("court key %q", courtKey("  Circuit   Court. "))
	}
}

// The AI task's answer is used when it has rules; otherwise the rule numbers split the
// text, and the answer says the AI was not used.
func TestParseRulesTextAIAndFallback(t *testing.T) {
	var gotTask, gotMatter string
	s := &Server{c: Config{AICall: func(ctx context.Context, tok, task, matterID string, input map[string]any) (string, error) {
		gotTask, gotMatter = task, matterID
		return "```json\n{\"rules\": [{\"number\": 33.01, \"heading\": \"Interrogatories\", \"text\": \"Answer within thirty days.\", \"topics\": [\"discovery\", \"deadlines\"]}, {\"number\": \"\", \"text\": \"dropped\"}]}\n```", nil
	}}}
	s.c.Log = nil
	rules, by, err := s.parseRulesText(context.Background(), "tok", "Circuit Court", testRulesMD)
	if err != nil || by != "ai" || gotTask != aiTaskLocalRules || gotMatter != "" {
		t.Fatalf("by %s err %v task %s matter %q", by, err, gotTask, gotMatter)
	}
	if len(rules) != 1 || rules[0].Number != "33.01" || !reflect.DeepEqual(rules[0].Topics, []string{topicDiscovery, topicDeadlines}) {
		t.Fatalf("rules %+v", rules)
	}
	s.c.AICall = func(ctx context.Context, tok, task, matterID string, input map[string]any) (string, error) {
		return "", errors.New("no provider")
	}
	rules, by, err = s.parseRulesText(context.Background(), "tok", "Circuit Court", testRulesMD)
	if err == nil || by != "rules" || len(rules) != 4 {
		t.Fatalf("fallback: by %s err %v rules %d", by, err, len(rules))
	}
}

// Concurrent reparses for the same court must not duplicate rules, and a slow parse of
// an older upload must not overwrite rules from a newer upload.
func TestParseRuleCourtConcurrencyAndStaleSource(t *testing.T) {
	db := openEventDB(t)
	suf := modkit.RandomHex()[:8]
	userID := "u-" + suf
	courtID := "court-" + suf
	oldFile := "f-old-" + suf
	newFile := "f-new-" + suf
	if _, err := db.Exec(`INSERT INTO core.users (id) VALUES ($1)`, userID); err != nil {
		t.Fatal(err)
	}
	for _, fid := range []string{oldFile, newFile} {
		if _, err := db.Exec(`INSERT INTO core.files (id) VALUES ($1)`, fid); err != nil {
			t.Fatal(err)
		}
	}
	fileBody := map[string]string{
		oldFile: "1. Scope\nOld scope.\n\n2. Discovery\nOld discovery.\n",
		newFile: "1. Newest\nNewest rule text.\n",
	}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for fid, body := range fileBody {
			switch r.URL.Path {
			case "/api/v1/files/" + fid:
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"` + fid + `","current_version_id":"v1"}`))
				return
			case "/api/v1/files/" + fid + "/versions":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[{"id":"v1","number":1}]}`))
				return
			case "/api/v1/files/" + fid + "/versions/v1/download":
				w.Header().Set("Content-Type", "text/plain")
				_, _ = w.Write([]byte(body))
				return
			}
		}
		http.NotFound(w, r)
	}))
	defer core.Close()

	t0 := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC)
	if _, err := db.Exec(`INSERT INTO local_rule_courts (id, court, court_key, county_id, county_name, source_file_id, source_name, source_kind, status, created_by, created_at, updated_at)
VALUES ($1,'Circuit Court','circuit court','','',$2,'old.txt','text','waiting',$3,$4,$4)`, courtID, oldFile, userID, t0); err != nil {
		t.Fatal(err)
	}

	// 1. Two concurrent reparses enter the commit phase together and leave 2 rules, not 4.
	var mu sync.Mutex
	entered := 0
	bothIn := make(chan struct{})
	s := &Server{c: Config{
		DB:     db,
		Core:   core.URL,
		Token:  "tok",
		HTTP:   core.Client(),
		Now:    time.Now,
		AICall: func(ctx context.Context, tok, task, matterID string, input map[string]any) (string, error) {
			mu.Lock()
			entered++
			if entered == 2 {
				close(bothIn)
			}
			mu.Unlock()
			<-bothIn
			return "", errors.New("fallback to rules")
		},
	}}
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = s.parseRuleCourt(context.Background(), "tok", courtID)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent parse %d: %v", i, err)
		}
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM local_rules WHERE court_id = $1`, courtID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("after concurrent reparses: %d rules, want 2", count)
	}

	// 2. A slow parse of oldFile does not overwrite rules after newFile replaces it.
	oldStarted := make(chan struct{})
	releaseOld := make(chan struct{})
	s.c.AICall = func(ctx context.Context, tok, task, matterID string, input map[string]any) (string, error) {
		prompt, _ := input["prompt"].(string)
		if strings.Contains(prompt, "Old scope.") {
			close(oldStarted)
			<-releaseOld
		}
		return "", errors.New("fallback to rules")
	}
	oldDone := make(chan error, 1)
	go func() {
		_, err := s.parseRuleCourt(context.Background(), "tok", courtID)
		oldDone <- err
	}()
	<-oldStarted

	// Simulate a newer upload replacing the source file and parsing it while old parse runs.
	if _, err := db.Exec(`UPDATE local_rule_courts SET source_file_id = $2, source_name = 'new.txt', status = 'waiting', parsed_by = '', message = '', updated_at = $3 WHERE id = $1`,
		courtID, newFile, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.parseRuleCourt(context.Background(), "tok", courtID); err != nil {
		t.Fatalf("parse newer upload: %v", err)
	}
	close(releaseOld)
	if err := <-oldDone; err != nil {
		t.Fatalf("stale parse returned error: %v", err)
	}
	got, err := s.loadRuleCourt(context.Background(), courtID, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.SourceFileID != newFile || len(got.Rules) != 1 || got.Rules[0].Heading != "Newest" {
		t.Fatalf("stale parse overwrote newer upload: %+v", got)
	}
}
