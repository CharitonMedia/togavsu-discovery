package discovery

import (
	"archive/zip"
	"bytes"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// markDOCXBookmarks turns the answer tokens markAnswer puts in the export text into
// DOCX bookmarks in a finished document, whatever built it: the firm's DOCX template,
// a text template or Discovery's plain layout. A paragraph that holds a start token gets
// a bookmarkStart before its first run, and one that holds an end token gets a
// bookmarkEnd after its last, so each bookmark spans whole answer paragraphs. The tokens
// never stay in the text.
func markDOCXBookmarks(docx []byte) ([]byte, error) {
	files, err := docxParts(docx)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		if f.Name != "word/document.xml" {
			if err := zw.Copy(f); err != nil {
				return nil, err
			}
			continue
		}
		raw, err := readZipFile(f)
		if err != nil {
			return nil, errUnreadableDOCX
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Deflate, Modified: f.Modified})
		if err != nil {
			return nil, err
		}
		if _, err := io.WriteString(w, bookmarkMarks(string(raw))); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

var (
	// markTokenRE is one start or end token.
	markTokenRE = regexp.MustCompile(markOpen + "([" + markStart + markEnd + "])([^" + markClose + "]*)" + markClose)
	// markParaRE is one paragraph that isn't self-closing.
	markParaRE = regexp.MustCompile(`(?s)<w:p(?:>|\s[^>]*[^/>]>).*?</w:p>`)
	// markIDRE finds the ids already used by bookmarks and comments in the document.
	markIDRE = regexp.MustCompile(`w:id="(\d+)"`)
)

// bookmarkMarks rewrites document.xml: each paragraph's tokens become bookmarks.
func bookmarkMarks(doc string) string {
	if !strings.Contains(doc, markOpen) {
		return doc
	}
	next := one
	for _, m := range markIDRE.FindAllStringSubmatch(doc, -one) {
		if n, err := strconv.Atoi(m[one]); err == nil && n >= next {
			next = n + one
		}
	}
	ids := map[string]int{}
	return markParaRE.ReplaceAllStringFunc(doc, func(p string) string {
		if !strings.Contains(p, markOpen) {
			return p
		}
		var starts, ends strings.Builder
		p = markTokenRE.ReplaceAllStringFunc(p, func(tok string) string {
			m := markTokenRE.FindStringSubmatch(tok)
			name := m[one+one]
			if m[one] == markStart {
				if _, ok := ids[name]; !ok {
					ids[name] = next
					next++
				}
				starts.WriteString(`<w:bookmarkStart w:id="` + strconv.Itoa(ids[name]) + `" w:name="` + xmlEscape(name) + `"/>`)
			} else if id, ok := ids[name]; ok {
				ends.WriteString(`<w:bookmarkEnd w:id="` + strconv.Itoa(id) + `"/>`)
			}
			return ""
		})
		at := strings.Index(p, "</w:pPr>")
		if at >= zero {
			at += len("</w:pPr>")
		} else {
			at = strings.Index(p, ">") + one
		}
		p = p[:at] + starts.String() + p[at:]
		end := strings.LastIndex(p, "</w:p>")
		return p[:end] + ends.String() + p[end:]
	})
}
