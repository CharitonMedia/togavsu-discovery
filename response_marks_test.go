package discovery

import (
	"strings"
	"testing"
)

// Answer bookmarks survive every layout the response can come out in: slice K's plain
// layout, a firm DOCX template filled by slice K and a text template, so slice G reads
// each answer back by its request number. The tokens never reach the document text.
func TestAnswerBookmarksInEveryLayout(t *testing.T) {
	body := []string{"QUESTION 1:", "State your full name.", markAnswer("1", "Avery Sample"), "",
		"QUESTION 3 to 5:", "Describe the events.", markAnswer("3 to 5", "They happened.\nThen more happened."), ""}
	vals := map[string]string{"role": "Petitioner", "heading": "Answers and Responses", "title": "First Interrogatories",
		"signature": "Attorney for Petitioner", "body": strings.Join(body, "\n")}
	c := caption{Layout: "centered", Heading: []string{"IN THE CIRCUIT COURT OF TESTCOUNTY"}, Top: []string{"AVERY SAMPLE"},
		TopRole: "Petitioner", Bottom: []string{"RILEY PLACEHOLDER"}, BottomRole: "Respondent", CaseLine: "Case No. 2026-0001"}

	plain, err := markDOCXBookmarks(plainResponseDOCX(c, vals, plainLines(body), nil))
	if err != nil {
		t.Fatal(err)
	}
	tmpl := testDOCX(t, "", `<w:p><w:r><w:t>Example Law LLC test responses</w:t></w:r></w:p>`,
		`<w:p><w:bookmarkStart w:id="7" w:name="_GoBack"/><w:bookmarkEnd w:id="7"/><w:r><w:t>{{body}}</w:t></w:r></w:p>`)
	filled, err := fillDOCX(tmpl, vals, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	firm, err := markDOCXBookmarks(filled)
	if err != nil {
		t.Fatal(err)
	}
	text, _, err := templateBody{Kind: "response", Text: "{{role}}'s {{heading}}\n\n{{body}}\n\n{{signature}}"}.render(vals, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	textDoc, err := markDOCXBookmarks(text)
	if err != nil {
		t.Fatal(err)
	}

	for name, doc := range map[string][]byte{"plain layout": plain, "firm DOCX": firm, "text template": textDoc} {
		read, err := readDOCX(doc)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := read.Bookmarks[answerBookmark("1")]; got != "Avery Sample" {
			t.Errorf("%s: answer 1 reads %q", name, got)
		}
		if got := read.Bookmarks[answerBookmark("3 to 5")]; got != "They happened.\nThen more happened." {
			t.Errorf("%s: answer 3 to 5 reads %q", name, got)
		}
		if strings.ContainsAny(read.Text(), markOpen+markClose) {
			t.Errorf("%s: a token reached the text:\n%s", name, read.Text())
		}
	}
	// Answer bookmarks take ids above any the firm's template already uses.
	if strings.Contains(docxDocument(t, firm), `w:id="7" w:name="dsc_a_`) {
		t.Error("an answer bookmark reused the template's bookmark id")
	}
}

// docxDocument is a DOCX's word/document.xml.
func docxDocument(t *testing.T, docx []byte) string {
	t.Helper()
	files, err := docxParts(docx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Name == "word/document.xml" {
			b, err := readZipFile(f)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
	}
	t.Fatal("no document part")
	return ""
}
