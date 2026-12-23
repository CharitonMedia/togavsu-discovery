package discovery

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"io"
	"strconv"
	"strings"
)

// The response DOCX marks each answer with a DOCX bookmark named for its request number,
// so the answers can be found again after someone edits the working copy in the editor.
// Bookmarks survive typing, reformatting and moving paragraphs; an answer whose bookmark
// was deleted is listed on the response page as "couldn't read back".

// Marker runes. The export text carries a start and an end token around each answer;
// buildMarkedDOCX turns them into bookmarks and drops them from the text.
const (
	markOpen  = "\uE000"
	markClose = "\uE001"
	markStart = "S"
	markEnd   = "E"
)

// answerBookmarkPrefix starts every answer bookmark: dsc_a_<number>.
const answerBookmarkPrefix = "dsc_a_"

// bookmarkNameMax is the longest bookmark name a DOCX allows.
var bookmarkNameMax = (one << 5) + (one << 3) // 40

// answerBookmark is the bookmark name of the answer to a request number. Letters and
// digits stay; anything else is written as _ and its hex code, so 3 to 5 is
// dsc_a_3_20to_205. A name too long for a DOCX uses a hash of the number.
func answerBookmark(number string) string {
	var b strings.Builder
	b.WriteString(answerBookmarkPrefix)
	for _, c := range []byte(strings.TrimSpace(number)) {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
			b.WriteByte(c)
		default:
			b.WriteByte('_')
			b.WriteString(hex.EncodeToString([]byte{c}))
		}
	}
	if b.Len() <= bookmarkNameMax {
		return b.String()
	}
	sum := sha256.Sum256([]byte(number))
	return answerBookmarkPrefix + "h" + hex.EncodeToString(sum[:])[:bookmarkNameMax-len(answerBookmarkPrefix)-one]
}

// markAnswer wraps an answer's text in its start and end tokens.
func markAnswer(number, text string) string {
	name := answerBookmark(number)
	return markOpen + markStart + name + markClose + text + markOpen + markEnd + name + markClose
}

// splitMarks takes the tokens out of one paragraph: the bookmarks that start in it and
// those that end in it, in order, and the text without them.
func splitMarks(p string) (text string, starts, ends []string) {
	var b strings.Builder
	for {
		i := strings.Index(p, markOpen)
		if i < zero {
			b.WriteString(p)
			break
		}
		b.WriteString(p[:i])
		rest := p[i+len(markOpen):]
		j := strings.Index(rest, markClose)
		if j < zero || j < len(markStart) {
			b.WriteString(rest)
			break
		}
		kind, name := rest[:len(markStart)], rest[len(markStart):j]
		if kind == markStart {
			starts = append(starts, name)
		} else {
			ends = append(ends, name)
		}
		p = rest[j+len(markClose):]
	}
	return b.String(), starts, ends
}

// buildMarkedDOCX is buildDOCX with answer bookmarks: a paragraph whose text carries a
// start token opens its bookmark, and one with an end token closes it. The tokens never
// reach the document text.
func buildMarkedDOCX(paragraphs []string) []byte {
	ids := map[string]int{}
	next := one
	var openMarks []string
	var body strings.Builder
	body.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	body.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`)
	body.WriteString(`<w:body>`)
	for _, raw := range paragraphs {
		p, starts, ends := splitMarks(raw)
		if p == "" && len(starts)+len(ends) > zero && (len(starts) == zero || len(ends) == zero) {
			// A line with only opening tokens waits for the next paragraph; one with only
			// closing tokens closes at once. A line that both starts and ends a bookmark
			// emits an empty bookmarked paragraph so upload-only answers stay editable.
			openMarks = append(openMarks, starts...)
			for _, name := range ends {
				body.WriteString(`<w:bookmarkEnd w:id="` + strconv.Itoa(ids[name]) + `"/>`)
			}
			continue
		}
		body.WriteString(`<w:p><w:pPr><w:spacing w:after="120" w:line="480" w:lineRule="auto"/></w:pPr>`)
		for _, name := range append(openMarks, starts...) {
			if _, ok := ids[name]; !ok {
				ids[name] = next
				next++
			}
			body.WriteString(`<w:bookmarkStart w:id="` + strconv.Itoa(ids[name]) + `" w:name="` + xmlEscape(name) + `"/>`)
		}
		openMarks = nil
		body.WriteString(`<w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman"/><w:sz w:val="24"/></w:rPr>`)
		body.WriteString(`<w:t xml:space="preserve">`)
		body.WriteString(xmlEscape(p))
		body.WriteString(`</w:t></w:r>`)
		for _, name := range ends {
			if id, ok := ids[name]; ok {
				body.WriteString(`<w:bookmarkEnd w:id="` + strconv.Itoa(id) + `"/>`)
			}
		}
		body.WriteString(`</w:p>`)
	}
	body.WriteString(`<w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440"/></w:sectPr>`)
	body.WriteString(`</w:body></w:document>`)
	return packDocument(body.String())
}

