package acceptance

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// Slice K (setup) test helpers. No template ships with the module, so a test that makes
// a motion, a letter or a firm-templated response loads a synthetic firm template first.

// templateDOCX is a firm template: one paragraph per line, as a word processor saves it.
func templateDOCX(t *testing.T, lines ...string) []byte {
	t.Helper()
	var body strings.Builder
	for _, l := range lines {
		var esc bytes.Buffer
		_ = xml.EscapeText(&esc, []byte(l))
		body.WriteString(`<w:p><w:r><w:t xml:space="preserve">` + esc.String() + `</w:t></w:r></w:p>`)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body.String() + `</w:body></w:document>`,
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(data))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Synthetic firm templates for the fixture firm, Example Law LLC.
func testMotionTemplate(t *testing.T) []byte {
	return templateDOCX(t, "{{caption}}", "{{role}}'s Motion to Compel", "Example Law LLC test motion.", "{{body}}", "_______________", "{{signature_block}}")
}

func testLetterTemplate(t *testing.T) []byte {
	return templateDOCX(t, "{{date}}", "{{via}}", "{{recipient}}", "Re: {{matter}}, {{title}}", "Dear {{salutation}}:", "{{body}}", "{{signature_block}}")
}

// loadTemplate uploads a firm template into a slot as the admin, as the Setup screen does.
func (k *kit) loadTemplate(kind, fileName string, docx []byte) map[string]any {
	k.t.Helper()
	r := k.want(k.do(coretest.Admin, "POST", "/api/setup/templates/"+kind, "", &form{fileName: fileName, data: docx}), http.StatusCreated)
	var out map[string]any
	k.decode(r, &out)
	return out
}

// setupLines is the setup checklist as who sees it, by key.
func (k *kit) setupLines(who string) map[string]map[string]any {
	k.t.Helper()
	r := k.want(k.do(who, "GET", "/api/setup", "", nil), http.StatusOK)
	var out struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(r, &out)
	lines := map[string]map[string]any{}
	for _, l := range out.Data {
		lines[str(l["key"])] = l
	}
	return lines
}

// docxLines is a DOCX's text, one run per line, unescaped. Unlike docxText it skips
// table markup (the caption is a table).
func docxLines(t *testing.T, body string) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader([]byte(body)), int64(len(body)))
	if err != nil {
		t.Fatalf("not a docx: %v", err)
	}
	for _, f := range zr.File {
		if f.Name != "word/document.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(rc)
		_ = rc.Close()
		var out strings.Builder
		for _, m := range textRunRE.FindAllStringSubmatch(buf.String(), -1) {
			out.WriteString(html.UnescapeString(m[1]))
			out.WriteByte('\n')
		}
		return out.String()
	}
	t.Fatal("no document part")
	return ""
}

var textRunRE = regexp.MustCompile(`(?s)<w:t(?:\s[^>]*)?>(.*?)</w:t>`)

func done(line map[string]any) bool {
	d, _ := line["done"].(bool)
	return d
}
