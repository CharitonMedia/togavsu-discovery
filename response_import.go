package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
)

// Import prior responses and supplements. A DOCX or PDF of an earlier response is read
// (a DOCX's text, or Doc Tender's Markdown copy of a PDF), each answer is matched to a
// request by number, and the preview shows every answer that differs from what's on
// file, word by word. Nothing changes until staff press Load.

// importedAnswer is one answer found in a document.
type importedAnswer struct {
	Number string
	Key    string   // the number as matched: lower case, no spaces, ranges as "to"
	Answer []string // lines after an ANSWER: or RESPONSE: label
	Body   []string // the item's other lines, when the document has no answer label
	Marked bool     // an answer label was found
}

var (
	itemWords         = `(?:interrogator(?:y|ies)|requests?\s+for\s+(?:the\s+)?production(?:\s+of\s+documents)?|requests?\s+for\s+admissions?|requests?|questions?|rogs?|rfps?|rfas?)`
	numberWords       = `(\d+[a-z]?(?:\s*(?:to|through|thru|-|\x{2013})\s*\d+[a-z]?)?)`
	headingRE         = regexp.MustCompile(`(?i)^` + itemWords + `\s*(nos?\.?|numbers?|#)?\s*` + numberWords + `\s*([:.)])?\s*(.*)$`)
	answerRE          = regexp.MustCompile(`(?i)^(?:supplemental\s+|amended\s+)?(?:answer|response)(?:\s+to\s+` + itemWords + `\s*(?:nos?\.?|numbers?|#)?\s*` + numberWords + `)?\s*[:.]\s*(.*)$`)
	objectionRE       = regexp.MustCompile(`(?i)^objections?\s*[:.]\s*(.*)$`)
	stopRE            = regexp.MustCompile(`(?i)^(?:respectfully submitted|certificate of service|exhibit\s+\S+\s*:\s*privilege log)`)
	subjectToRE       = regexp.MustCompile(`(?i)^subject to and without waiving`)
	subjectToClauseRE = regexp.MustCompile(`(?i)^subject to and without waiving[^:\n]*:\s*`)
	withheldRE        = regexp.MustCompile(`(?i)^information responsive to this .* is withheld under a claim of privilege`)
	rangeRE           = regexp.MustCompile(`(?i)\s*(?:to|through|thru|-|\x{2013})\s*`)
	mdLeadRE          = regexp.MustCompile(`^(?:#+|>+|[-*]\s+)\s*`)
)

// numberKey is a request number as imports match it: "3 - 5" and "3 to 5" are both 3to5.
func numberKey(n string) string {
	n = strings.ToLower(strings.TrimSpace(n))
	n = rangeRE.ReplaceAllString(n, "to")
	return strings.ReplaceAll(n, " ", "")
}

// cleanLine drops Markdown marks a Doc Tender copy adds around headings and labels.
func cleanLine(l string) string {
	l = strings.TrimSpace(strings.ReplaceAll(l, "\u00a0", " "))
	l = mdLeadRE.ReplaceAllString(l, "")
	l = strings.ReplaceAll(strings.ReplaceAll(l, "**", ""), "__", "")
	return strings.TrimSpace(l)
}

