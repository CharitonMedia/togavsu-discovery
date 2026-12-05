package acceptance

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// MOD-DSC-02 Starting from a fixture set of interrogatories reads its Markdown rendition
// and produces every question matching the fixture's answer key (count, numbers, types,
// required flags, Identify hints, and no signature/certificate pulled in as a question).
func TestMODDSC02RogsFixture(t *testing.T) {
	k := installed(t)
	w := k.world()
	md := k.fixture("served-1-rogs-only.md")
	key := k.fixture("served-1-rogs-only.answer-key.md")
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "served-1-rogs-only.pdf", md)
	set := k.startSet(coretest.Attorney, w.Matter, fid, "requests_received")
	id, _ := set["id"].(string)
	got := k.getSet(coretest.Attorney, w.Matter, id)
	qs, _ := got["questions"].([]any)
	if len(qs) != 10 {
		t.Fatalf("got %d questions, want 10: %#v", len(qs), got)
	}
	if typ := str(got["type"]); typ != "interrogatories" {
		t.Fatalf("type %q", typ)
	}
	// Answer key required objection flags.
	required := map[string]string{
		"2": "compound", "3": "overbroad", "4": "privileged", "5": "vague", "6": "compound", "9": "assumes_facts",
	}
	noFlag := map[string]bool{"1": true, "7": true, "8": true, "10": true}
	seen := map[string]bool{}
	for _, raw := range qs {
		q := raw.(map[string]any)
		num := str(q["number"])
		seen[num] = true
		for _, field := range []string{"number", "exact_text", "plain_text", "item_type"} {
			if strings.TrimSpace(str(q[field])) == "" {
				t.Fatalf("question missing %s: %#v", field, q)
			}
		}
		if str(q["item_type"]) != "interrogatory" {
			t.Fatalf("item_type %s for #%s", q["item_type"], num)
		}
		exact := str(q["exact_text"])
		if containsFold(exact, "certificate of service") || containsFold(exact, "example law office") {
			t.Fatalf("signature/certificate pulled into question %s", num)
		}
		hint := str(q["hint"])
		if hint == "" {
			hint = str(q["validation_hint"])
		}
		if strings.Contains(strings.ToLower(exact), "identify") && !strings.Contains(strings.ToLower(hint), "identify") {
			t.Fatalf("question %s missing Identify hint: %q", num, hint)
		}
		wantFlag := required[num]
		flags, _ := q["objection_flags"].([]any)
		if wantFlag != "" {
			found := false
			for _, f := range flags {
				if str(f) == wantFlag {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("question %s missing required flag %s: %#v", num, wantFlag, flags)
			}
		}
		if noFlag[num] && len(flags) > 0 {
			// Answer key: items with no flag. Acceptable extras on 8 only (compound).
			if num != "8" {
				t.Fatalf("question %s should have no required flags, got %#v", num, flags)
			}
		}
	}
	for n := 1; n <= 10; n++ {
		if !seen[itoa(n)] {
			t.Fatalf("missing question number %d (answer key requires 1-10)", n)
		}
	}
	// Definitions and instructions boundaries from the answer key.
	defs := str(got["definitions"])
	ins := str(got["instructions"])
	for _, want := range []string{`"You"`, `"Identify"`, `"Document"`} {
		if !strings.Contains(defs, want) && !strings.Contains(defs, strings.Trim(want, `"`)) {
			t.Fatalf("definitions missing %s per answer key:\n%s", want, defs)
		}
	}
	if !strings.Contains(ins, "56.01") && !strings.Contains(ins, "57.01") {
		t.Fatalf("instructions missing rule cites from answer key:\n%s", ins)
	}
	if !strings.Contains(key, "**10 questions**") {
		t.Fatal("answer key fixture missing count line")
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// MOD-DSC-03 Definitions with blank lines between items are all extracted.
func TestMODDSC03DefinitionsBlankLines(t *testing.T) {
	k := installed(t)
	w := k.world()
	md := k.fixture("definitions-blank-lines.md")
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "defs.pdf", md)
	set := k.startSet(coretest.Attorney, w.Matter, fid, "requests_received")
	got := k.getSet(coretest.Attorney, w.Matter, str(set["id"]))
	defs := str(got["definitions"])
	for _, want := range []string{`"You"`, `"Document"`, `"Identify"`, `"Communication"`} {
		if !strings.Contains(defs, want) {
			t.Fatalf("definitions missing %s:\n%s", want, defs)
		}
	}
}

// MOD-DSC-04 A requests for admission fixture splits into its items.
func TestMODDSC04RFA(t *testing.T) {
	k := installed(t)
	w := k.world()
	md := k.fixture("served-rfa.md")
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "rfa.pdf", md)
	set := k.startSet(coretest.Attorney, w.Matter, fid, "requests_received")
	got := k.getSet(coretest.Attorney, w.Matter, str(set["id"]))
	qs, _ := got["questions"].([]any)
	if len(qs) != 4 {
		t.Fatalf("got %d RFAs, want 4", len(qs))
	}
	for _, raw := range qs {
		q := raw.(map[string]any)
		if str(q["item_type"]) != "request_for_admission" {
			t.Fatalf("type %s", q["item_type"])
		}
	}
	if str(got["type"]) != "requests_for_admission" {
		t.Fatalf("set type %s", got["type"])
	}
}

// MOD-DSC-05 A type correction survives reprocessing (and client answers are kept).
func TestMODDSC05TypeOverride(t *testing.T) {
	k := installed(t)
	w := k.world()
	md := k.fixture("served-1-rogs-only.md")
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "rogs.pdf", md)
	set := k.startSet(coretest.Attorney, w.Matter, fid, "requests_received")
	id := str(set["id"])
	got := k.getSet(coretest.Attorney, w.Matter, id)
	qid := str(got["questions"].([]any)[0].(map[string]any)["id"])
	k.want(k.do(coretest.Attorney, "PUT", "/api/sets/"+id+"/questions/"+qid+"/answer", w.Matter, map[string]any{
		"answer": "Keep me through reprocess",
	}), http.StatusOK)
	k.want(k.do(coretest.Attorney, "PATCH", "/api/sets/"+id, w.Matter, map[string]any{
		"type_override": "mixed",
	}), http.StatusOK)
	k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+id+"/process", w.Matter, nil), http.StatusOK)
	got = k.getSet(coretest.Attorney, w.Matter, id)
	if str(got["type_override"]) != "mixed" {
		t.Fatalf("override lost: %#v", got)
	}
	if str(got["type"]) != "mixed" {
		t.Fatalf("effective type %s", got["type"])
	}
	kept := false
	for _, raw := range got["questions"].([]any) {
		q := raw.(map[string]any)
		if str(q["client_answer"]) == "Keep me through reprocess" {
			kept = true
			break
		}
	}
	if !kept {
		t.Fatal("client answer lost on reprocess")
	}
}

func TestFixtureFilesPresent(t *testing.T) {
	for _, name := range []string{"served-1-rogs-only.md", "served-1-rogs-only.answer-key.md", "served-rfa.md", "definitions-blank-lines.md"} {
		if _, err := os.Stat(filepath.Join("testdata", name)); err != nil {
			t.Fatal(err)
		}
	}
}
