package discovery

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu-discovery/internal/modkit"
)

// testDOCX is a firm template made of raw paragraphs, with a header part, as a word
// processor saves it (synthetic fixture firm).
func testDOCX(t *testing.T, header string, paragraphs ...string) []byte {
	t.Helper()
	base := packDocument(strings.Join(paragraphs, ""))
	zr, err := zip.NewReader(bytes.NewReader(base), int64(len(base)))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		if err := zw.Copy(f); err != nil {
			t.Fatal(err)
		}
	}
	if header != "" {
		w, _ := zw.Create("word/header1.xml")
		_, _ = io.WriteString(w, `<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`+header+`</w:hdr>`)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// run is a run with bold formatting, the way a firm's template keeps its look.
func run(text string) string {
	return `<w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve">` + xmlEscape(text) + `</w:t></w:r>`
}

func para(runs ...string) string {
	return `<w:p><w:pPr><w:pStyle w:val="Body"/></w:pPr>` + strings.Join(runs, "") + `</w:p>`
}

func partText(t *testing.T, docx []byte, name string) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(docx), int64(len(docx)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		if f.Name == name {
			b, err := readZipFile(f)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
	}
	t.Fatalf("no part %s", name)
	return ""
}

func TestFillDOCXMergeFields(t *testing.T) {
	tmpl := testDOCX(t, para(run("Case {{case_number}}")),
		para(run("{{firm_name}} for {{role}}")),
		// Word split the field across runs.
		para(run("Dear {{salu"), run("tation}}:")),
		// A multi-line value becomes one paragraph per line.
		para(run("{{body}}")),
		para(run("{{caption}}")),
		para(run("Typed by the firm: {{not_a_field}}")),
		para(run("Plain text & no fields")),
	)
	vals := map[string]string{"case_number": "2026-0001", "firm_name": "Example Law LLC", "role": "Petitioner",
		"salutation": "Riley Placeholder", "body": "QUESTION 1:\nState your name.\nAvery Sample", "caption": "SAMPLE v. PLACEHOLDER"}
	out, err := fillDOCX(tmpl, vals, map[string]string{"caption": `<w:tbl><w:tr><w:tc><w:p><w:r><w:t>CAPTION-TABLE</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`},
		[]string{"EXHIBIT 1: PRIVILEGE LOG"})
	if err != nil {
		t.Fatal(err)
	}
	doc := partText(t, out, "word/document.xml")
	text := docxPlainText(out)
	for _, want := range []string{"Example Law LLC for Petitioner", "Dear Riley Placeholder:", "QUESTION 1:\nState your name.\nAvery Sample\n",
		"CAPTION-TABLE", "{{not_a_field}}", "Plain text & no fields", "EXHIBIT 1: PRIVILEGE LOG"} {
		if !strings.Contains(text, want) {
			t.Errorf("filled text missing %q:\n%s", want, text)
		}
	}
	// In-run fills keep the run's formatting; rebuilt paragraphs keep the paragraph style
	// and the first run's formatting.
	if strings.Count(doc, `<w:pStyle w:val="Body"/>`) != 7 || !strings.Contains(doc, "<w:tbl>") {
		t.Errorf("styles or the caption block lost:\n%s", doc)
	}
	if strings.Contains(doc, "{{body}}") || strings.Contains(doc, "{{caption}}") || strings.Contains(doc, "{{salu") {
		t.Errorf("a field Discovery fills is still in the document:\n%s", doc)
	}
	if h := partText(t, out, "word/header1.xml"); !strings.Contains(h, "Case 2026-0001") {
		t.Errorf("header not filled: %s", h)
	}

	// Self-closing attributed empty paragraphs must not swallow a following merge field.
	selfClosing := testDOCX(t, "", `<w:p w:rsidR="00112233"/>`, para(run("{{body}}")))
	scOut, err := fillDOCX(selfClosing, map[string]string{"body": "Filled body text."}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := docxPlainText(scOut); !strings.Contains(got, "Filled body text.") || strings.Contains(got, "{{body}}") {
		t.Errorf("self-closing paragraph blocked merge field fill:\n%s", got)
	}
	if !strings.Contains(doc, "&amp; no fields") {
		t.Error("text was not escaped")
	}
	// The exhibit goes before the section properties.
	if strings.Index(doc, "EXHIBIT 1") > strings.LastIndex(doc, "<w:sectPr") {
		t.Error("extra paragraphs after the section properties")
	}
}

func TestDOCXFieldsAndRefusals(t *testing.T) {
	tmpl := testDOCX(t, para(run("{{firm_block}}")), para(run("{{caption}}")), para(run("To {{reci"), run("pient}} and {{made_up}}")))
	got, err := docxFields(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"caption", "firm_block", "made_up", "recipient"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("fields %v, want %v", got, want)
	}
	letter, _ := slotFor("letter")
	if u := unknownFields(letter, got); !reflect.DeepEqual(u, []string{"made_up"}) {
		t.Fatalf("unknown %v", u)
	}
	for _, bad := range [][]byte{[]byte("not a zip"), []byte("PK\x03\x04broken"), func() []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		w, _ := zw.Create("notes.txt")
		_, _ = io.WriteString(w, "hello")
		_ = zw.Close()
		return buf.Bytes()
	}()} {
		if _, err := docxFields(bad); err != errUnreadableDOCX {
			t.Errorf("%q: err %v, want the DOCX refusal", bad[:min(len(bad), 8)], err)
		}
	}
}

func TestTextTemplateRenders(t *testing.T) {
	tb := templateBody{Text: "{{caption}}\n{{role}}: {{body}}\n{{unknown}}"}
	out, text, err := tb.render(map[string]string{"caption": "CAPTION", "role": "Petitioner", "body": "Body with {{role}} inside"}, nil, []string{"EXTRA"})
	if err != nil {
		t.Fatal(err)
	}
	// The body goes in last, so text inside it is never read as a field.
	if text != "CAPTION\nPetitioner: Body with {{role}} inside\n{{unknown}}" {
		t.Fatalf("text %q", text)
	}
	if got := docxPlainText(out); !strings.Contains(got, "EXTRA") {
		t.Fatalf("docx %q", got)
	}
}

func TestFirmBlockFields(t *testing.T) {
	fb := firmBlock{Name: "Example Law LLC", Address: "100 Main St\nTestville, MO 65000", Phone: "+15550100100", Email: "office@example.test", Readable: true,
		Attorneys: []firmAttorney{{Name: "Jordan Testwell", BarNumber: "12345"}, {Name: "Pat Example"}}}
	if !fb.Done() {
		t.Fatalf("complete firm block reads To do: %v", fb.Missing())
	}
	f := fb.fields()
	if f["firm_block"] != "Example Law LLC\n100 Main St\nTestville, MO 65000\n+15550100100\noffice@example.test" {
		t.Errorf("firm_block %q", f["firm_block"])
	}
	if f["signature_block"] != "Jordan Testwell, Bar No. 12345\nPat Example\n"+f["firm_block"] {
		t.Errorf("signature_block %q", f["signature_block"])
	}
	if f["attorney_name"] != "Jordan Testwell" || f["bar_number"] != "12345" || f["firm_name"] != "Example Law LLC" {
		t.Errorf("single fields %v", f)
	}
	missing := firmBlock{Readable: true, Name: "Example Law LLC", Attorneys: []firmAttorney{{Name: "Pat Example"}}}.Missing()
	if !reflect.DeepEqual(missing, []string{"the address", "the phone", "the email", "an attorney with a bar number"}) {
		t.Errorf("missing %v", missing)
	}
	if m := (firmBlock{Reason: profileUnreadable}).Missing(); m[zero] != "the firm profile" {
		t.Errorf("unreadable profile missing %v", m)
	}
	// Every slot lists the fields it can fill, and every one Discovery fills is listed.
	for _, slot := range templateSlots {
		names := map[string]bool{}
		for _, mf := range slot.Fields() {
			if names[mf.Name] {
				t.Errorf("%s lists %s twice", slot.Kind, mf.Name)
			}
			names[mf.Name] = true
		}
		for k := range f {
			if !names[k] {
				t.Errorf("%s doesn't list %s", slot.Kind, k)
			}
		}
		if !strings.HasPrefix(slot.Missing(), "Add your ") || !strings.HasSuffix(slot.Missing(), " template on the Setup screen.") {
			t.Errorf("%s missing line %q", slot.Kind, slot.Missing())
		}
	}
	if m, _ := slotFor("motion"); m.Missing() != "Add your motion to compel template on the Setup screen." {
		t.Errorf("motion line %q", m.Missing())
	}
}

func TestBuildCaption(t *testing.T) {
	in := captionInput{Court: "Circuit Court", County: "Testcounty", CaseNumber: "2026-0001", ClientNames: []string{"Avery Sample"},
		OpposingNames: []string{"Riley Placeholder"}, ClientRole: "Petitioner"}
	cs := defaultCaption()
	cs.Heading = "IN THE {{court}} OF {{county}} COUNTY"
	c := buildCaption(cs, in)
	want := []string{"IN THE Circuit Court OF Testcounty COUNTY", "", "AVERY SAMPLE,", "        Petitioner,", "", "v.", "",
		"RILEY PLACEHOLDER,", "        Respondent.", "", "Case No. 2026-0001"}
	if !reflect.DeepEqual(c.Lines(), want) {
		t.Fatalf("lines\n%q\nwant\n%q", c.Lines(), want)
	}
	if x := c.XML(); !strings.Contains(x, "<w:tbl>") || !strings.Contains(x, "Case No. 2026-0001") || !strings.Contains(x, `<w:jc w:val="center"/>`) {
		t.Errorf("box caption markup: %s", x)
	}
	// A respondent client goes below; names as entered; the centered layout has no table.
	in.ClientRole = "Defendant"
	cs = captionSettings{Layout: captionCentered, CaseLabel: "Cause No.", UpperNames: false}
	c = buildCaption(cs, in)
	if c.Top[zero] != "Riley Placeholder" || c.TopRole != "Plaintiff" || c.Bottom[zero] != "Avery Sample" || c.BottomRole != "Defendant" ||
		c.CaseLine != "Cause No. 2026-0001" || c.Heading[zero] != "Circuit Court" {
		t.Fatalf("defendant caption %+v", c)
	}
	if strings.Contains(c.XML(), "<w:tbl>") || c.IsBox() {
		t.Error("centered caption drew a table")
	}
	// Missing data reads as a blank the attorney fills, never a guess.
	c = buildCaption(defaultCaption(), captionInput{})
	text := c.Text()
	for _, w := range []string{blankClientName, blankOpposingName, blankRole, blankOpposing, "[Case number: add it to the matter]"} {
		if !strings.Contains(text, w) && !strings.Contains(text, strings.ToUpper(w)) {
			t.Errorf("empty caption missing %q:\n%s", w, text)
		}
	}
}

func TestObjectionKeyAndPreview(t *testing.T) {
	if k := objectionKey(" Assumes facts (not in evidence) "); k != "assumes_facts_not_in_evidence" {
		t.Errorf("key %q", k)
	}
	if p := objectionPreview("{{party}} objects. This {{request_noun}} is vague."); p != "Petitioner objects. This Interrogatory is vague." {
		t.Errorf("preview %q", p)
	}
}

func TestJoinAndCountWords(t *testing.T) {
	if joinWords([]string{"a"}) != "a" || joinWords([]string{"a", "b"}) != "a and b" || joinWords([]string{"a", "b", "c"}) != "a, b and c" {
		t.Error("joinWords")
	}
	if countWords(1, "attorney", "attorneys") != "1 attorney" || countWords(3, "attorney", "attorneys") != "3 attorneys" {
		t.Error("countWords")
	}
}

// Supplemental exports falling back to a firm responses DOCX without {{heading}} prepend
// a supplemental header so the document is never mislabeled as the original response.
func TestSupplementalDOCXFallbackHeading(t *testing.T) {
	db := openEventDB(t)
	suf := modkit.RandomHex()[:8]
	userID := "u-" + suf
	matterID := "m-" + suf
	fileID := "f-" + suf
	setID := "s-" + suf
	qID := "q-" + suf
	supID := "sp-" + suf
	now := time.Date(2026, time.December, 19, 12, 0, 0, 0, time.UTC)

	if _, err := db.Exec(`INSERT INTO core.users (id) VALUES ($1)`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO core.matters (id) VALUES ($1)`, matterID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO core.files (id) VALUES ($1)`, fileID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sets (id, matter_id, source_file_id, direction, set_type, status, title, created_by, created_at, updated_at)
VALUES ($1,$2,$3,'requests_received','interrogatories','served','First Interrogatories',$4,$5,$5)`, setID, matterID, fileID, userID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO questions (id, set_id, number, sort_order, item_type, exact_text, created_at, updated_at)
VALUES ($1,$2,'1',1,'interrogatory','State every witness.',$3,$3)`, qID, setID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO supplements (id, set_id, question_id, answer_text, created_by, created_at)
VALUES ($1,$2,$3,'Additional witness: Pat Example.',$4,$5)`, supID, setID, qID, userID, now); err != nil {
		t.Fatal(err)
	}

	set := setRow{
		ID:       setID,
		MatterID: matterID,
		Title:    "First Interrogatories",
		SetType:  "interrogatories",
		Questions: []questionRow{{
			ID:        qID,
			Number:    "1",
			ExactText: "State every witness.",
		}},
	}
	m := coreMatter{ID: matterID, Name: "Sample v. Placeholder", CaseNumber: "2026-0001", Court: "Circuit Court"}

	build := func(t *testing.T, fn func(kind string) (string, error)) string {
		t.Helper()
		s := &Server{c: Config{
			DB:           db,
			Now:          func() time.Time { return now },
			TemplateText: fn,
		}}
		out, err := s.buildResponseDOCX(context.Background(), "", set, m, "Petitioner", true, false)
		if err != nil {
			t.Fatal(err)
		}
		return docxPlainText(out)
	}

	// 1. Responses DOCX with a literal heading (no {{heading}}): supplemental safeguard fires.
	respNoHeading := testDOCX(t, "",
		para(run("{{caption}}")),
		para(run("Answers and Responses")),
		para(run("{{body}}")),
	)
	got := build(t, func(kind string) (string, error) {
		if kind == "response" {
			return string(respNoHeading), nil
		}
		return "", nil
	})
	if !strings.Contains(got, "SUPPLEMENTAL ANSWERS AND RESPONSES") || !strings.Contains(got, "Additional witness: Pat Example.") {
		t.Fatalf("DOCX fallback without {{heading}} not marked supplemental:\n%s", got)
	}

	// 2. Responses DOCX with {{heading}} split across runs: uses the heading field without duplicating.
	respWithHeading := testDOCX(t, "",
		para(run("{{caption}}")),
		para(run("{{head"), run("ing}}")),
		para(run("{{body}}")),
	)
	got = build(t, func(kind string) (string, error) {
		if kind == "response" {
			return string(respWithHeading), nil
		}
		return "", nil
	})
	if !strings.Contains(got, "Supplemental Answers and Responses") || strings.Contains(got, "SUPPLEMENTAL ANSWERS AND RESPONSES") {
		t.Fatalf("DOCX fallback with {{heading}} should fill heading once:\n%s", got)
	}

	// 3. Dedicated supplemental DOCX with its own title: no extra banner prepended.
	supDOCX := testDOCX(t, "",
		para(run("{{caption}}")),
		para(run("FIRM SUPPLEMENTAL RESPONSES")),
		para(run("{{body}}")),
	)
	got = build(t, func(kind string) (string, error) {
		if kind == "supplemental" {
			return string(supDOCX), nil
		}
		return "", nil
	})
	if !strings.Contains(got, "FIRM SUPPLEMENTAL RESPONSES") || strings.Contains(got, "SUPPLEMENTAL ANSWERS AND RESPONSES") {
		t.Fatalf("dedicated supplemental DOCX:\n%s", got)
	}
}

// buildServedPrivilegeLog uses an uploaded privilege_log DOCX template when present,
// and falls back to plain privilege-log.txt when no template is loaded.
func TestBuildServedPrivilegeLogTemplateAndFallback(t *testing.T) {
	db := openEventDB(t)
	suf := modkit.RandomHex()[:8]
	userID := "u-" + suf
	matterID := "m-" + suf
	now := time.Date(2026, time.December, 19, 12, 0, 0, 0, time.UTC)

	if _, err := db.Exec(`INSERT INTO core.users (id) VALUES ($1)`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO core.matters (id) VALUES ($1)`, matterID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO privilege_entries (id, matter_id, description, basis, exhibit_number, created_by, created_at, updated_at)
VALUES ($1,$2,'Notes from counsel call','attorney-client','D',$3,$4,$4)`, "pe-"+suf, matterID, userID, now); err != nil {
		t.Fatal(err)
	}

	m := coreMatter{ID: matterID, Name: "Sample v. Placeholder", CaseNumber: "2026-0001", Court: "Circuit Court"}

	// Without a privilege_log template: falls back to plain privilege-log.txt.
	sPlain := &Server{c: Config{DB: db, Now: func() time.Time { return now }}}
	name, media, data, err := sPlain.buildServedPrivilegeLog(context.Background(), "", m, "First Production")
	if err != nil {
		t.Fatal(err)
	}
	if name != "privilege-log.txt" || media != "text/plain" || !strings.Contains(string(data), "Notes from counsel call") {
		t.Fatalf("plain fallback: %q %q %q", name, media, string(data))
	}

	// With a privilege_log DOCX template: fills and outputs privilege-log.docx.
	privDOCX := testDOCX(t, "",
		para(run("{{caption}}")),
		para(run("FIRM PRIVILEGE LOG: {{title}}")),
		para(run("{{body}}")),
	)
	sTmpl := &Server{c: Config{
		DB:  db,
		Now: func() time.Time { return now },
		TemplateText: func(kind string) (string, error) {
			if kind == "privilege_log" {
				return string(privDOCX), nil
			}
			return "", nil
		},
	}}
	name, media, data, err = sTmpl.buildServedPrivilegeLog(context.Background(), "", m, "First Production")
	if err != nil {
		t.Fatal(err)
	}
	if name != "privilege-log.docx" || media != docxMedia || !isZip(data) {
		t.Fatalf("templated log metadata: %q %q zip=%v", name, media, isZip(data))
	}
	text := docxPlainText(data)
	for _, want := range []string{"FIRM PRIVILEGE LOG: First Production", "Exhibit D: Notes from counsel call Basis: attorney-client."} {
		if !strings.Contains(text, want) {
			t.Errorf("templated privilege log missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "{{") {
		t.Errorf("templated privilege log has unfilled field:\n%s", text)
	}
}
