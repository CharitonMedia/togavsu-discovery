package discovery

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractDefinitionsBlankLines(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("acceptance", "testdata", "definitions-blank-lines.md"))
	if err != nil {
		t.Fatal(err)
	}
	defs, ins := extractDefinitionsAndInstructions(string(b))
	if !strings.Contains(defs, `"You"`) || !strings.Contains(defs, `"Document"`) || !strings.Contains(defs, `"Identify"`) || !strings.Contains(defs, `"Communication"`) {
		t.Fatalf("definitions cut short:\n%s", defs)
	}
	if strings.Contains(defs, "INTERROGATORY") {
		t.Fatalf("definitions spilled into questions:\n%s", defs)
	}
	if !strings.Contains(ins, "Answer each Interrogatory") {
		t.Fatalf("instructions missing: %s", ins)
	}
}

func TestSplitRogsFixture(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("acceptance", "testdata", "served-1-rogs-only.md"))
	if err != nil {
		t.Fatal(err)
	}
	items := splitQuestions(string(b))
	want := 2 * 5
	if len(items) != want {
		t.Fatalf("got %d items, want %d", len(items), want)
	}
	if items[one].Number != "2" || len(items[one].SubParts) != 2*2 {
		t.Fatalf("item 2 subparts: %#v", items[one])
	}
	if detectSetType(items) != "interrogatories" {
		t.Fatalf("type %s", detectSetType(items))
	}
}

func TestSplitRFA(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("acceptance", "testdata", "served-rfa.md"))
	if err != nil {
		t.Fatal(err)
	}
	items := splitQuestions(string(b))
	want := 2 * 2
	if len(items) != want {
		t.Fatalf("got %d RFAs, want %d", len(items), want)
	}
	for _, it := range items {
		if it.ItemType != "request_for_admission" {
			t.Fatalf("item %s type %s", it.Number, it.ItemType)
		}
	}
	if detectSetType(items) != "requests_for_admission" {
		t.Fatal(detectSetType(items))
	}
}
