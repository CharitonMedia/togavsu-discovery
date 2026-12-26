package discovery

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// C01: the split reads its own quality with the requests, so an empty or partial read
// is flagged for correction before the set is shared or finalized.

func TestSplitQualityLabelledFormat(t *testing.T) {
	md := "INTERROGATORY NO. 1: Identify each person.\n\nINTERROGATORY NO. 2: State each document.\n"
	items, q := splitQuestionsWithQuality(md)
	if len(items) != 2 || q.Flag != "" || len(q.Missed) != 0 {
		t.Fatalf("labelled: %d items %#v", len(items), q)
	}
	if items[0].ItemType != "interrogatory" {
		t.Fatalf("type: %q", items[0].ItemType)
	}
}

func TestSplitQualityBareNumberedFormats(t *testing.T) {
	for _, tc := range []struct {
		name, md string
	}{
		{"period", "1. Identify each person.\n2. State each document.\n"},
		{"paren", "1) Identify each person.\n2) State each document.\n"},
	} {
		items, q := splitQuestionsWithQuality(tc.md)
		if len(items) != 2 || q.Flag != "" {
			t.Fatalf("%s: %d items %#v", tc.name, len(items), q)
		}
		for _, it := range items {
			if it.ItemType != "interrogatory" {
				t.Fatalf("%s: type %q", tc.name, it.ItemType)
			}
		}
	}
}

func TestSplitQualityEmptyRead(t *testing.T) {
	for _, tc := range []struct {
		name, md string
	}{
		{"blank", ""},
		{"no requests", "Dear Counsel,\n\nPlease find the attached letter. It carries no numbered requests.\n\nRespectfully submitted,\n"},
		{"definitions only", "DEFINITIONS\n1. \"You\" means the client.\n2. \"Document\" means any writing.\n"},
	} {
		items, q := splitQuestionsWithQuality(tc.md)
		if len(items) != 0 || q.Flag != "empty" {
			t.Fatalf("%s: %d items %#v", tc.name, len(items), q)
		}
	}
}

func TestSplitQualityOneMissedLabelled(t *testing.T) {
	// The split takes NO. 1 and NO. 3 but misses the "NUMBER 2" shape.
	md := "INTERROGATORY NO. 1: First?\n\nINTERROGATORY NUMBER 2: Second?\n\nINTERROGATORY NO. 3: Third?\n"
	items, q := splitQuestionsWithQuality(md)
	if len(items) != 2 || q.Flag != "partial" || strings.Join(q.Missed, ",") != "2" {
		t.Fatalf("missed: %d items %#v", len(items), q)
	}
}

func TestSplitQualitySequenceGap(t *testing.T) {
	// A request numbered 2 that the split never saw at all: the gap between 1 and 3
	// reports the missed number.
	for _, tc := range []struct {
		name, md string
	}{
		{"labelled", "INTERROGATORY NO. 1: One?\n\nINTERROGATORY NO. 3: Three?\n"},
		{"bare", "1. One?\n3. Three?\n"},
	} {
		items, q := splitQuestionsWithQuality(tc.md)
		if len(items) != 2 || q.Flag != "partial" || strings.Join(q.Missed, ",") != "2" {
			t.Fatalf("%s gap: %d items %#v", tc.name, len(items), q)
		}
	}
}

func TestSplitQualityLargeGapIgnored(t *testing.T) {
	// A stray year in the numbering is not a missed request: gaps above the cap stand.
	md := "INTERROGATORY NO. 1: One?\n\nINTERROGATORY NO. 2026: A stray year?\n"
	_, q := splitQuestionsWithQuality(md)
	if q.Flag != "" {
		t.Fatalf("stray year flagged: %#v", q)
	}
}

func TestSplitQualityMissedInOrderAndDeduped(t *testing.T) {
	md := "INTERROGATORY NO. 1: One?\n" +
		"INTERROGATORY NUMBER 5: Five?\n" +
		"INTERROGATORY NUMBER 3: Three?\n" +
		"INTERROGATORY NUMBER 5: Five again?\n"
	_, q := splitQuestionsWithQuality(md)
	if q.Flag != "partial" || strings.Join(q.Missed, ",") != "5,3" {
		t.Fatalf("missed order: %#v", q)
	}
}

