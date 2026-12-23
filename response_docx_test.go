package discovery

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

// responseTestServer is a server on a scratch schema with the tables the response
// export reads, and the shipped response template through the test seam.
func responseTestServer(t *testing.T, extra string) (*Server, *sql.DB) {
	t.Helper()
	db := openTemplateDB(t)
	s := &Server{c: Config{
		DB:  db,
		Now: func() time.Time { return time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC) },
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return nil, errors.New("no core in unit test")
		})},
		TemplateText: func(kind string) (string, error) { return defaultResponseTemplate, nil },
	}}
	if _, err := db.Exec(`
CREATE TABLE privilege_entries (id TEXT PRIMARY KEY, set_id TEXT, question_id TEXT, description TEXT, basis TEXT, created_at TIMESTAMPTZ);
CREATE TABLE questions (id TEXT PRIMARY KEY, set_id TEXT, number TEXT, sort_order INT, client_answer_files JSONB NOT NULL DEFAULT '[]'` + extra + `);
CREATE TABLE firm_answers (id TEXT PRIMARY KEY, question_id TEXT, version_number INT, answer_text TEXT, authored_by TEXT, created_at TIMESTAMPTZ)`); err != nil {
		t.Fatal(err)
	}
	return s, db
}

var sampleSet = setRow{ID: "s1", Title: "First Interrogatories", Questions: []questionRow{
	{ID: "q1", Number: "1", ItemType: "interrogatory", ExactText: "State your full name.", ClientAnswer: "Avery Sample"},
	{ID: "q2", Number: "2", ItemType: "interrogatory", ExactText: "List every address.", ClientAnswer: "1 Test Way\nTestville, MO", ObjectionText: "This Interrogatory is overly broad."},
	{ID: "q3", Number: "3 to 5", ItemType: "interrogatory", ExactText: "Describe the events.", ClientAnswer: "They happened."},
}}

var sampleMatter = coreMatter{Name: "Sample v. Placeholder", CaseNumber: "2026-0001", Court: "Testcounty"}

// editDocument rewrites word/document.xml in a DOCX, as an editor save does.
func editDocument(t *testing.T, docx []byte, edit func(string) string) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(docx), int64(len(docx)))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		if f.Name == "word/document.xml" {
			b = []byte(edit(string(b)))
		}
		w, _ := zw.Create(f.Name)
		_, _ = w.Write(b)
	}
	_ = zw.Close()
	return buf.Bytes()
}

// The export bookmarks every answer by number; an edit made the way an editor saves it
// (new runs, a paragraph split, the bookmark's end moved to the next paragraph, tracked
// deletions) reads back as the new answer, and the other answers read as exported.
func TestResponseReadBackRoundTrip(t *testing.T) {
	s, _ := responseTestServer(t, "")
	body, err := s.buildResponseDOCX(context.Background(), "", sampleSet, sampleMatter, "Petitioner", false, false)
	if err != nil {
		t.Fatal(err)
	}
	text := docxPlainText(body)
	if strings.Contains(text, markOpen) || strings.Contains(text, answerBookmarkPrefix) {
		t.Fatalf("marker text reached the document:\n%s", text)
	}
	for _, want := range []string{"Avery Sample", "This Interrogatory is overly broad.", "Subject to and without waiving the foregoing objection, Petitioner states:"} {
		if !strings.Contains(text, want) {
			t.Fatalf("export lacks %q:\n%s", want, text)
		}
	}
	read, err := readDOCX(body)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"1": "Avery Sample", "2": "1 Test Way\nTestville, MO", "3 to 5": "They happened."}
	for num, ans := range want {
		if got := read.Bookmarks[answerBookmark(num)]; normalAnswer(got) != ans {
			t.Errorf("answer %s reads %q, want %q", num, got, ans)
		}
	}
	if answerBookmark("3 to 5") != "dsc_a_3_20to_205" {
		t.Errorf("bookmark name %q", answerBookmark("3 to 5"))
	}

	// Edit answer 1 the way a word processor writes it.
	edited := editDocument(t, body, func(doc string) string {
		repl := `<w:r><w:t>Avery </w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:t>Q. Sample</w:t></w:r><w:del><w:r><w:delText>old</w:delText></w:r></w:del></w:p>` +
			`<w:p><w:r><w:t xml:space="preserve">also known as A. Sample</w:t></w:r>`
		re := regexp.MustCompile(`<w:r><w:rPr><w:rFonts[^>]*/><w:sz w:val="24"/></w:rPr><w:t xml:space="preserve">Avery Sample</w:t></w:r>`)
		if !re.MatchString(doc) {
			t.Fatalf("answer run not found in:\n%s", doc)
		}
		return re.ReplaceAllString(doc, repl)
	})
	read, err = readDOCX(edited)
	if err != nil {
		t.Fatal(err)
	}
	if got := normalAnswer(read.Bookmarks[answerBookmark("1")]); got != "Avery Q. Sample\nalso known as A. Sample" {
		t.Fatalf("edited answer reads %q", got)
	}
	if got := normalAnswer(read.Bookmarks[answerBookmark("2")]); got != want["2"] {
		t.Fatalf("an untouched answer changed: %q", got)
	}

	// A deleted bookmark leaves the answer unreadable, never guessed.
	gone := editDocument(t, body, func(doc string) string {
		return regexp.MustCompile(`<w:bookmarkStart w:id="\d+" w:name="dsc_a_2"/>`).ReplaceAllString(doc, "")
	})
	read, _ = readDOCX(gone)
	if _, ok := read.Bookmarks[answerBookmark("2")]; ok {
		t.Fatal("a removed bookmark still read")
	}
	// An unclosed bookmark (missing bookmarkEnd) is also left out instead of swallowing
	// the rest of the document.
	unclosed := editDocument(t, body, func(doc string) string {
		m := regexp.MustCompile(`<w:bookmarkStart w:id="(\d+)" w:name="dsc_a_2"/>`).FindStringSubmatch(doc)
		if m == nil {
			t.Fatal("dsc_a_2 bookmarkStart not found")
		}
		return strings.Replace(doc, `<w:bookmarkEnd w:id="`+m[1]+`"/>`, "", 1)
	})
	read, err = readDOCX(unclosed)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := read.Bookmarks[answerBookmark("2")]; ok {
		t.Fatalf("an unclosed bookmark still read: %q", got)
	}
	if _, err := readDOCX([]byte("not a docx")); err == nil {
		t.Fatal("a non-DOCX read")
	}
}

