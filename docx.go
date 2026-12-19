package discovery

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"html"
	"regexp"
	"strings"
)

// buildDOCX packs paragraphs into a minimal US Letter OOXML .docx (Times New Roman 12pt).
func buildDOCX(paragraphs []string) []byte {
	var body strings.Builder
	body.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	body.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`)
	body.WriteString(`<w:body>`)
	for _, p := range paragraphs {
		body.WriteString(`<w:p><w:pPr><w:spacing w:after="120" w:line="480" w:lineRule="auto"/></w:pPr>`)
		body.WriteString(`<w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman"/><w:sz w:val="24"/></w:rPr>`)
		body.WriteString(`<w:t xml:space="preserve">`)
		body.WriteString(xmlEscape(p))
		body.WriteString(`</w:t></w:r></w:p>`)
	}
	// US Letter sectPr
	body.WriteString(`<w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440"/></w:sectPr>`)
	body.WriteString(`</w:body></w:document>`)

	contentTypes := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
		`<Default Extension="xml" ContentType="application/xml"/>` +
		`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>` +
		`</Types>`
	rels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
		`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>` +
		`</Relationships>`

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, data string) {
		w, err := zw.Create(name)
		if err != nil {
			return
		}
		_, _ = w.Write([]byte(data))
	}
	add("[Content_Types].xml", contentTypes)
	add("_rels/.rels", rels)
	add("word/document.xml", body.String())
	_ = zw.Close()
	return buf.Bytes()
}

func xmlEscape(s string) string {
	var b strings.Builder
	if err := xml.EscapeText(&b, []byte(s)); err != nil {
		return strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, "&", "&amp;"), "<", "&lt;"), ">", "&gt;")
	}
	return b.String()
}

// docxPlainText extracts w:t text from a minimal docx for tests and assertions.
func docxPlainText(docx []byte) string {
	zr, err := zip.NewReader(bytes.NewReader(docx), int64(len(docx)))
	if err != nil {
		return ""
	}
	for _, f := range zr.File {
		if f.Name != "word/document.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return ""
		}
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(rc)
		_ = rc.Close()
		raw := buf.String()
		var out strings.Builder
		for {
			// A text run is <w:t> or <w:t ...>, never <w:tbl>, <w:tc> or <w:tr>.
			i := textOpenRE.FindStringIndex(raw)
			if i == nil {
				break
			}
			raw = raw[i[zero]:]
			gt := strings.Index(raw, ">")
			if gt < zero {
				break
			}
			raw = raw[gt+one:]
			end := strings.Index(raw, "</w:t>")
			if end < zero {
				break
			}
			out.WriteString(xmlUnescape(raw[:end]))
			out.WriteByte('\n')
			raw = raw[end+len("</w:t>"):]
		}
		return out.String()
	}
	return ""
}

var textOpenRE = regexp.MustCompile(`<w:t[ >]`)

// xmlUnescape reads XML text: the named entities and numeric references (&#39;, &#xA;)
// that xml.EscapeText writes.
func xmlUnescape(s string) string { return html.UnescapeString(s) }
