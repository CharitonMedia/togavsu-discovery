package discovery

import (
	"context"
	"encoding/csv"
	"strings"
	"testing"
	"time"
)

func TestUniqueIDs(t *testing.T) {
	got := uniqueIDs([]string{" a ", "b", "", "a", "c", "b"})
	if strings.Join(got, ",") != "a,b,c" {
		t.Fatalf("uniqueIDs = %v", got)
	}
	if uniqueIDs(nil) != nil {
		t.Fatal("no ids should stay empty")
	}
}

func TestBatesRangeAndTone(t *testing.T) {
	if got := batesRangeText("EX", 1, 4); got != "EX0001 to EX0004" {
		t.Errorf("range %q", got)
	}
	if got := batesRangeText("EX", 5, 5); got != "EX0005" {
		t.Errorf("one page %q", got)
	}
	for status, want := range map[string]string{"discoverable": stDone, "privileged": stAttention, "unreviewed": stNone, "": stNone} {
		if k, w := producibilityTone(status); k != want || w == "" {
			t.Errorf("%q: %s %q", status, k, w)
		}
	}
}

func TestFileFactsFill(t *testing.T) {
	ff := fileFacts{
		marks:           map[string]string{"f1": "discoverable"},
		exhibits:        map[string]exhibitFact{"f1": {ID: "a1", Number: "B"}},
		clearedExhibits: map[string]bool{"f3": true},
		produced:        map[string]productionFact{"f1": {ID: "p1", Name: "First", Bates: "EX0001"}},
		redacted:        map[string]redactedCopy{"f1": {RedactedFileID: "f1r"}},
		recs:            map[string]recFact{"f2": {ID: "r2", Status: "privileged"}},
	}
	a := producedFile{FileID: "f1"}
	ff.fill(&a)
	if a.Producibility != "discoverable" || a.ExhibitNumber != "B" || a.ExhibitID != "a1" || a.ExhibitCleared || a.ProductionID != "p1" || a.Bates != "EX0001" || a.RedactedFileID != "f1r" || a.RecommendationID != "" {
		t.Errorf("f1 facts %+v", a)
	}
	b := producedFile{FileID: "f2", Source: srcFirmAttached}
	ff.fill(&b)
	if b.Producibility != "unreviewed" || b.RecommendationID != "r2" || b.RecommendedWord() != "Privileged" || b.SourceWord() != "Attached by the firm" || b.ExhibitCleared {
		t.Errorf("f2 facts %+v", b)
	}
	if b.StatusKey() != stNone || b.StatusWord() != "Not reviewed" {
		t.Errorf("f2 badge %s %s", b.StatusKey(), b.StatusWord())
	}
	c := producedFile{FileID: "f3"}
	ff.fill(&c)
	if !c.ExhibitCleared || c.ExhibitNumber != "" {
		t.Errorf("f3 cleared exhibit %+v", c)
	}
}

func TestPrivilegeLogCSV(t *testing.T) {
	data, err := privilegeLogCSV([]privilegeEntryView{{Number: "D", Source: "Request 4, First interrogatories", Description: "Notes, call with counsel", Basis: "attorney-client"}})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(string(data))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0][0] != "Exhibit" || rows[1][2] != "Notes, call with counsel" || rows[1][1] != "Request 4, First interrogatories" {
		t.Fatalf("csv %q", rows)
	}
}

func TestReturnToAndFirmTime(t *testing.T) {
	if got := returnTo("/exhibits", "m1", "Exhibit number assigned."); got != "/exhibits?matter_id=m1&message=Exhibit+number+assigned." {
		t.Errorf("returnTo %q", got)
	}
	if got := returnTo("/sets/s1/produced", "", ""); got != "/sets/s1/produced" {
		t.Errorf("returnTo bare %q", got)
	}
	loc := time.FixedZone("CST", -6*3600)
	if got := firmTime("2026-12-18T21:04:00Z", loc); got != "Dec 18, 2026, 3:04 PM" {
		t.Errorf("firmTime %q", got)
	}
	if got := firmTime("not a time", loc); got != "not a time" {
		t.Errorf("firmTime bad %q", got)
	}
}

// What goes out for a file follows its chosen copy, then its Needs redaction mark. A copy
// that is gone or privileged asks for a copy again and never reads as the original.
func TestSetGoesOut(t *testing.T) {
	matter, trashed := "m1", "2026-12-24T00:00:00Z"
	cache := &fileCache{files: map[string]*coreFile{
		"copy":     {ID: "copy", Name: "Statement (redacted).pdf", MatterID: &matter},
		"trashed":  {ID: "trashed", Name: "Old copy.pdf", MatterID: &matter, TrashedAt: &trashed},
		"withheld": {ID: "withheld", Name: "Withheld copy.pdf", MatterID: &matter},
		"hidden":   nil,
	}}
	ff := fileFacts{
		marks:          map[string]string{"withheld": "privileged"},
		needsRedaction: map[string]bool{"marked": true, "marked-copied": true, "privileged": true},
		redacted: map[string]redactedCopy{"marked-copied": {RedactedFileID: "copy"}, "copied": {RedactedFileID: "copy"},
			"copy-trashed": {RedactedFileID: "trashed"}, "copy-hidden": {RedactedFileID: "hidden"}, "copy-withheld": {RedactedFileID: "withheld"}},
	}
	const blocked = "Needs redaction: choose the redacted copy"
	for id, want := range map[string]string{
		"plain":         "Original goes out",
		"marked":        blocked,
		"marked-copied": "Redacted copy goes out: Statement (redacted).pdf",
		"copied":        "Redacted copy goes out: Statement (redacted).pdf",
		"copy-trashed":  blocked,
		"copy-hidden":   blocked,
		"copy-withheld": blocked,
		"privileged":    "",
	} {
		f := producedFile{FileID: id, Producibility: "discoverable"}
		if id == "privileged" {
			f.Producibility = "privileged"
		}
		ff.setGoesOut(context.Background(), cache, matter, &f)
		if f.GoesOutWord() != want {
			t.Errorf("%s: %q, want %q", id, f.GoesOutWord(), want)
		}
		if f.NeedsRedaction != ff.needsRedaction[id] {
			t.Errorf("%s: needs redaction %v", id, f.NeedsRedaction)
		}
	}
}

func TestLooksLikePDF(t *testing.T) {
	for in, want := range map[string]bool{"%PDF-1.7\n": true, "\n%PDF-1.4": true, "plain text": false, "": false} {
		if got := looksLikePDF([]byte(in)); got != want {
			t.Errorf("%q: %v", in, got)
		}
	}
}
