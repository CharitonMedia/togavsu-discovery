package discovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

var checklistTestMax = int64(fallbackChecklistUploadMB) << megabyteShift

func TestChecklistTextParser(t *testing.T) {
	src := "\ufeffDivorce intake documents\r\n\r\nTax returns for the last three years | Your last three tax returns\n  Bank statements since January 2026  \n\nPay stubs |   \nA list of vehicles | \n"
	c, err := parseChecklistFile("divorce.txt", []byte(src), checklistTestMax)
	if err != nil {
		t.Fatal(err)
	}
	want := parsedChecklist{Title: "Divorce intake documents", Kind: "txt", Items: []checklistItem{
		{Text: "Tax returns for the last three years", Plain: "Your last three tax returns"},
		{Text: "Bank statements since January 2026"},
		{Text: "Pay stubs"},
		{Text: "A list of vehicles"},
	}}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("got %+v\nwant %+v", c, want)
	}
}

func TestChecklistTextRefusals(t *testing.T) {
	cases := map[string]struct {
		src, name, msg string
		line           int
	}{
		"empty":      {"\n\n  \n", "a.txt", "The file is empty", 0},
		"title only": {"Just a title\n", "a.txt", "no items", 0},
		"bad pipe":   {"Title\nGood item\n | plain only\n", "a.txt", "no text before the | mark", 3},
		"other kind": {"Title\nItem\n", "a.docx", ".txt or .ts", 0},
		"binary":     {"Title\n\xff\xfe\n", "a.txt", "not plain text", 0},
		"long title": {strings.Repeat("x", checklistTitleMax+one) + "\nItem\n", "a.txt", "title is too long", 1},
		"too many":   {"T\n" + strings.Repeat("item\n", checklistMaxItems+one), "a.txt", "at most", checklistMaxItems + 2},
		"long item":  {"T\n" + strings.Repeat("y", checklistItemMax+one) + "\n", "a.txt", "too long", 2},
		"huge file":  {strings.Repeat("z", int(checklistTestMax)+one), "a.txt", "too large", 0},
	}
	for name, tc := range cases {
		_, err := parseChecklistFile(tc.name, []byte(tc.src), checklistTestMax)
		var ce *checklistError
		if !errors.As(err, &ce) {
			t.Errorf("%s: want a checklist error, got %v", name, err)
			continue
		}
		if !strings.Contains(err.Error(), tc.msg) || ce.Line != tc.line {
			t.Errorf("%s: got line %d %q, want line %d with %q", name, ce.Line, err.Error(), tc.line, tc.msg)
		}
	}
	if _, err := parseChecklistFile("LIST.TXT", []byte("T\nI\n"), checklistTestMax); err != nil {
		t.Errorf("an upper-case extension: %v", err)
	}
}

func TestChecklistTSParser(t *testing.T) {
	src := `// Firm checklist for a dissolution case.
/* Items the client sends
   before the first meeting. */
export const checklist = {
  title: "Dissolution documents",
  items: [
    { text: 'Tax returns for 2023, 2024 and 2025', plain: "Your last three tax returns" },
    { "text": ` + "`Bank statements:\nevery account`" + ` },
    "Pay stubs since \"January\"",
    { text: "Caf\u00e9 receipts \u2192 and \x41 more", },
  ],
} as const;
`
	c, err := parseChecklistFile("dissolution.ts", []byte(src), checklistTestMax)
	if err != nil {
		t.Fatal(err)
	}
	want := parsedChecklist{Title: "Dissolution documents", Kind: "ts", Items: []checklistItem{
		{Text: "Tax returns for 2023, 2024 and 2025", Plain: "Your last three tax returns"},
		{Text: "Bank statements:\nevery account"},
		{Text: `Pay stubs since "January"`},
		{Text: "Caf\u00e9 receipts \u2192 and A more"},
	}}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("got %+v\nwant %+v", c, want)
	}
	def, err := parseChecklistFile("d.ts", []byte(`export default { title: 'Short', items: ['One', 'Two'] }`), checklistTestMax)
	if err != nil || def.Title != "Short" || len(def.Items) != 2 {
		t.Fatalf("export default: %+v %v", def, err)
	}
}

