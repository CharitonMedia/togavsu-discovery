package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// AI task ids are underscore slugs that map 1:1 to SPEC §8.5 dotted ids
// (discovery_metadata ↔ discovery.metadata, …). See package/pending.yaml.
const (
	aiTaskMetadata    = "discovery_metadata"
	aiTaskQuestions   = "discovery_questions"
	aiTaskValidate    = "discovery_validate"
	aiTaskInventory   = "discovery_inventory"
	aiTaskPeople      = "discovery_people"
	aiTaskSufficiency = "discovery_sufficiency"
	aiTaskConsistency = "discovery_consistency"
	aiTaskCandor      = "discovery_candor"
	aiTaskAdmissions  = "discovery_admissions"
)

func (s *Server) runProcessing(ctx context.Context, tok, setID string) error {
	return s.withSetProcLock(ctx, setID, func(ctx context.Context) error {
		return s.runProcessingLocked(ctx, tok, setID)
	})
}

// runProcessingLocked processes a set; the caller holds the set's processing lock.
func (s *Server) runProcessingLocked(ctx context.Context, tok, setID string) error {
	{
		var direction, matterID, override, setType string
		var md string
		err := s.c.DB.QueryRowContext(ctx, `
SELECT s.direction, s.matter_id, COALESCE(s.type_override, ''), t.markdown_body, s.set_type
  FROM sets s JOIN set_texts t ON t.set_id = s.id WHERE s.id = $1`, setID).Scan(&direction, &matterID, &override, &md, &setType)
		if err != nil {
			return err
		}
		if setType == "checklist" {
			// A firm checklist has no served document to read: its requests are the
			// checklist's items and the set starts ready to send.
			return nil
		}
		defs, ins := extractDefinitionsAndInstructions(md)
		if _, err := s.c.DB.ExecContext(ctx, `UPDATE set_texts SET definitions = $2, instructions = $3, updated_at = $4 WHERE set_id = $1`,
			setID, defs, ins, s.now()); err != nil {
			return err
		}

		if direction == "requests_received" {
			return s.processRequests(ctx, tok, setID, matterID, md, defs, ins, override)
		}
		return s.processAnswersReceived(ctx, tok, setID, matterID, md)
	}
}

