package discovery

import (
	"archive/zip"
	"bytes"
	"io"
	"regexp"
	"sort"
	"strings"
)

// Filling a firm's DOCX template. A merge field is {{name}} anywhere in the document's
// body, headers or footers. Word often splits typed text across runs, so a field is
// found in a paragraph's whole text, not run by run:
//
//   - A field inside one run is replaced in that run, keeping its formatting.
//   - A paragraph whose whole text is one field with a block (the caption) becomes that
//     block: the caption's table or centered lines.
//   - Otherwise the paragraph is written again from its text with the fields filled,
//     keeping the paragraph's style and its first run's formatting. A value with line
//     breaks becomes one paragraph per line.
//
// A field Discovery doesn't fill is left as typed, so the attorney sees it.

var (
	mergeFieldRE = regexp.MustCompile(`\{\{\s*([a-z][a-z0-9_]*)\s*\}\}`)
	paragraphRE  = regexp.MustCompile(`(?s)<w:p(?:>|\s[^>]*[^/>]>).*?</w:p>`)
	paraOpenRE   = regexp.MustCompile(`^<w:p(?:\s[^>]*)?>`)
	textRunRE    = regexp.MustCompile(`(?s)(<w:t(?:>|\s[^>]*[^/>]>))(.*?)(</w:t>)`)
	pPrRE        = regexp.MustCompile(`(?s)<w:pPr>.*?</w:pPr>`)
	runRE        = regexp.MustCompile(`(?s)<w:r(?:>|\s[^>]*[^/>]>).*?</w:r>`)
	rPrRE        = regexp.MustCompile(`(?s)<w:rPr>.*?</w:rPr>`)
	docxPartRE   = regexp.MustCompile(`^word/(document|header[0-9]*|footer[0-9]*)\.xml$`)
)

// errUnreadableDOCX is an upload that isn't a Word document.
var errUnreadableDOCX = unprocessable("Upload the template as a Word document (.docx).", nil)

// docxParts reads a DOCX's parts by name, refusing anything that isn't one.
func docxParts(b []byte) ([]*zip.File, error) {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, errUnreadableDOCX
	}
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			return zr.File, nil
		}
	}
	return nil, errUnreadableDOCX
}