// packDocument zips a whole document.xml into a .docx with the parts a DOCX needs.
func packDocument(document string) []byte {
	plain := buildDOCX(nil)
	zr, err := zip.NewReader(bytes.NewReader(plain), int64(len(plain)))
	if err != nil {
		return plain
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		w, err := zw.Create(f.Name)
		if err != nil {
			return plain
		}
		if f.Name == "word/document.xml" {
			_, _ = io.WriteString(w, document)
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return plain
		}
		_, _ = io.Copy(w, rc)
		_ = rc.Close()
	}
	if err := zw.Close(); err != nil {
		return plain
	}
	return buf.Bytes()
}

// docxRead is what readDOCX found: the text of every paragraph, and the text inside
// each bookmark by name.
type docxRead struct {
	Paragraphs []string
	Bookmarks  map[string]string
}

// Text is the document as plain text, one paragraph a line.
func (d docxRead) Text() string { return strings.Join(d.Paragraphs, "\n") }

var errUnreadableDOCX = errors.New("the file is not a DOCX Discovery can read")

const wordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"

// readDOCX reads word/document.xml: paragraph text (runs, tabs and breaks; deleted
// tracked text left out, inserted text kept) and the text each bookmark spans, with a
// line break between paragraphs.
func readDOCX(data []byte) (docxRead, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return docxRead{}, errUnreadableDOCX
	}
	var doc *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			doc = f
		}
	}
	if doc == nil {
		return docxRead{}, errUnreadableDOCX
	}
	rc, err := doc.Open()
	if err != nil {
		return docxRead{}, errUnreadableDOCX
	}
	defer rc.Close()
	out := docxRead{Bookmarks: map[string]string{}}
	dec := xml.NewDecoder(rc)
	names := map[string]string{}          // bookmark id to name
	open := map[string]*strings.Builder{} // open bookmarks by id
	paraStarted := map[string]bool{}      // whether an open bookmark has seen a paragraph's text
	var para strings.Builder
	inText, inPara := false, false
	depthDel := zero
	write := func(s string) {
		para.WriteString(s)
		for id, b := range open {
			b.WriteString(s)
			paraStarted[id] = true
		}
	}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return docxRead{}, errUnreadableDOCX
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Space != wordNS {
				continue
			}
			switch t.Name.Local {
			case "p":
				inPara = true
				para.Reset()
			case "t":
				inText = depthDel == zero
			case "tab":
				if depthDel == zero && inPara {
					write("\t")
				}
			case "br", "cr":
				if depthDel == zero && inPara {
					write("\n")
				}
			case "del", "moveFrom":
				depthDel++
			case "bookmarkStart":
				id, name := attr(t, "id"), attr(t, "name")
				if id == "" || name == "" {
					continue
				}
				names[id] = name
				open[id] = &strings.Builder{}
				paraStarted[id] = false
			case "bookmarkEnd":
				id := attr(t, "id")
				if b, ok := open[id]; ok {
					out.Bookmarks[names[id]] = strings.TrimRight(b.String(), "\n")
					delete(open, id)
				}
			}
		case xml.EndElement:
			if t.Name.Space != wordNS {
				continue
			}
			switch t.Name.Local {
			case "t":
				inText = false
			case "del", "moveFrom":
				if depthDel > zero {
					depthDel--
				}
			case "p":
				out.Paragraphs = append(out.Paragraphs, para.String())
				for id, b := range open {
					if paraStarted[id] {
						b.WriteString("\n")
					}
				}
				inPara = false
			}
		case xml.CharData:
			if inText {
				write(string(t))
			}
		}
	}
	// Leave unclosed bookmarks out of out.Bookmarks: a bookmark whose closing marker
	// was deleted must not swallow the rest of the document as an answer.
	return out, nil
}

func attr(e xml.StartElement, local string) string {
	for _, a := range e.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

// normalAnswer is an answer as compared and stored: line ends trimmed, blank lines at
// either end dropped, and runs of spaces inside a line kept as typed.
func normalAnswer(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\u00a0")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