func (s *Server) processRequests(ctx context.Context, tok, setID, matterID, md, defs, ins, override string) error {
	items, quality := splitQuestionsWithQuality(md)
	meta := s.metadataPass(ctx, tok, setID, matterID, md, items, override)
	typ := meta.Type
	if override != "" {
		typ = override
	}

	if err := s.savePass(ctx, setID, "questions", "running", map[string]any{}, ""); err != nil {
		return err
	}
	now := s.now()
	libKeys, err := s.objectionLibraryKeys(ctx)
	if err != nil {
		return err
	}
	ai, aiErrs := s.questionsAI(ctx, tok, matterID, defs, ins, items, libKeys)

	// Existing staff split/merge rows (origin = staff) stay across reprocessing.
	existing, err := s.questionOrigins(ctx, setID)
	if err != nil {
		return err
	}

	// Upsert by (set_id, number): update metadata for existing; insert new; never clear
	// client_answer. Skip a parsed number when a staff split of it already exists.
	keep := map[string]bool{}
	for _, q := range existing {
		if q.Origin == "staff" {
			keep[q.Number] = true
		}
	}
	for i, it := range items {
		if hasStaffSplit(existing, it.Number) || coveredByMerge(existing, it.Number) {
			continue
		}
		keep[it.Number] = true
		plain := localPlainText(it.ExactText)
		hint := hintFromDefs(it.ExactText, defs)
		answerType := localAnswerType(it.ItemType)
		var aiFlags []string
		if a, ok := ai[it.Number]; ok {
			if p := a.PlainText.String(); p != "" {
				plain = p
			}
			if h := a.ValidationHint.String(); h != "" {
				hint = h
			}
			if t := a.AnswerType.String(); answerTypes[t] {
				answerType = t
			}
			aiFlags = a.flags()
		}
		sub, _ := json.Marshal(it.SubParts)
		// Objection flags are limited to the library's keys (SPEC 8.2).
		flags := filterLibraryFlags(mergeFlags(aiFlags, guessFlags(it)), libKeys)
		var existingID string
		err := s.c.DB.QueryRowContext(ctx, `SELECT id FROM questions WHERE set_id = $1 AND number = $2`, setID, it.Number).Scan(&existingID)
		if err == nil && existingID != "" {
			_, err = s.c.DB.ExecContext(ctx, `
UPDATE questions SET sort_order = $3, item_type = $4, exact_text = $5, plain_text = $6, sub_parts = $7,
  objection_flags = $8, validation_hint = $9, answer_type = $10, updated_at = $11
 WHERE id = $1 AND set_id = $2`,
				existingID, setID, i+one, it.ItemType, it.ExactText, plain, sub, textArrayValue(flags), hint, answerType, now)
			if err != nil {
				_ = s.savePass(ctx, setID, "questions", "failed", map[string]any{}, err.Error())
				return err
			}
			continue
		}
		qid := s.id()
		_, err = s.c.DB.ExecContext(ctx, `
INSERT INTO questions (id, set_id, number, sort_order, item_type, exact_text, plain_text, sub_parts, objection_flags, answer_type, validation_hint, origin, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'parser',$12,$12)`,
			qid, setID, it.Number, i+one, it.ItemType, it.ExactText, plain, sub, textArrayValue(flags), answerType, hint, now)
		if err != nil {
			_ = s.savePass(ctx, setID, "questions", "failed", map[string]any{}, err.Error())
			return err
		}
	}
	if err := s.deleteOrphanQuestions(ctx, setID, keep); err != nil {
		_ = s.savePass(ctx, setID, "questions", "failed", map[string]any{}, err.Error())
		return err
	}

	// Only a never-shared set may return to ready; shared / in_progress keep their state.
	// set_type is written only when staff haven't corrected the type (type_override).
	// The split's quality is read with the requests; a reprocess reads the document again,
	// so the firm's review of the last flag starts over.
	_, err = s.c.DB.ExecContext(ctx, `
UPDATE sets SET set_type = CASE WHEN type_override IS NOT NULL AND type_override <> '' THEN set_type ELSE $2 END,
              title = $3, serving_party = $4,
              status = CASE WHEN shared_at IS NULL THEN 'ready' ELSE status END,
              parse_flag = $6, parse_missed = $7,
              parse_reviewed_by = NULL, parse_reviewed_at = NULL,
              updated_at = $5 WHERE id = $1`,
		setID, typ, meta.Title, meta.ServingParty, now, quality.Flag, textArrayValue(quality.Missed))
	if err != nil {
		_ = s.savePass(ctx, setID, "questions", "failed", map[string]any{}, err.Error())
		return err
	}
	result := map[string]any{"count": len(items), "ai_items": len(ai), "parse_flag": quality.Flag}
	if len(quality.Missed) > zero {
		result["parse_missed"] = quality.Missed
	}
	if len(aiErrs) > 0 {
		// The rule-based split stands; the AI part shows its error and Retry.
		return s.savePass(ctx, setID, "questions", "failed", result, strings.Join(aiErrs, "; "))
	}
	return s.savePass(ctx, setID, "questions", "done", result, "")
}

// setMeta is the metadata a requests-received set ends up with.
type setMeta struct {
	Title, Type, ServingParty string
	DateServed                time.Time
	HasDate                   bool
	ServiceMethod             string // how it was served, from the certificate of service
}