func TestSplitQualityBareSkipsInstructionBlock(t *testing.T) {
	md := "INSTRUCTIONS\n" +
		"1. Answer each interrogatory separately.\n" +
		"2. Answer fully and in writing.\n" +
		"\n" +
		"1. Identify each person.\n" +
		"2. State each document.\n"
	items, q := splitQuestionsWithQuality(md)
	if len(items) != 2 || q.Flag != "" {
		t.Fatalf("block skip: %d items %#v", len(items), q)
	}
	if items[0].Number != "1" || items[1].Number != "2" {
		t.Fatalf("numbers: %q %q", items[0].Number, items[1].Number)
	}
}

func TestSplitQualityBareStopsAtSignature(t *testing.T) {
	md := "1. Identify each person.\n2. State each document.\n\nRespectfully submitted,\n\nJordan Testwell\n"
	items, _ := splitQuestionsWithQuality(md)
	if len(items) != 2 {
		t.Fatalf("signature: %d items", len(items))
	}
}

func TestSplitQualityBareItemType(t *testing.T) {
	for _, tc := range []struct {
		name, md, want string
	}{
		{"rfp", "REQUESTS FOR PRODUCTION\n1. Produce the documents.\n", "request_for_production"},
		{"rfa", "REQUEST FOR ADMISSION\n1) Admit the first fact.\n", "request_for_admission"},
		{"default", "1. Identify each person.\n", "interrogatory"},
	} {
		items, _ := splitQuestionsWithQuality(tc.md)
		if len(items) != 1 || items[0].ItemType != tc.want {
			t.Fatalf("%s: %d items, want type %q", tc.name, len(items), tc.want)
		}
	}
}

func TestSplitQualityLabelledWinsOverBareLines(t *testing.T) {
	// A bare "3." line in a labelled document is list text, not a missed request.
	md := "INTERROGATORY NO. 1: Identify?\n\nNotes:\n3. A bare list line.\n"
	items, q := splitQuestionsWithQuality(md)
	if len(items) != 1 || q.Flag != "" {
		t.Fatalf("labelled wins: %d items %#v", len(items), q)
	}
}

func TestSplitQualityRogsFixtureClean(t *testing.T) {
	for _, tc := range []struct {
		file string
		want int
	}{
		{"served-1-rogs-only.md", 10},
		{"served-2-rfp-only.md", 8},
		{"served-3-mixed.md", 12},
		{"served-rfa.md", 4},
	} {
		b, err := os.ReadFile(filepath.Join("acceptance", "testdata", tc.file))
		if err != nil {
			t.Fatal(err)
		}
		items, q := splitQuestionsWithQuality(string(b))
		if len(items) != tc.want || q.Flag != "" {
			t.Fatalf("%s: %d items (want %d) %#v", tc.file, len(items), tc.want, q)
		}
	}
}

func TestSplitQualityBareOneMissed(t *testing.T) {
	md := "1. Identify each person.\nQuestion 2: State each document.\n3. Describe each defense.\n"
	items, q := splitQuestionsWithQuality(md)
	if len(items) != 2 || q.Flag != "partial" || strings.Join(q.Missed, ",") != "2" {
		t.Fatalf("bare missed: %d items %#v", len(items), q)
	}
}

func TestSplitQualityMixedUntakenNotMasked(t *testing.T) {
	md := "INTERROGATORY NO. 1: First?\n\nINTERROGATORY NO. 2: Second?\n\n" +
		"REQUEST FOR PRODUCTION NO. 1: First doc.\n\nREQUEST FOR PRODUCTION NUMBER 2: Second doc.\n"
	items, q := splitQuestionsWithQuality(md)
	if len(items) != 3 || q.Flag != "partial" || strings.Join(q.Missed, ",") != "2" {
		t.Fatalf("mixed untaken: %d items %#v", len(items), q)
	}
}

func TestSplitQualityLabelledGap(t *testing.T) {
	md := "INTERROGATORY NO. 1: First?\n\nQuestion 2: Second?\n\nINTERROGATORY NO. 3: Third?\n"
	items, q := splitQuestionsWithQuality(md)
	if len(items) != 2 || q.Flag != "partial" || strings.Join(q.Missed, ",") != "2" {
		t.Fatalf("labelled gap: %d items %#v", len(items), q)
	}
}