// The firm answer wins over the client's, and a request with no answer says so.
func TestResponseItemsFirmAnswerFirst(t *testing.T) {
	s, db := responseTestServer(t, "")
	if _, err := db.Exec(`INSERT INTO firm_answers VALUES ('f1','q1',1,'Firm says Avery Sample.','u1',now());
INSERT INTO questions (id, set_id, number, sort_order) VALUES ('q9','s1','9',9)`); err != nil {
		t.Fatal(err)
	}
	set := sampleSet
	set.Questions = append(append([]questionRow(nil), sampleSet.Questions...), questionRow{ID: "q9", Number: "9", ExactText: "Anything else?"})
	items, err := s.responseItems(context.Background(), set, "", "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if items[0].Answer != "Firm says Avery Sample." || items[0].Source != "firm" {
		t.Errorf("item 1 %+v", items[0])
	}
	if items[1].Source != "client" || !strings.Contains(items[1].SubjectTo, "the responding party") {
		t.Errorf("item 2 %+v", items[1])
	}
	if items[3].Answer != noAnswerText || items[3].Source != "none" {
		t.Errorf("item 9 %+v", items[3])
	}

	// An explicitly emptied firm answer does not resurrect the client's answer.
	if _, err := db.Exec(`INSERT INTO firm_answers VALUES ('f2','q1',2,'','u1',now())`); err != nil {
		t.Fatal(err)
	}
	items, err = s.responseItems(context.Background(), set, "", "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if items[0].Answer != "" || items[0].Source != "firm" {
		t.Errorf("emptied firm answer resurrected client text: %+v", items[0])
	}
}