// metadataPass reads title, type, serving party, date served and the method of service
// (SPEC 8.2, PRD-2 section 3), by rule first and then by the discovery_metadata task,
// saves the pass, and works the deadlines out again from the received and served dates
// (applyService). An AI failure leaves the rule-based values in place and the pass shows
// Retry.
func (s *Server) metadataPass(ctx context.Context, tok, setID, matterID, md string, items []ParsedItem, override string) setMeta {
	_ = s.savePass(ctx, setID, "metadata", "running", map[string]any{}, "")
	meta := setMeta{Title: localTitle(md), Type: detectSetType(items)}
	if d, ok := localDateServed(md); ok {
		meta.DateServed, meta.HasDate = d, true
	}
	meta.ServiceMethod = localServiceMethod(md)
	var ans metadataAnswer
	aiErr := s.aiJSON(ctx, tok, aiTaskMetadata, matterID, systemPrompt(aiTaskMetadata, nil), "<document>\n"+md+"\n</document>", &ans)
	if aiErr == nil {
		if t := ans.Title.String(); t != "" {
			meta.Title = t
		}
		if p := ans.ServingParty.String(); p != "" {
			meta.ServingParty = p
		}
		if t := ans.setType(); t != "" && meta.Type == "unknown" {
			// The rule split decides the type when it finds items; the model fills in
			// only when it found none it could label.
			meta.Type = t
		}
		if d, ok := ans.dateServed(); ok {
			meta.DateServed, meta.HasDate = d, true
		}
		if m := normalMethod(ans.ServiceMethod.String()); m != "" && meta.ServiceMethod == "" {
			// The certificate's own words decide the method when the rule reads them; the
			// model fills in only when the rule found none. Older answers have no method.
			meta.ServiceMethod = m
		}
	} else {
		s.logf("discovery: metadata AI on %s: %v", setID, aiErr)
	}
	if override != "" {
		meta.Type = override
	}
	result := map[string]any{"title": meta.Title, "type": meta.Type, "serving_party": meta.ServingParty, "service_method": meta.ServiceMethod}
	if meta.HasDate {
		result["date_served"] = meta.DateServed.Format(time.DateOnly)
	}
	if err := s.applyService(ctx, tok, setID, meta.DateServed, meta.HasDate, meta.ServiceMethod); err != nil {
		s.logf("discovery: response deadline for %s: %v", setID, err)
		result["deadline_error"] = err.Error()
	}
	if aiErr != nil {
		_ = s.savePass(ctx, setID, "metadata", "failed", result, aiErr.Error())
	} else {
		_ = s.savePass(ctx, setID, "metadata", "done", result, "")
	}
	return meta
}