// A .ts file is read, never run: anything outside the object-literal subset is refused
// with the line it is on, and nothing in it is called.
func TestChecklistTSRefusals(t *testing.T) {
	cases := map[string]struct {
		src  string
		line int
		msg  string
	}{
		"function call": {"export const checklist = {\n  title: \"T\",\n  items: [makeItems()],\n}", 3, "function call"},
		"call in title": {"export default {\n  title: String(\"x\"),\n  items: []\n}", 2, "function call"},
		"template expr": {"export const checklist = {\n  title: `Hello ${name}`,\n  items: [\"a\"]\n}", 2, "${...}"},
		"import":        {"import fs from 'fs'\nexport const checklist = { title: 'T', items: ['a'] }", 1, "import is not allowed"},
		"require":       {"export const checklist = {\n  title: 'T',\n  items: [require('./items')],\n}", 3, "require is not allowed"},
		"process":       {"export const checklist = {\n  title: process.env.TITLE,\n  items: ['a'],\n}", 2, "process is not allowed"},
		"require first": {"require('child_process').exec('x')", 1, "require is not allowed"},
		"arrow":         {"export const checklist = {\n  title: 'T',\n  items: (() => ['a'])(),\n}", 3, "function call"},
		"spread":        {"export default {\n  title: 'T',\n  ...more,\n  items: ['a'],\n}", 3, "a dot is not allowed"},
		"computed key":  {"export default {\n  [key]: 'T',\n  items: ['a'],\n}", 2, "computed key"},
		"number":        {"export default {\n  title: 'T',\n  items: [1],\n}", 3, `"1" is not allowed`},
		"method":        {"export default {\n  title() { return 'x' },\n  items: ['a'],\n}", 2, "function"},
		"two exports":   {"export const a = { title: 'T', items: ['a'] }\nexport const b = { title: 'U', items: ['b'] }", 2, "more than one"},
		"extra code":    {"export const checklist = { title: 'T', items: ['a'] };\nconsole.log(checklist)", 2, "console is not allowed"},
		"not exported":  {"const checklist = { title: 'T', items: ['a'] }", 1, "must start with export"},
		"unclosed":      {"export default {\n  title: 'T',\n  items: ['a',\n", 4, "ends before"},
		"open quote":    {"export default {\n  title: 'T,\n  items: ['a'],\n}", 2, "no closing quote"},
		"unknown key":   {"export default {\n  title: 'T',\n  items: ['a'],\n  run: 'x',\n}", 4, "take out run"},
		"item key":      {"export default {\n  title: 'T',\n  items: [{ text: 'a', onLoad: 'x' }],\n}", 3, "take out onLoad"},
		"no items":      {"export default { title: 'T' }", 1, "needs items"},
		"empty items":   {"export default { title: 'T', items: [] }", 0, "no items"},
		"no title":      {"export default {\n  items: ['a'],\n}", 1, "needs a title"},
		"dup key":       {"export default {\n  title: 'T',\n  title: 'U',\n  items: ['a'],\n}", 3, "appears twice"},
		"comment open":  {"export default { title: 'T', items: ['a'] }\n/* never closed", 2, "never ends"},
		"assignment":    {"export default globalThis.x = {}", 1, "globalThis is not allowed"},
		"empty file":    {"// only a comment\n", 0, "The file is empty"},
	}
	for name, tc := range cases {
		_, err := parseChecklistFile("c.ts", []byte(tc.src), checklistTestMax)
		var ce *checklistError
		if !errors.As(err, &ce) {
			t.Errorf("%s: want a refusal, got %v", name, err)
			continue
		}
		if ce.Line != tc.line || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%s: got line %d %q, want line %d with %q", name, ce.Line, err.Error(), tc.line, tc.msg)
		}
	}
}

// The refusal reaches the person as a 422 that names the line.
func TestChecklistRefusalAnswer(t *testing.T) {
	_, err := parseChecklistFile("c.ts", []byte("export default {\n  title: run(),\n  items: []\n}"), checklistTestMax)
	status, body := statusOf(checklistRefusal(err))
	if status != 422 || body["line"] != 2 || !strings.HasPrefix(body["message"].(string), "Line 2: ") {
		t.Fatalf("%d %+v", status, body)
	}
}

// Both upload limits come from module settings, falling back to their manifest defaults.
func TestChecklistUploadLimitSettings(t *testing.T) {
	var mu sync.Mutex
	vals := map[string]string{
		"checklist_upload_max_mb":   "2",
		"local_rules_upload_max_mb": "3",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/modules/"+ID+"/settings" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		var rows []map[string]string
		for k, v := range vals {
			rows = append(rows, map[string]string{"key": k, "value": v})
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rows)
	}))
	defer srv.Close()

	s := New(Config{Core: srv.URL, Token: "tok", HTTP: srv.Client()})
	ctx := context.Background()
	if got := s.uploadLimitBytes(ctx, "checklist_upload_max_mb", fallbackChecklistUploadMB); got != int64(2)<<megabyteShift {
		t.Fatalf("checklist limit = %d, want 2 MiB", got)
	}
	if got := s.uploadLimitBytes(ctx, "local_rules_upload_max_mb", fallbackRulesUploadMB); got != int64(3)<<megabyteShift {
		t.Fatalf("local rules limit = %d, want 3 MiB", got)
	}
	if got := s.uploadLimitBytes(ctx, "missing_key", fallbackRulesUploadMB); got != int64(fallbackRulesUploadMB)<<megabyteShift {
		t.Fatalf("fallback limit = %d, want 64 MiB", got)
	}

	// A checklist over 1 MiB passes when checklist_upload_max_mb is 2, and is refused at 1.
	big := []byte("Big checklist\n" + strings.Repeat(strings.Repeat("a", 6000)+"\n", 200))
	req := httptest.NewRequest(http.MethodPost, "/api/checklists/preview?name=big.txt", bytes.NewReader(big))
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	s.previewChecklist(rec, req, viewer{UserID: "u1"})
	if rec.Code != http.StatusOK {
		t.Fatalf("preview at 2 MiB limit: %d %s", rec.Code, rec.Body.String())
	}

	mu.Lock()
	vals["checklist_upload_max_mb"] = "1"
	mu.Unlock()
	req2 := httptest.NewRequest(http.MethodPost, "/api/checklists/preview?name=big.txt", bytes.NewReader(big))
	req2.Header.Set("Content-Type", "text/plain")
	rec2 := httptest.NewRecorder()
	s.previewChecklist(rec2, req2, viewer{UserID: "u1"})
	if rec2.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("preview at 1 MiB limit: %d %s, want 413", rec2.Code, rec2.Body.String())
	}
}