// parseImportedText finds each item and its answer in a document's text, in order. An
// item named twice (the request, then its answer under a second heading) is one item.
func parseImportedText(text string) []importedAnswer {
	var order []string
	items := map[string]*importedAnswer{}
	var cur *importedAnswer
	inAnswer, inObjection := false, false
	start := func(number string) {
		key := numberKey(number)
		if it, ok := items[key]; ok {
			cur = it
		} else {
			cur = &importedAnswer{Number: strings.Join(strings.Fields(number), " "), Key: key}
			items[key] = cur
			order = append(order, key)
		}
		inAnswer, inObjection = false, false
	}
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := cleanLine(raw)
		switch {
		case stopRE.MatchString(line):
			cur = nil
			continue
		case answerRE.MatchString(line):
			m := answerRE.FindStringSubmatch(line)
			if m[one] != "" && (cur == nil || numberKey(m[one]) != cur.Key) {
				start(m[one])
			}
			if cur == nil {
				continue
			}
			inAnswer, inObjection, cur.Marked = true, false, true
			if rest := strings.TrimSpace(m[one+one]); rest != "" {
				cur.Answer = append(cur.Answer, rest)
			}
			continue
		}
		if m := headingRE.FindStringSubmatch(line); m != nil && (m[one] != "" || m[one+one+one] != "") {
			start(m[one+one])
			if rest := strings.TrimSpace(m[one+one+one+one]); rest != "" {
				cur.Body = append(cur.Body, rest)
			}
			continue
		}
		if cur == nil {
			continue
		}
		if m := objectionRE.FindStringSubmatch(line); m != nil {
			inAnswer, inObjection = false, true
			continue
		}
		switch {
		case inAnswer:
			cur.Answer = append(cur.Answer, line)
		case inObjection:
			if rest, ok := stripSubjectTo(line); ok {
				inAnswer, inObjection, cur.Marked = true, false, true
				if rest != "" {
					cur.Answer = append(cur.Answer, rest)
				}
			}
			// Objection text isn't an answer.
		default:
			cur.Body = append(cur.Body, line)
		}
	}
	out := make([]importedAnswer, zero, len(order))
	for _, k := range order {
		out = append(out, *items[k])
	}
	return out
}

// stripSubjectTo removes a leading "Subject to and without waiving ..., <party> states:"
// clause and returns any substantive answer text that follows it on the same line.
func stripSubjectTo(line string) (string, bool) {
	if !subjectToRE.MatchString(line) {
		return line, false
	}
	if loc := subjectToClauseRE.FindStringIndex(line); loc != nil {
		return strings.TrimSpace(line[loc[one]:]), true
	}
	return "", true
}

// answerText is the item's answer. With an answer label it is the lines after it; in
// Discovery's export layout (no label) it is the lines after the request text, the
// objection and the subject-to line, up to the privilege line.
func (it importedAnswer) answerText(q questionRow) string {
	if it.Marked {
		lines := it.Answer
		if len(lines) > zero {
			if rest, ok := stripSubjectTo(lines[zero]); ok {
				if rest != "" {
					lines = append([]string{rest}, lines[one:]...)
				} else {
					lines = lines[one:]
				}
			}
		}
		var keep []string
		for _, l := range lines {
			if withheldRE.MatchString(l) {
				break
			}
			keep = append(keep, l)
		}
		return joinAnswer(keep)
	}
	lines := it.Body
	exact := squash(q.ExactText)
	var seen []string
	for len(lines) > zero && exact != "" {
		next := squash(strings.Join(append(seen, lines[zero]), " "))
		if next == "" || !strings.HasPrefix(exact, next) {
			break
		}
		seen = append(seen, lines[zero])
		lines = lines[one:]
	}
	objection := squash(q.ObjectionText)
	for len(lines) > zero {
		l := squash(lines[zero])
		if l == "" || (objection != "" && strings.Contains(objection, l)) {
			lines = lines[one:]
			continue
		}
		if rest, ok := stripSubjectTo(lines[zero]); ok {
			if rest != "" {
				lines = append([]string{rest}, lines[one:]...)
				break
			}
			lines = lines[one:]
			continue
		}
		break
	}
	var keep []string
	for _, l := range lines {
		if withheldRE.MatchString(l) {
			break
		}
		keep = append(keep, l)
	}
	return joinAnswer(keep)
}

func squash(s string) string { return strings.Join(strings.Fields(cleanLine(s)), " ") }

func joinAnswer(lines []string) string { return normalAnswer(strings.Join(lines, "\n")) }

// importMatch is one request in an import preview.
type importMatch struct {
	QuestionID string     `json:"question_id"`
	Number     string     `json:"number"`
	Imported   string     `json:"imported"`
	OnFile     string     `json:"on_file"`
	Differs    bool       `json:"differs"`
	Diff       []diffPart `json:"diff"`
	Loaded     bool       `json:"loaded"`
}