// questionsAI runs discovery_questions over the items in chunks of the chunk_size
// setting (SPEC 8.5). A failed chunk is reported and the other chunks stand.
func (s *Server) questionsAI(ctx context.Context, tok, matterID, defs, ins string, items []ParsedItem, lib map[string]bool) (map[string]questionAnswer, []string) {
	out := map[string]questionAnswer{}
	if len(items) == zero {
		return out, nil
	}
	size, err := s.intSetting(ctx, "chunk_size")
	if err != nil || size < one {
		size = fallbackChunkSize
	}
	keys := make([]string, zero, len(lib))
	for k := range lib {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	system := systemPrompt(aiTaskQuestions, keys)
	var errs []string
	for _, chunk := range chunkItems(items, size) {
		var ans struct {
			Questions []questionAnswer `json:"questions"`
		}
		prompt := contextBlock(defs, ins) + renderRequestItems(chunk)
		if err := s.aiJSON(ctx, tok, aiTaskQuestions, matterID, system, prompt, &ans); err != nil {
			errs = append(errs, fmt.Sprintf("items %s to %s: %v", chunk[zero].Number, chunk[len(chunk)-one].Number, err))
			continue
		}
		for _, q := range ans.Questions {
			if n := q.Number.String(); n != "" {
				out[n] = q
			}
		}
	}
	return out, errs
}

// localTitle is the rule-based title used when the model gives none.
func localTitle(md string) string {
	up := strings.ToUpper(md)
	switch {
	case strings.Contains(up, "REQUESTS FOR PRODUCTION") || strings.Contains(up, "REQUEST FOR PRODUCTION"):
		return "Requests for production"
	case strings.Contains(up, "REQUESTS FOR ADMISSION"):
		return "Requests for admission"
	case strings.Contains(up, "INTERROGATORIES"):
		return "Interrogatories"
	}
	return "Discovery set"
}

var (
	certServedRe = regexp.MustCompile(`(?is)CERTIFICATE OF SERVICE.{0,400}?\bon\s+(?:the\s+)?([A-Z][a-z]+\.?\s+\d{1,2},?\s+\d{4})`)
	longDateFmts = []string{"January 2, 2006", "January 2 2006", "Jan. 2, 2006", "Jan 2, 2006"}
)

// localDateServed reads the served date from the certificate of service.
func localDateServed(md string) (time.Time, bool) {
	m := certServedRe.FindStringSubmatch(md)
	if m == nil {
		return time.Time{}, false
	}
	for _, f := range longDateFmts {
		if d, err := time.Parse(f, strings.Join(strings.Fields(m[one]), " ")); err == nil {
			return d, true
		}
	}
	return time.Time{}, false
}

// localPlainText is the first line of the item, used until the model gives a
// plain-language version.
func localPlainText(exact string) string {
	plain := exact
	if len(plain) > plainTextMax {
		plain = strings.Split(plain, "\n")[zero]
		if len(plain) > plainTextMax {
			plain = plain[:plainTextEllipsis] + "..."
		}
	}
	return plain
}

func localAnswerType(itemType string) string {
	switch itemType {
	case "request_for_production":
		return "document_upload"
	case "request_for_admission":
		return "yes_no"
	}
	return "text"
}

// guessFlags returns keyword-rule extras. Objection flags primarily come from the
// discovery_questions AI task; these rules only add flags the AI missed.
func guessFlags(it ParsedItem) []string {
	var flags []string
	low := strings.ToLower(it.ExactText)
	if len(it.SubParts) >= one+one {
		flags = append(flags, "compound")
	}
	if (strings.Contains(low, "since") && strings.Contains(low, "birth")) ||
		(strings.Contains(low, "from") && strings.Contains(low, "birth")) ||
		(strings.Contains(low, "all ") && (strings.Contains(low, " ever ") || strings.HasSuffix(low, " ever"))) ||
		(strings.Contains(low, "any and all") && (strings.Contains(low, " ever") || strings.Contains(low, "from the beginning"))) {
		flags = append(flags, "overbroad")
	}
	if strings.Contains(low, "attorney") || strings.Contains(low, "legal advice") || strings.Contains(low, "privilege") ||
		strings.Contains(low, "work product") {
		flags = append(flags, "privileged")
	}
	if strings.Contains(low, "vague") || strings.Contains(low, "ambiguous") ||
		(strings.Contains(low, "material") && strings.Contains(low, "irregular")) {
		flags = append(flags, "vague")
	}
	if (strings.Contains(low, "intentionally") && (strings.Contains(low, "withhold") || strings.Contains(low, "withheld"))) ||
		strings.Contains(low, "admit that you") || strings.Contains(low, "acknowledging") {
		flags = append(flags, "assumes_facts")
	}
	return flags
}

func mergeFlags(ai, extra []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range ai {
		f = strings.TrimSpace(f)
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	for _, f := range extra {
		f = strings.TrimSpace(f)
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

func (s *Server) objectionLibraryKeys(ctx context.Context) (map[string]bool, error) {
	rows, err := s.c.DB.QueryContext(ctx, `SELECT key FROM objections WHERE active`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

func filterLibraryFlags(flags []string, lib map[string]bool) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range flags {
		f = strings.TrimSpace(f)
		if f == "" || seen[f] || !lib[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

type questionOrigin struct {
	Number string
	Origin string
}

func (s *Server) questionOrigins(ctx context.Context, setID string) ([]questionOrigin, error) {
	rows, err := s.c.DB.QueryContext(ctx, `SELECT number, origin FROM questions WHERE set_id = $1`, setID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []questionOrigin
	for rows.Next() {
		var q questionOrigin
		if err := rows.Scan(&q.Number, &q.Origin); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

func splitBase(num string) string {
	i := len(num)
	for i > zero {
		c := num[i-one]
		if c < 'a' || c > 'z' {
			break
		}
		i--
	}
	return num[:i]
}

func hasStaffSplit(existing []questionOrigin, base string) bool {
	for _, q := range existing {
		if q.Origin != "staff" || strings.Contains(q.Number, " to ") {
			continue
		}
		if splitBase(q.Number) == base {
			return true
		}
	}
	return false
}

func coveredByMerge(existing []questionOrigin, num string) bool {
	for _, q := range existing {
		if q.Origin != "staff" || !strings.Contains(q.Number, " to ") {
			continue
		}
		parts := strings.SplitN(q.Number, " to ", one+one)
		if len(parts) != one+one {
			continue
		}
		// Keep the merge row; skip re-inserting endpoints that the merge replaced.
		if strings.TrimSpace(parts[zero]) == num || strings.TrimSpace(parts[one]) == num {
			return true
		}
	}
	return false
}

// deleteOrphanQuestions removes parsed numbers that disappeared, but never deletes a
// staff split/merge or a question that holds answers, history, privilege or client Q&A.
func (s *Server) deleteOrphanQuestions(ctx context.Context, setID string, keep map[string]bool) error {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT q.id, q.number, q.origin, q.client_answer,
       EXISTS(SELECT 1 FROM answer_history h WHERE h.question_id = q.id),
       EXISTS(SELECT 1 FROM firm_answers f WHERE f.question_id = q.id),
       EXISTS(SELECT 1 FROM privilege_entries p WHERE p.question_id = q.id)
  FROM questions q WHERE q.set_id = $1`, setID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var toDelete []string
	for rows.Next() {
		var id, num, origin, ans string
		var hasHist, hasFirm, hasPriv bool
		if err := rows.Scan(&id, &num, &origin, &ans, &hasHist, &hasFirm, &hasPriv); err != nil {
			return err
		}
		if keep[num] || origin == "staff" {
			continue
		}
		if strings.TrimSpace(ans) != "" || hasHist || hasFirm || hasPriv {
			continue
		}
		toDelete = append(toDelete, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range toDelete {
		if _, err := s.c.DB.ExecContext(ctx, `
DELETE FROM questions q WHERE q.id = $1
  AND NOT EXISTS (SELECT 1 FROM client_questions a WHERE a.question_id = q.id)`, id); err != nil {
			return err
		}
	}
	return nil
}

// Standalone numbered responses carry no restated question. Preserve that
// distinction and never treat the answer itself as a question.
var responseHeading = regexp.MustCompile(`(?im)^[ \t]*(?:RESPONSE|ANSWER)[ \t]+(?:NO\.[ \t]*)?([0-9]+[a-z]?)[ \t]*(?:[:.\-][ \t]*(.*))?\r?$`)

func answerItems(md string) []ParsedItem {
	items := splitQuestions(md)
	if len(items) == 0 && responseHeading.MatchString(md) {
		typ := bareItemType(md)
		items, _ = splitLabelled(responseHeading.ReplaceAllString(md, "REQUEST $1: RESPONSE: $2"))
		for i := range items {
			items[i].ItemType = typ
		}
		return items
	}
	for i, it := range items {
		items[i].ExactText = responseHeading.ReplaceAllStringFunc(it.ExactText, func(line string) string {
			m := responseHeading.FindStringSubmatch(line)
			if m[one] == it.Number {
				return "RESPONSE: " + m[one+one]
			}
			return line
		})
	}
	return items
}

func (s *Server) processAnswersReceived(ctx context.Context, tok, setID, matterID, md string) error {
	items := answerItems(md)
	if len(items) == 0 {
		for _, pass := range answerPasses {
			if err := s.savePass(ctx, setID, pass, "failed", map[string]any{}, "No numbered items found. Review the source and reprocess before relying on this analysis."); err != nil {
				return err
			}
		}
		return s.refreshAnalysisStatus(ctx, setID)
	}
	now := s.now()
	for i, it := range items {
		// Split by rule: each question with its answer (SPEC 8.2). The answer is kept in
		// client_answer; with no ANSWER/RESPONSE marker the whole section stays the question.
		question, answer := splitAnswer(it.ExactText)
		sub, _ := json.Marshal(it.SubParts)
		var existingID string
		err := s.c.DB.QueryRowContext(ctx, `SELECT id FROM questions WHERE set_id = $1 AND number = $2`, setID, it.Number).Scan(&existingID)
		if err == nil && existingID != "" {
			if _, err := s.c.DB.ExecContext(ctx, `
UPDATE questions SET sort_order = $3, item_type = $4, exact_text = $5, plain_text = $5, sub_parts = $6, client_answer = $7, updated_at = $8
 WHERE id = $1 AND set_id = $2`, existingID, setID, i+one, it.ItemType, question, sub, answer, now); err != nil {
				return err
			}
			continue
		}
		qid := s.id()
		if _, err := s.c.DB.ExecContext(ctx, `
INSERT INTO questions (id, set_id, number, sort_order, item_type, exact_text, plain_text, sub_parts, objection_flags, client_answer, origin, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$6,$7,'{}',$8,'parser',$9,$9)`,
			qid, setID, it.Number, i+one, it.ItemType, question, sub, answer, now); err != nil {
			return err
		}
	}
	// The item kind names each item in the report, motion and letter ("Interrogatory 5").
	// A staff correction stands.
	if _, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET set_type = $2, updated_at = $3 WHERE id = $1 AND type_override IS NULL`,
		setID, detectSetType(items), now); err != nil {
		return err
	}
	for _, pass := range answerPasses {
		if err := s.runOnePass(ctx, tok, setID, pass); err != nil {
			s.logf("discovery: pass %s on %s: %v", pass, setID, err)
		}
	}
	return s.refreshAnalysisStatus(ctx, setID)
}

func (s *Server) refreshAnalysisStatus(ctx context.Context, setID string) error {
	_, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET status = CASE WHEN
(SELECT count(*) FROM analyses WHERE set_id=$1 AND pass IN ('inventory','people','sufficiency','consistency','candor','admissions') AND status='done')=$3
AND EXISTS (SELECT 1 FROM questions WHERE set_id=$1)
THEN 'analyzed' ELSE 'failed' END,updated_at=$2 WHERE id=$1 AND direction='answers_received' AND status <> 'source_trashed'`, setID, s.now(), len(answerPasses))
	return err
}

// answerPasses are the answers-received passes, run one at a time, each saved as it ends.
var answerPasses = []string{"inventory", "people", "sufficiency", "consistency", "candor", "admissions"}

var answerMarker = regexp.MustCompile(`(?im)^[ \t]*[*_]*[ \t]*(?:ANSWER|RESPONSE)[ \t]*[*_]*[ \t]*[:.\-]`)

// splitAnswer cuts a section at its ANSWER: or RESPONSE: line.
func splitAnswer(section string) (question, answer string) {
	loc := answerMarker.FindStringIndex(section)
	if loc == nil {
		return strings.TrimSpace(section), ""
	}
	return strings.TrimSpace(section[:loc[zero]]), strings.TrimSpace(section[loc[one]:])
}

// splitItem is one answers-received item: the question as served and the answer.
type splitItem struct {
	Number, Question, Answer string
}

func (s *Server) splitItems(ctx context.Context, setID string) ([]splitItem, error) {
	rows, err := s.c.DB.QueryContext(ctx, `SELECT number, exact_text, client_answer FROM questions WHERE set_id = $1 ORDER BY sort_order`, setID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []splitItem
	for rows.Next() {
		var it splitItem
		if err := rows.Scan(&it.Number, &it.Question, &it.Answer); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func renderAnswerItems(items []splitItem) string {
	var b strings.Builder
	for _, it := range items {
		ans := it.Answer
		if strings.TrimSpace(ans) == "" {
			ans = "(no answer given)"
		}
		b.WriteString("<item number=\"" + it.Number + "\">\n<question>\n" + it.Question + "\n</question>\n<answer>\n" + ans + "\n</answer>\n</item>\n")
	}
	return b.String()
}

func (s *Server) runOnePass(ctx context.Context, tok, setID, pass string) error {
	var matterID, direction, md string
	err := s.c.DB.QueryRowContext(ctx, `
SELECT s.matter_id, s.direction, t.markdown_body FROM sets s JOIN set_texts t ON t.set_id = s.id WHERE s.id = $1`, setID).Scan(&matterID, &direction, &md)
	if err != nil {
		return err
	}
	if pass == "metadata" || pass == "questions" {
		if direction != "requests_received" {
			return unprocessable("that pass belongs to requests received", map[string]any{"pass": pass})
		}
		// The two request passes share one rule-based split; Retry runs them again,
		// keeping every answer, split and type correction (reprocessing never overwrites).
		return s.runProcessingLocked(ctx, tok, setID)
	}
	if direction != "answers_received" || !slices.Contains(answerPasses, pass) {
		return unprocessable("unknown pass", map[string]any{"pass": pass})
	}
	if err := s.savePass(ctx, setID, pass, "running", map[string]any{}, ""); err != nil {
		return err
	}
	result, runErr := s.computePass(ctx, tok, setID, matterID, pass, md)
	if runErr != nil {
		_ = s.savePass(ctx, setID, pass, "failed", map[string]any{}, runErr.Error())
		return runErr
	}
	return s.savePass(ctx, setID, pass, "done", result, "")
}

func (s *Server) computePass(ctx context.Context, tok, setID, matterID, pass, md string) (map[string]any, error) {
	items, err := s.splitItems(ctx, setID)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("no numbered items found. Review the source and reprocess")
	}
	var defs, ins string
	_ = s.c.DB.QueryRowContext(ctx, `SELECT definitions, instructions FROM set_texts WHERE set_id = $1`, setID).Scan(&defs, &ins)
	prompt := contextBlock(defs, ins) + renderAnswerItems(items)
	ask := func(task string, out any) error {
		return s.aiJSON(ctx, tok, task, matterID, systemPrompt(task, nil), prompt, out)
	}
	switch pass {
	case "inventory":
		var ans struct {
			Items []inventoryItem `json:"items"`
		}
		if err := ask(aiTaskInventory, &ans); err != nil {
			// The rule-based inventory stands when the model can't run.
			s.logf("discovery: inventory AI on %s: %v", setID, err)
			return map[string]any{"items": localInventory(items), "by_rule": true}, nil
		}
		return map[string]any{"items": guardInventory(ans.Items, items)}, nil
	case "people":
		people := findPeople(md)
		var ans struct {
			People []foundPerson `json:"people"`
		}
		byRule := true
		if err := ask(aiTaskPeople, &ans); err == nil {
			people, byRule = mergePeople(ans.People, people), false
		} else {
			s.logf("discovery: people AI on %s: %v", setID, err)
		}
		now := s.now()
		if _, err := s.c.DB.ExecContext(ctx, `DELETE FROM people_found WHERE set_id = $1 AND contact_id IS NULL`, setID); err != nil {
			return nil, err
		}
		for _, p := range people {
			var linked int
			_ = s.c.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM people_found WHERE set_id = $1 AND lower(name) = lower($2)`, setID, p.Name).Scan(&linked)
			if linked > zero {
				continue // already added as a contact; keep that row and its link
			}
			ctxLine := p.Context
			if p.Contact != "" {
				ctxLine = strings.TrimSpace(ctxLine + " (" + p.Contact + ")")
			}
			if _, err := s.c.DB.ExecContext(ctx, `
INSERT INTO people_found (id, set_id, name, kind, role_hint, context, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7)`, s.id(), setID, p.Name, p.Kind, p.Role, ctxLine, now); err != nil {
				return nil, err
			}
		}
		return map[string]any{"people": people, "by_rule": byRule}, nil
	case "sufficiency":
		var ans struct {
			Items []sufficiencyItem `json:"items"`
		}
		if err := ask(aiTaskSufficiency, &ans); err != nil {
			return nil, err
		}
		return map[string]any{"items": ans.Items}, nil
	case "consistency":
		var ans map[string]any
		if err := ask(aiTaskConsistency, &ans); err != nil {
			return nil, err
		}
		if _, ok := ans["conflicts"].([]any); !ok {
			return nil, fmt.Errorf("%w: no conflicts list", errNoJSON)
		}
		return ans, nil
	case "candor":
		var ans map[string]any
		if err := ask(aiTaskCandor, &ans); err != nil {
			return nil, err
		}
		if _, ok := ans["items"].([]any); !ok {
			return nil, fmt.Errorf("%w: no items list", errNoJSON)
		}
		ans["internal"] = true
		return ans, nil
	case "admissions":
		ads := findAdmissions(md)
		var ans struct {
			Admissions []admission `json:"admissions"`
		}
		byRule := true
		if err := ask(aiTaskAdmissions, &ans); err == nil {
			ads, byRule = ans.Admissions, false
		} else {
			s.logf("discovery: admissions AI on %s: %v", setID, err)
		}
		return map[string]any{"admissions": ads, "by_rule": byRule}, nil
	default:
		return nil, fmt.Errorf("unknown pass %q", pass)
	}
}

// inventoryItem is one entry of the inventory pass.
type inventoryItem struct {
	QuestionNumber flexString `json:"question_number"`
	State          string     `json:"state"`
	Objection      *objection `json:"objection"`
	AnswerSummary  string     `json:"answer_summary"`
}

type objection struct {
	Grounds string `json:"grounds"`
	Text    string `json:"text"`
}

// sufficiencyItem is one entry of the sufficiency pass.
type sufficiencyItem struct {
	QuestionNumber flexString `json:"question_number"`
	MeetsCall      bool       `json:"meets_call"`
	Completeness   string     `json:"completeness"`
	Missing        string     `json:"missing"`
	Why            string     `json:"why"`
}

// admission is one entry of the admissions pass.
type admission struct {
	QuestionNumber flexString `json:"question_number"`
	Quote          string     `json:"quote"`
	Fact           string     `json:"fact"`
}

var objectsRe = regexp.MustCompile(`(?i)\bobject(s|ion|ions|ed)?\b`)

// localInventory decides each item's state by rule: no answer is blank, an answer that
// objects is objected (even with a partial answer), anything else is answered.
func localInventory(items []splitItem) []inventoryItem {
	out := make([]inventoryItem, zero, len(items))
	for _, it := range items {
		ans := strings.TrimSpace(it.Answer)
		e := inventoryItem{QuestionNumber: flexString(it.Number), State: "answered"}
		switch {
		case ans == "":
			e.State = "blank"
		case objectsRe.MatchString(ans):
			e.State = "objected"
			text := ans
			if i := strings.Index(strings.ToLower(text), "subject to"); i > zero {
				text = strings.TrimSpace(text[:i])
			}
			e.Objection = &objection{Text: text}
		}
		out = append(out, e)
	}
	return out
}

// guardInventory keeps one entry per split item: an item the model skipped is taken by
// rule, and a "blank" for an item that has an answer becomes answered.
func guardInventory(ai []inventoryItem, items []splitItem) []inventoryItem {
	byNum := map[string]inventoryItem{}
	for _, e := range ai {
		byNum[e.QuestionNumber.String()] = e
	}
	local := localInventory(items)
	out := make([]inventoryItem, zero, len(items))
	for i, it := range items {
		e, ok := byNum[it.Number]
		if !ok || (e.State != "answered" && e.State != "objected" && e.State != "blank") {
			out = append(out, local[i])
			continue
		}
		if e.State == "blank" && strings.TrimSpace(it.Answer) != "" && e.Objection == nil {
			e.State = local[i].State
		}
		e.QuestionNumber = flexString(it.Number)
		out = append(out, e)
	}
	return out
}

// nameKey compares names without case or punctuation ("Inc" and "Inc." match).
func nameKey(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// mergePeople adds the rule-found organizations the model missed.
func mergePeople(ai, rule []foundPerson) []foundPerson {
	seen := map[string]bool{}
	var out []foundPerson
	for _, p := range ai {
		name := strings.TrimSpace(p.Name)
		if name == "" || seen[nameKey(name)] {
			continue
		}
		if p.Kind != "organization" {
			p.Kind = "person"
		}
		p.Name = name
		seen[nameKey(name)] = true
		out = append(out, p)
	}
	for _, p := range rule {
		if !seen[nameKey(p.Name)] {
			seen[nameKey(p.Name)] = true
			out = append(out, p)
		}
	}
	return out
}

type foundPerson struct {
	Name     string     `json:"name"`
	Kind     string     `json:"kind"`
	Role     string     `json:"role_hint"`
	Context  string     `json:"quote"`
	Contact  string     `json:"contact"`
	Question flexString `json:"question_number"`
}

var orgRe = regexp.MustCompile(`\b((?:[A-Z][A-Za-z&'.\-]*\s+){0,6}[A-Z][A-Za-z&'.\-]*,?\s+(?:LLC|L\.L\.C\.|Inc\.?|Corporation|Corp\.|Company|Co\.|LLP|P\.C\.|Bank|Labs?))\b`)

// findPeople finds organizations by their legal-entity endings (the rule-based floor).
func findPeople(md string) []foundPerson {
	var out []foundPerson
	seen := map[string]bool{}
	for _, line := range strings.Split(md, "\n") {
		l := strings.TrimSpace(line)
		for _, m := range orgRe.FindAllStringSubmatch(l, -1) {
			name := strings.TrimSpace(strings.TrimSuffix(m[one], ","))
			if name == "" || seen[nameKey(name)] {
				continue
			}
			seen[nameKey(name)] = true
			out = append(out, foundPerson{Name: name, Kind: "organization", Context: l})
		}
	}
	return out
}

// findAdmissions is the rule-based floor of the admissions pass: lines that admit.
func findAdmissions(md string) []admission {
	var out []admission
	for _, line := range strings.Split(md, "\n") {
		l := strings.ToLower(line)
		if (strings.Contains(l, "admit") || strings.Contains(l, "admitted")) && !strings.Contains(l, "deny") && !strings.Contains(l, "request for admission") && !strings.HasPrefix(strings.TrimSpace(l), "request") {
			out = append(out, admission{Quote: strings.TrimSpace(line), Fact: strings.TrimSpace(line)})
		}
	}
	return out
}

func (s *Server) savePass(ctx context.Context, setID, pass, status string, result map[string]any, errMsg string) error {
	raw, _ := json.Marshal(result)
	now := s.now()
	var finished any
	if status == "done" || status == "failed" {
		finished = now
	}
	_, err := s.c.DB.ExecContext(ctx, `
INSERT INTO analyses (id, set_id, pass, status, result, error_message, started_at, finished_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
ON CONFLICT (set_id, pass) DO UPDATE SET status = EXCLUDED.status, result = EXCLUDED.result,
  error_message = EXCLUDED.error_message, finished_at = EXCLUDED.finished_at`,
		s.id(), setID, pass, status, raw, errMsg, now, finished)
	return err
}

var _ = time.Time{}
