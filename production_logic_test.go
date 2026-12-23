package discovery

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu-discovery/internal/modkit"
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

func TestRedactionUnavailable(t *testing.T) {
	cases := map[string]struct {
		err  error
		want bool
	}{
		"unlinked":   {&coreError{Status: http.StatusConflict, Code: "contract_unlinked"}, true},
		"scope":      {&coreError{Status: http.StatusForbidden, Code: "scope_denied"}, true},
		"forbidden":  {&coreError{Status: http.StatusForbidden, Code: "forbidden"}, true},
		"no op":      {&coreError{Status: http.StatusNotFound, Code: "not_found"}, true},
		"core error": {&coreError{Status: http.StatusBadGateway, Code: "provider_down"}, false},
		"other":      {errors.New("network"), false},
		"nil":        {nil, false},
	}
	for name, c := range cases {
		if got := redactionUnavailable(c.err); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// redactServer is a Server whose core answers the redact contract call with reply.
func redactServer(t *testing.T, status int, reply any, seen *map[string]any) *Server {
	t.Helper()
	return &Server{c: Config{
		Core: "http://core.test",
		Now:  func() time.Time { return time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC) },
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/api/v1/modules/contracts/pdf.redact.v1/redact" || r.Method != http.MethodPost {
				return jsonResponse(http.StatusNotFound, map[string]string{"code": "not_found"}), nil
			}
			if r.Header.Get(modkit.ContextHeader) != "viewer-token" {
				t.Errorf("the viewer's context token is not forwarded")
			}
			b, _ := io.ReadAll(r.Body)
			if seen != nil {
				_ = json.Unmarshal(b, seen)
			}
			return jsonResponse(status, reply), nil
		})},
	}}
}

func TestRequestRedaction(t *testing.T) {
	ctx := context.Background()
	var body map[string]any
	s := redactServer(t, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"file_id": "copy-1"}}, &body)
	id, err := s.requestRedaction(ctx, "viewer-token", "req-1", "m1", "f1")
	if err != nil || id != "copy-1" {
		t.Fatalf("redact: %q %v", id, err)
	}
	in, _ := body["input"].(map[string]any)
	if body["request_id"] != "req-1" || in["file_id"] != "f1" || in["matter_id"] != "m1" {
		t.Errorf("envelope %v", body)
	}

	s = redactServer(t, http.StatusConflict, map[string]any{"code": "contract_unlinked", "detail": "no provider is linked"}, nil)
	_, err = s.requestRedaction(ctx, "viewer-token", "req-2", "m1", "f1")
	status, out := statusOf(err)
	if status != http.StatusConflict || out["code"] != "redaction_unavailable" || !strings.Contains(out["message"].(string), "togavsu-pdf") {
		t.Errorf("unlinked: %d %v", status, out)
	}

	s = redactServer(t, http.StatusOK, map[string]any{"ok": false, "error": map[string]any{"code": "not_pdf", "message": "This file is not a PDF."}}, nil)
	_, err = s.requestRedaction(ctx, "viewer-token", "req-3", "m1", "f1")
	status, out = statusOf(err)
	if status != http.StatusUnprocessableEntity || out["message"] != "This file is not a PDF." || out["provider_code"] != "not_pdf" {
		t.Errorf("provider refusal: %d %v", status, out)
	}

	s = redactServer(t, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"file_id": "f1"}}, nil)
	if _, err = s.requestRedaction(ctx, "viewer-token", "req-4", "m1", "f1"); err == nil {
		t.Error("a reply naming the original as the copy was taken")
	}
}