// importExtra lists what didn't match.
type importExtra struct {
	NotInSet      []string `json:"not_in_set"`
	NotInDocument []string `json:"not_in_document"`
}

// matchImport matches the document's answers to the set's requests by number. found
// holds answers read from bookmarks (a Discovery export), which win over the text.
func matchImport(set setRow, text string, found map[string]string, onFile func(questionRow) string) ([]importMatch, importExtra) {
	parsed := parseImportedText(text)
	byKey := map[string]importedAnswer{}
	for _, it := range parsed {
		byKey[it.Key] = it
	}
	var matches []importMatch
	extra := importExtra{NotInSet: []string{}, NotInDocument: []string{}}
	inSet := map[string]bool{}
	for _, q := range set.Questions {
		key := numberKey(q.Number)
		inSet[key] = true
		imported, ok := found[q.Number]
		if !ok {
			it, has := byKey[key]
			if !has {
				extra.NotInDocument = append(extra.NotInDocument, q.Number)
				continue
			}
			imported = it.answerText(q)
		}
		imported = normalAnswer(imported)
		if imported == "" {
			extra.NotInDocument = append(extra.NotInDocument, q.Number)
			continue
		}
		cur := normalAnswer(onFile(q))
		m := importMatch{QuestionID: q.ID, Number: q.Number, Imported: imported, OnFile: cur, Differs: cur != imported}
		m.Diff = diffWords(cur, imported)
		matches = append(matches, m)
	}
	for _, it := range parsed {
		if !inSet[it.Key] {
			extra.NotInSet = append(extra.NotInSet, it.Number)
		}
	}
	return matches, extra
}

// importText reads a file's text for an import: a DOCX's paragraphs and answer
// bookmarks, or Doc Tender's Markdown copy of a PDF (or of a DOCX without text).
func (s *Server) importText(ctx context.Context, tok string, f coreFile, set setRow) (string, map[string]string, error) {
	ext := strings.ToLower(strings.TrimPrefix(f.Extension, "."))
	if ext == "" {
		ext = strings.ToLower(strings.TrimPrefix(path.Ext(f.Name), "."))
	}
	switch ext {
	case "docx":
		data, err := s.downloadFileBytes(ctx, tok, f.ID)
		if err != nil {
			return "", nil, err
		}
		read, err := readDOCX(data)
		if err != nil {
			return "", nil, unprocessable("Discovery can't read this DOCX. Save it again as a .docx and try again.", nil)
		}
		found := map[string]string{}
		for _, q := range set.Questions {
			if t, ok := read.Bookmarks[answerBookmark(q.Number)]; ok {
				found[q.Number] = t
			}
		}
		return read.Text(), found, nil
	case "pdf":
		md, err := s.markdownRendition(ctx, tok, f.ID)
		if err != nil || strings.TrimSpace(md) == "" {
			return "", nil, &inputError{Status: http.StatusConflict, Code: "no_text_yet",
				Msg: "Doc Tender hasn't made a text copy of this PDF yet. Try again in a few minutes."}
		}
		return md, map[string]string{}, nil
	}
	return "", nil, unprocessable("Pick a DOCX or a PDF.", nil)
}

// importOnFile is what a request has on file for comparison: for answers, the newest
// firm answer, else the client's answer; for supplements, the newest supplement first.
func (s *Server) importOnFile(ctx context.Context, target string) func(questionRow) string {
	return func(q questionRow) string {
		if target == importSupplements {
			var firm sql.NullString
			var text string
			err := s.c.DB.QueryRowContext(ctx, `
SELECT firm_text, answer_text FROM supplements WHERE question_id = $1 ORDER BY created_at DESC LIMIT 1`, q.ID).Scan(&firm, &text)
			if err == nil {
				if firm.Valid {
					return firm.String
				}
				return text
			}
		}
		if a, ok := s.latestFirmAnswerRecord(ctx, q.ID); ok {
			return a
		}
		return q.ClientAnswer
	}
}