func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// docxFields lists the merge fields a DOCX template uses, in name order.
func docxFields(b []byte) ([]string, error) {
	files, err := docxParts(b)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, f := range files {
		if !docxPartRE.MatchString(f.Name) {
			continue
		}
		raw, err := readZipFile(f)
		if err != nil {
			return nil, errUnreadableDOCX
		}
		for _, p := range paragraphRE.FindAllString(string(raw), -one) {
			for _, m := range mergeFieldRE.FindAllStringSubmatch(paragraphText(p), -one) {
				seen[m[one]] = true
			}
		}
	}
	out := make([]string, zero, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
}

// paragraphText is a paragraph's text: its runs' text joined.
func paragraphText(p string) string {
	var b strings.Builder
	for _, m := range textRunRE.FindAllStringSubmatch(p, -one) {
		b.WriteString(xmlUnescape(m[one+one]))
	}
	return b.String()
}

// fillDOCX fills a DOCX template's merge fields. blocks are fields drawn as separate
// Word markup when a paragraph holds only that field; extra paragraphs go at the end of
// the body.
func fillDOCX(tmpl []byte, values map[string]string, blocks map[string]string, extra []string) ([]byte, error) {
	files, err := docxParts(tmpl)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		if !docxPartRE.MatchString(f.Name) {
			if err := zw.Copy(f); err != nil {
				return nil, err
			}
			continue
		}
		raw, err := readZipFile(f)
		if err != nil {
			return nil, errUnreadableDOCX
		}
		xml := fillParts(string(raw), values, blocks)
		if f.Name == "word/document.xml" && len(extra) > zero {
			xml = appendParagraphs(xml, extra)
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Deflate, Modified: f.Modified})
		if err != nil {
			return nil, err
		}
		if _, err := io.WriteString(w, xml); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// fillParts fills every paragraph of one part.
func fillParts(xml string, values, blocks map[string]string) string {
	return paragraphRE.ReplaceAllStringFunc(xml, func(p string) string {
		// A paragraph inside a text box closes before its outer paragraph does; leave
		// that markup as it is rather than cut it.
		if strings.Contains(p[one:], "<w:p>") || strings.Contains(p[one:], "<w:p ") {
			return p
		}
		return fillParagraph(p, values, blocks)
	})
}

// fillValue replaces the fields Discovery fills in s and reports whether any value has
// a line break.
func fillValue(s string, values map[string]string) (string, bool) {
	multi := false
	out := mergeFieldRE.ReplaceAllStringFunc(s, func(m string) string {
		name := mergeFieldRE.FindStringSubmatch(m)[one]
		v, ok := values[name]
		if !ok {
			return m
		}
		if strings.Contains(v, "\n") {
			multi = true
		}
		return v
	})
	return out, multi
}

// knownFields reports whether s has a field Discovery fills.
func knownFields(s string, values, blocks map[string]string) bool {
	for _, m := range mergeFieldRE.FindAllStringSubmatch(s, -one) {
		if _, ok := values[m[one]]; ok {
			return true
		}
		if _, ok := blocks[m[one]]; ok {
			return true
		}
	}
	return false
}

func fillParagraph(p string, values, blocks map[string]string) string {
	full := paragraphText(p)
	if !strings.Contains(full, "{{") || !knownFields(full, values, blocks) {
		return p
	}
	if m := mergeFieldRE.FindStringSubmatch(strings.TrimSpace(full)); m != nil && m[zero] == strings.TrimSpace(full) {
		if b, ok := blocks[m[one]]; ok {
			return b
		}
	}
	// Fields inside single runs, with no line breaks: fill in place.
	multi := false
	inRun := textRunRE.ReplaceAllStringFunc(p, func(run string) string {
		m := textRunRE.FindStringSubmatch(run)
		text, more := fillValue(xmlUnescape(m[one+one]), values)
		multi = multi || more
		return m[one] + xmlEscape(text) + m[one+one+one]
	})
	if !multi && !knownFields(paragraphText(inRun), values, nil) {
		return inRun
	}
	filled, _ := fillValue(full, values)
	return rebuildParagraph(p, strings.Split(filled, "\n"))
}

// rebuildParagraph writes lines as paragraphs with p's paragraph style and its first
// run's formatting.
func rebuildParagraph(p string, lines []string) string {
	open := paraOpenRE.FindString(p)
	if open == "" {
		open = "<w:p>"
	}
	ppr := pPrRE.FindString(p)
	rpr := ""
	if r := runRE.FindString(p); r != "" {
		rpr = rPrRE.FindString(r)
	}
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(open + ppr + "<w:r>" + rpr + `<w:t xml:space="preserve">` + xmlEscape(line) + "</w:t></w:r></w:p>")
	}
	return b.String()
}

// appendParagraphs adds plain paragraphs at the end of a document body, before its
// section properties.
func appendParagraphs(xml string, lines []string) string {
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(docxPara(line, ""))
	}
	at := strings.LastIndex(xml, "<w:sectPr")
	if end := strings.LastIndex(xml, "</w:body>"); at < zero || (end >= zero && at > end) {
		at = end
	}
	if at < zero {
		return xml
	}
	return xml[:at] + b.String() + xml[at:]
}

// Word markup for the documents Discovery lays out (the plain response layout and the caption).

// docxRun is one run of text in Times New Roman 12 point.
func docxRun(text string, bold bool) string {
	b := ""
	if bold {
		b = "<w:b/>"
	}
	return `<w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman"/>` + b + `<w:sz w:val="24"/></w:rPr><w:t xml:space="preserve">` + xmlEscape(text) + `</w:t></w:r>`
}

// docxPara is one paragraph; align is "", "center" or "right".
func docxPara(text, align string) string {
	return docxParaRun(docxRun(text, false), align)
}

func docxParaRun(run, align string) string {
	jc := ""
	if align != "" {
		jc = `<w:jc w:val="` + align + `"/>`
	}
	return `<w:p><w:pPr><w:spacing w:after="0"/>` + jc + `</w:pPr>` + run + `</w:p>`
}

// packDocument packs body markup into a US Letter .docx.
func packDocument(body string) []byte {
	doc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body +
		`<w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440"/></w:sectPr>` +
		`</w:body></w:document>`
	// buildDOCX packs the same three parts; reuse its packaging with one paragraph and
	// swap the document part in.
	shell := buildDOCX(nil)
	files, err := docxParts(shell)
	if err != nil {
		return nil
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		if f.Name == "word/document.xml" {
			w, err := zw.Create(f.Name)
			if err != nil {
				return nil
			}
			_, _ = io.WriteString(w, doc)
			continue
		}
		if err := zw.Copy(f); err != nil {
			return nil
		}
	}
	if err := zw.Close(); err != nil {
		return nil
	}
	return buf.Bytes()
}