// The export honors no_objections and Not applicable reasons: no objection text when
// answered without objections, and "Not applicable:" with the client's reason.
func TestResponseHonorsNoObjectionsAndNotApplicable(t *testing.T) {
	s, _ := responseTestServer(t, "")
	set := sampleSet
	set.Questions = append([]questionRow(nil), sampleSet.Questions...)
	set.Questions[2].ClientAnswer = ""
	set.Questions[2].NotApplicableReason = "Nothing happened then."
	body, err := s.buildResponseDOCX(context.Background(), "", set, sampleMatter, "Petitioner", false, true)
	if err != nil {
		t.Fatal(err)
	}
	text := docxPlainText(body)
	if strings.Contains(text, "overly broad") || strings.Contains(text, "Subject to and without waiving") {
		t.Fatalf("objection text on a set answered without objections:\n%s", text)
	}
	if !strings.Contains(text, "Not applicable: Nothing happened then.") {
		t.Fatalf("no Not applicable line:\n%s", text)
	}

	// With objections enabled and no Not applicable reason, the objection text prints.
	body, err = s.buildResponseDOCX(context.Background(), "", sampleSet, sampleMatter, "Petitioner", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if text := docxPlainText(body); !strings.Contains(text, "overly broad") || strings.Contains(text, "Not applicable") {
		t.Fatalf("export missing expected objection text:\n%s", text)
	}
}

// Supplemental answers are bookmarked too, so their edits can come back, while generated
// file lists sit outside the bookmark so read-back never duplicates them into firm_text.
func TestSupplementalExportBookmarks(t *testing.T) {
	lines := []string{"QUESTION 1:", "State your name.", "SUPPLEMENTAL ANSWER:", markAnswer("1", "New name\nsince May"), ""}
	read, err := readDOCX(buildMarkedDOCX(lines))
	if err != nil {
		t.Fatal(err)
	}
	if got := read.Bookmarks[answerBookmark("1")]; got != "New name\nsince May" {
		t.Fatalf("supplement reads %q", got)
	}
	if !strings.Contains(read.Text(), "SUPPLEMENTAL ANSWER:\nNew name\nsince May") {
		t.Fatalf("text %q", read.Text())
	}

	s, db := responseTestServer(t, "")
	if _, err := db.Exec(`
CREATE TABLE supplements (id TEXT PRIMARY KEY, set_id TEXT, question_id TEXT, answer_text TEXT, answer_files JSONB NOT NULL DEFAULT '[]', created_by TEXT, created_at TIMESTAMPTZ, firm_text TEXT, firm_notes TEXT NOT NULL DEFAULT '', reviewed_at TIMESTAMPTZ, reviewed_by TEXT);
INSERT INTO questions (id, set_id, number, sort_order) VALUES ('q1','s1','1',1);
INSERT INTO supplements (id, set_id, question_id, answer_text, answer_files, created_by, created_at, reviewed_at)
VALUES ('sup1','s1','q1','Updated name.','[{"file_id":"f1","name":"id-card.pdf"}]','u1',now(),now())`); err != nil {
		t.Fatal(err)
	}
	body, err := s.buildResponseDOCX(context.Background(), "", sampleSet, sampleMatter, "Petitioner", true, false)
	if err != nil {
		t.Fatal(err)
	}
	text := docxPlainText(body)
	if !strings.Contains(text, "Updated name.") || !strings.Contains(text, "id-card.pdf") {
		t.Fatalf("supplemental export missing answer or file list:\n%s", text)
	}
	read, err = readDOCX(body)
	if err != nil {
		t.Fatal(err)
	}
	if got := normalAnswer(read.Bookmarks[answerBookmark("1")]); got != "Updated name." {
		t.Fatalf("supplement bookmark should hold only editable answer text, got %q", got)
	}

	// Upload-only supplements still get an editable empty bookmark while keeping the
	// generated file list outside it.
	if _, err := db.Exec(`
INSERT INTO questions (id, set_id, number, sort_order) VALUES ('q2','s1','2',2);
INSERT INTO supplements (id, set_id, question_id, answer_text, answer_files, created_by, created_at, reviewed_at)
VALUES ('sup2','s1','q2','','[{"file_id":"f2","name":"statement.pdf"}]','u1',now(),now())`); err != nil {
		t.Fatal(err)
	}
	body, err = s.buildResponseDOCX(context.Background(), "", sampleSet, sampleMatter, "Petitioner", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if text := docxPlainText(body); !strings.Contains(text, "statement.pdf") {
		t.Fatalf("upload-only supplemental export missing file list:\n%s", text)
	}
	read, err = readDOCX(body)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := read.Bookmarks[answerBookmark("2")]
	if !ok || normalAnswer(got) != "" {
		t.Fatalf("upload-only supplement bookmark = (%q, %v), want empty tracked bookmark", got, ok)
	}

	// An explicitly emptied firm override (firm_text = '') must not fall back to the
	// client's original supplement text on the next export.
	if _, err := db.Exec(`UPDATE supplements SET firm_text = '' WHERE id = 'sup1'`); err != nil {
		t.Fatal(err)
	}
	body, err = s.buildResponseDOCX(context.Background(), "", sampleSet, sampleMatter, "Petitioner", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if text := docxPlainText(body); strings.Contains(text, "Updated name.") {
		t.Fatalf("explicitly emptied supplemental firm_text resurrected client text:\n%s", text)
	}
}