const (
	importAnswers     = "answers"
	importSupplements = "supplements"
)

// responseImport is one response_imports row.
type responseImport struct {
	ID        string        `json:"id"`
	SetID     string        `json:"set_id"`
	FileID    string        `json:"file_id"`
	FileName  string        `json:"file_name"`
	Target    string        `json:"target"`
	Status    string        `json:"status"`
	Matches   []importMatch `json:"matches"`
	Extra     importExtra   `json:"extra"`
	CreatedAt time.Time     `json:"created_at"`
	LoadedAt  *time.Time    `json:"loaded_at,omitempty"`
}

// Differing counts the matches that differ from what's on file.
func (ri responseImport) Differing() int {
	n := zero
	for _, m := range ri.Matches {
		if m.Differs {
			n++
		}
	}
	return n
}

// Preview reports whether the import still waits for Load.
func (ri responseImport) Preview() bool { return ri.Status == "preview" }

func scanImport(r rowScanner) (responseImport, error) {
	var ri responseImport
	var matches, extra []byte
	var loaded sql.NullTime
	if err := r.Scan(&ri.ID, &ri.SetID, &ri.FileID, &ri.FileName, &ri.Target, &ri.Status, &matches, &extra, &ri.CreatedAt, &loaded); err != nil {
		return responseImport{}, err
	}
	_ = json.Unmarshal(matches, &ri.Matches)
	_ = json.Unmarshal(extra, &ri.Extra)
	if ri.Matches == nil {
		ri.Matches = []importMatch{}
	}
	ri.LoadedAt = timePtr(loaded)
	return ri, nil
}

const importColumns = `id, set_id, file_id, file_name, target, status, matches, extra, created_at, loaded_at`

func (s *Server) loadImport(ctx context.Context, setID, id string) (responseImport, error) {
	ri, err := scanImport(s.c.DB.QueryRowContext(ctx, `SELECT `+importColumns+` FROM response_imports WHERE id = $1 AND set_id = $2`, id, setID))
	if errors.Is(err, sql.ErrNoRows) {
		return responseImport{}, notFound()
	}
	return ri, err
}

