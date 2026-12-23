package discovery

import (
	"strings"
	"testing"
)

// sampleOpposing is answers received shaped like the fixture: 1 answered and complete,
// 2 answered but short, 5 objected, 9 objected and also short, 10 blank (and short).
func sampleOpposing() opposingRead {
	return opposingRead{
		Items: []splitItem{
			{Number: "1", Question: "INTERROGATORY NO. 1: Identify each person answering.", Answer: "Lena Placeholder."},
			{Number: "2", Question: "INTERROGATORY NO. 2: Identify each person with knowledge.", Answer: "Lena Placeholder. Will supplement."},
			{Number: "5", Question: "INTERROGATORY NO. 5: Identify all other customers.", Answer: "Defendant objects as overly broad."},
			{Number: "9", Question: "INTERROGATORY NO. 9: Describe all Communications.", Answer: "Objects as vague. See documents produced."},
			{Number: "10", Question: "INTERROGATORY NO. 10: Identify each trial witness.", Answer: ""},
		},
		Inventory: []inventoryItem{
			{QuestionNumber: "1", State: "answered"},
			{QuestionNumber: "2", State: "answered"},
			{QuestionNumber: "5", State: "objected", Objection: &objection{Grounds: "overly broad", Text: "Defendant objects as overly broad."}},
			{QuestionNumber: "9", State: "objected", Objection: &objection{Grounds: "vagueness", Text: "Objects as vague."}},
			{QuestionNumber: "10", State: "blank"},
		},
		Sufficiency: []sufficiencyItem{
			{QuestionNumber: "1", MeetsCall: true, Completeness: "complete"},
			{QuestionNumber: "10", MeetsCall: false, Completeness: "refused", Missing: "every witness"},
			{QuestionNumber: "2", MeetsCall: false, Completeness: "partial", Missing: "the other drivers.", Why: "The answer promises more names."},
			{QuestionNumber: "9", MeetsCall: false, Completeness: "evasive", Missing: "which documents answer it"},
		},
		HasInv: true, HasSuff: true,
	}
}

// The builder lists every blank, deficient or objected answer once, in number order,
// with the reasons from both passes, and leaves complete answers off.
func TestBuildDeficiencies(t *testing.T) {
	list := buildDeficiencies("interrogatories", sampleOpposing())
	var got []string
	for _, d := range list {
		got = append(got, d.Number+":"+d.Kind)
	}
	if want := "2:deficient 5:objected 9:objected 10:blank"; strings.Join(got, " ") != want {
		t.Fatalf("list %q, want %q", strings.Join(got, " "), want)
	}
	byNum := map[string]deficiency{}
	for _, d := range list {
		byNum[d.Number] = d
	}
	two := byNum["2"]
	if two.Label != "Interrogatory 2" || two.KindWord != "Deficient" || two.Question != "Identify each person with knowledge." {
		t.Errorf("item 2 heading: %+v", two)
	}
	if strings.Join(two.Reasons, "|") != "Partial answer.|Missing: the other drivers.|The answer promises more names." {
		t.Errorf("item 2 reasons: %q", two.Reasons)
	}
	five := byNum["5"]
	if len(five.Reasons) != 1 || five.Reasons[0] != "Objection: Defendant objects as overly broad." {
		t.Errorf("an objection already naming its grounds repeats them: %q", five.Reasons)
	}
	nine := byNum["9"]
	if nine.Kind != "objected" || strings.Join(nine.Reasons, "|") != "Objection: Objects as vague. (Grounds: vagueness)|Missing: which documents answer it." {
		t.Errorf("an objected answer that also falls short keeps both reasons: %+v", nine)
	}
	ten := byNum["10"]
	if ten.Answer != "" || strings.Join(ten.Reasons, "|") != "No answer was given." {
		t.Errorf("a blank answer lists only that it is blank: %+v", ten)
	}
}

