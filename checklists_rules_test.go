package discovery

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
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
	if got := splitLocalRules("No numbered rules here.\nJust prose."); got != nil {
		t.Errorf("prose split into %+v", got)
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