func (s *Server) listImports(ctx context.Context, setID string) ([]responseImport, error) {
	rows, err := s.c.DB.QueryContext(ctx, `SELECT `+importColumns+` FROM response_imports WHERE set_id = $1 AND status <> 'discarded'
 ORDER BY created_at DESC LIMIT $2`, setID, listPageSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []responseImport{}
	for rows.Next() {
		ri, err := scanImport(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ri)
	}
	return out, rows.Err()
}

// startImport reads the file, matches it and stores the preview.
func (s *Server) startImport(ctx context.Context, v viewer, set setRow, f coreFile) (responseImport, error) {
	text, found, err := s.importText(ctx, v.Token, f, set)
	if err != nil {
		return responseImport{}, err
	}
	target := importAnswers
	if set.ServedAt.Valid {
		target = importSupplements
	}
	matches, extra := matchImport(set, text, found, s.importOnFile(ctx, target))
	if len(matches) == zero {
		return responseImport{}, unprocessable("Discovery found no answers numbered like this set's requests in that document.", nil)
	}
	mj, _ := json.Marshal(matches)
	ej, _ := json.Marshal(extra)
	id := s.id()
	if _, err := s.c.DB.ExecContext(ctx, `
INSERT INTO response_imports (id, set_id, file_id, file_name, target, status, matches, extra, created_by, created_at)
VALUES ($1,$2,$3,$4,$5,'preview',$6,$7,$8,$9)`, id, set.ID, f.ID, f.Name, target, mj, ej, v.UserID, s.now()); err != nil {
		return responseImport{}, err
	}
	return s.loadImport(ctx, set.ID, id)
}

func importOnFileTx(ctx context.Context, tx *sql.Tx, target, qid, clientAns string) (string, error) {
	if target == importSupplements {
		var firm sql.NullString
		var text string
		err := tx.QueryRowContext(ctx, `
SELECT firm_text, answer_text FROM supplements WHERE question_id = $1 ORDER BY created_at DESC LIMIT 1`, qid).Scan(&firm, &text)
		if err == nil {
			if firm.Valid {
				return firm.String, nil
			}
			return text, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
	}
	var ans string
	err := tx.QueryRowContext(ctx, `
SELECT answer_text FROM firm_answers WHERE question_id = $1 ORDER BY version_number DESC LIMIT 1`, qid).Scan(&ans)
	if err == nil {
		return ans, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	return clientAns, nil
}

// loadImportAnswers loads the chosen matches: new firm answer versions marked as
// imported, or, once the set is served, supplements in the firm's words, reviewed by
// the person who loaded them. An answer the same as what's on file is skipped.
func (s *Server) loadImportAnswers(ctx context.Context, v viewer, set setRow, ri responseImport, pick map[string]bool, all bool) (int, error) {
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	var status string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM response_imports WHERE id = $1 FOR UPDATE`, ri.ID).Scan(&status); err != nil {
		return zero, err
	}
	if status != "preview" {
		return zero, conflict("this import was already loaded or discarded")
	}
	var servedAt sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT served_at FROM sets WHERE id = $1 FOR SHARE`, set.ID).Scan(&servedAt); err != nil {
		return zero, err
	}
	currentTarget := importAnswers
	if servedAt.Valid {
		currentTarget = importSupplements
	}
	if ri.Target != currentTarget {
		return zero, conflict("this set was served after the preview was made; preview the document again to load supplements")
	}
	now := s.now()
	loaded := zero
	for i, m := range ri.Matches {
		if !(pick[m.QuestionID] || (all && m.Differs)) || !m.Differs {
			continue
		}
		var clientAns string
		if err := tx.QueryRowContext(ctx, `SELECT client_answer FROM questions WHERE id = $1 FOR UPDATE`, m.QuestionID).Scan(&clientAns); err != nil {
			return zero, err
		}
		curOnFile, err := importOnFileTx(ctx, tx, ri.Target, m.QuestionID, clientAns)
		if err != nil {
			return zero, err
		}
		if normalAnswer(curOnFile) != normalAnswer(m.OnFile) {
			return zero, conflict("request " + m.Number + " changed on file after this preview was made; preview the document again before loading")
		}
		if ri.Target == importSupplements {
			if _, err := tx.ExecContext(ctx, `
INSERT INTO supplements (id, set_id, question_id, answer_text, answer_files, created_by, created_at, firm_text, firm_notes, reviewed_at, reviewed_by)
VALUES ($1,$2,$3,'','[]',$4,$5,$6,$7,$5,$4)`, s.id(), set.ID, m.QuestionID, v.UserID, now, m.Imported, "Imported from "+ri.FileName); err != nil {
				return zero, err
			}
		} else {
			id, err := s.insertFirmAnswer(ctx, tx, m.QuestionID, m.Imported, v.UserID, v.UserID)
			if err != nil {
				return zero, err
			}
			if _, err := tx.ExecContext(ctx, `
INSERT INTO response_answer_sources (firm_answer_id, source, file_id, edited_by, created_at)
VALUES ($1,'imported',$2,$3,$4)`, id, ri.FileID, v.UserID, now); err != nil {
				return zero, err
			}
		}
		ri.Matches[i].Loaded = true
		loaded++
	}
	if loaded == zero {
		return zero, unprocessable("Pick at least one answer that differs from what's on file.", nil)
	}
	mj, _ := json.Marshal(ri.Matches)
	if _, err := tx.ExecContext(ctx, `
UPDATE response_imports SET status = 'loaded', matches = $2, loaded_by = $3, loaded_at = $4 WHERE id = $1`, ri.ID, mj, v.UserID, now); err != nil {
		return zero, err
	}
	return loaded, tx.Commit()
}