// Without the inventory pass the list still comes from sufficiency, and without either
// pass it is empty.
func TestBuildDeficienciesPartialPasses(t *testing.T) {
	a := sampleOpposing()
	a.Inventory, a.HasInv = nil, false
	list := buildDeficiencies("interrogatories", a)
	if len(list) != 3 || list[0].Number != "2" || list[2].Number != "10" || list[2].Kind != "deficient" {
		t.Fatalf("sufficiency alone: %+v", list)
	}
	if got := buildDeficiencies("interrogatories", opposingRead{}); len(got) != 0 {
		t.Fatalf("no passes: %+v", got)
	}
	// A short answer with nothing said about why still says why it is listed.
	b := opposingRead{Items: []splitItem{{Number: "3", Answer: "Yes."}}, Sufficiency: []sufficiencyItem{{QuestionNumber: "3"}}}
	if l := buildDeficiencies("", b); len(l) != 1 || len(l[0].Reasons) != 1 || l[0].Label != "Item 3" {
		t.Fatalf("bare short answer: %+v", l)
	}
}

// Filters keep one kind, counts count every kind, and the kind check refuses others.
func TestFilterAndCountDeficiencies(t *testing.T) {
	list := buildDeficiencies("interrogatories", sampleOpposing())
	if got := filterDeficiencies(list, "objected"); len(got) != 2 || got[0].Number != "5" {
		t.Errorf("objected filter: %+v", got)
	}
	if got := filterDeficiencies(list, "all"); len(got) != len(list) {
		t.Errorf("all filter dropped items")
	}
	c := countDeficiencies(list)
	if c["all"] != 4 || c["blank"] != 1 || c["deficient"] != 1 || c["objected"] != 2 {
		t.Errorf("counts %v", c)
	}
	for _, k := range []string{"", "all", "blank", "deficient", "objected"} {
		if checkKind(k) != nil {
			t.Errorf("kind %q refused", k)
		}
	}
	if checkKind("candor") == nil {
		t.Error("an unknown kind was accepted")
	}
}

// The Word export carries each item with its question, answer and reasons, says when it
// is filtered, and builds a real .docx.
func TestDeficiencyDOCXLines(t *testing.T) {
	set := setRow{Title: "Answers to first interrogatories"}
	m := coreMatter{Name: "Sample v. Placeholder", CaseNumber: "26TC-CV00001"}
	list := buildDeficiencies("interrogatories", sampleOpposing())
	text := strings.Join(deficiencyDOCXLines(set, m, list, ""), "\n")
	for _, want := range []string{"DEFICIENCY LIST", "Case No. 26TC-CV00001", "Interrogatory 10: Blank", "Answer given: none",
		"Reason: Missing: the other drivers.", "Question: Identify all other customers."} {
		if !strings.Contains(text, want) {
			t.Errorf("export lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(strings.ToLower(text), "candor") {
		t.Errorf("export names candor:\n%s", text)
	}
	only := strings.Join(deficiencyDOCXLines(set, m, filterDeficiencies(list, "blank"), "blank"), "\n")
	if !strings.Contains(only, "Showing blank answers only.") || strings.Contains(only, "Interrogatory 5") {
		t.Errorf("filtered export:\n%s", only)
	}
	empty := strings.Join(deficiencyDOCXLines(set, m, nil, ""), "\n")
	if !strings.Contains(empty, "No blank, deficient or objected answers found.") {
		t.Errorf("empty export:\n%s", empty)
	}
	if b := buildDOCX(deficiencyDOCXLines(set, m, list, "")); !strings.HasPrefix(string(b), "PK") {
		t.Error("the export is not a docx")
	}
}

// Pass states read with the foundation status set and a word.
func TestPassTone(t *testing.T) {
	cases := map[string][2]string{"": {stNone, "Not run"}, "running": {stProgress, "Running"}, "done": {stDone, "Done"}, "failed": {stAttention, "Failed"}}
	for state, want := range cases {
		if k, w := passTone(state); k != want[0] || w != want[1] {
			t.Errorf("%q reads %s %s", state, k, w)
		}
	}
	if passLabel("sufficiency") != "Sufficiency" || passLabel("metadata") != "The pass" {
		t.Error("pass labels")
	}
}
