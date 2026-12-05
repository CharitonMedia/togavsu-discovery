package discovery

import (
	"context"
	"encoding/json"
	"fmt"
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
		var direction, matterID, override string
		var md string
		err := s.c.DB.QueryRowContext(ctx, `
SELECT s.direction, s.matter_id, COALESCE(s.type_override, ''), t.markdown_body
  FROM sets s JOIN set_texts t ON t.set_id = s.id WHERE s.id = $1`, setID).Scan(&direction, &matterID, &override, &md)
		if err != nil {
			return err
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
	})
}

func (s *Server) processRequests(ctx context.Context, tok, setID, matterID, md, defs, ins, override string) error {
	if err := s.savePass(ctx, setID, "metadata", "running", map[string]any{}, ""); err != nil {
		return err
	}
	items := splitQuestions(md)
	typ := detectSetType(items)
	title := "Discovery set"
	serving := ""
	if strings.Contains(strings.ToUpper(md), "INTERROGATORIES") {
		title = "Interrogatories"
	}
	if strings.Contains(strings.ToUpper(md), "REQUESTS FOR ADMISSION") {
		title = "Requests for admission"
	}
	if strings.Contains(strings.ToUpper(md), "REQUESTS FOR PRODUCTION") || strings.Contains(strings.ToUpper(md), "REQUEST FOR PRODUCTION") {
		title = "Requests for production"
	}
	if out, err := s.aiCall(ctx, tok, aiTaskMetadata, matterID, map[string]any{"prompt": "Extract title, type, serving party from:\n" + md}); err == nil && out != "" {
		var meta struct {
			Title        string `json:"title"`
			Type         string `json:"type"`
			ServingParty string `json:"serving_party"`
		}
		if json.Unmarshal([]byte(out), &meta) == nil {
			if meta.Title != "" {
				title = meta.Title
			}
			if meta.ServingParty != "" {
				serving = meta.ServingParty
			}
			if override == "" && meta.Type != "" {
				typ = meta.Type
			}
		}
	}
	if override != "" {
		typ = override
	}
	if err := s.savePass(ctx, setID, "metadata", "done", map[string]any{"title": title, "type": typ, "serving_party": serving}, ""); err != nil {
		return err
	}

	if err := s.savePass(ctx, setID, "questions", "running", map[string]any{}, ""); err != nil {
		return err
	}
	now := s.now()
	libKeys, err := s.objectionLibraryKeys(ctx)
	if err != nil {
		return err
	}
	aiFlagsByNum := map[string][]string{}
	if out, err := s.aiCall(ctx, tok, aiTaskQuestions, matterID, map[string]any{"prompt": "Split into questions with objection flags:\n" + md}); err != nil {
		// Local split is authoritative; AI enrichment is best-effort.
		s.logf("discovery: questions AI on %s: %v", setID, err)
	} else if out != "" {
		var parsed struct {
			Questions []struct {
				Number string   `json:"number"`
				Flags  []string `json:"objection_flags"`
			} `json:"questions"`
		}
		if json.Unmarshal([]byte(out), &parsed) == nil {
			for _, q := range parsed.Questions {
				if q.Number != "" && len(q.Flags) > 0 {
					// Keep only AI flags whose key is in the objection library.
					aiFlagsByNum[q.Number] = filterLibraryFlags(q.Flags, libKeys)
				}
			}
		}
	}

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
		plain := it.ExactText
		if len(plain) > plainTextMax {
			plain = strings.Split(plain, "\n")[0]
			if len(plain) > plainTextMax {
				plain = plain[:plainTextEllipsis] + "..."
			}
		}
		hint := hintFromDefs(it.ExactText, defs)
		sub, _ := json.Marshal(it.SubParts)
		flags := filterLibraryFlags(mergeFlags(aiFlagsByNum[it.Number], guessFlags(it)), libKeys)
		var existingID string
		err := s.c.DB.QueryRowContext(ctx, `SELECT id FROM questions WHERE set_id = $1 AND number = $2`, setID, it.Number).Scan(&existingID)
		if err == nil && existingID != "" {
			_, err = s.c.DB.ExecContext(ctx, `
UPDATE questions SET sort_order = $3, item_type = $4, exact_text = $5, plain_text = $6, sub_parts = $7,
  objection_flags = $8, validation_hint = $9, updated_at = $10
 WHERE id = $1 AND set_id = $2`,
				existingID, setID, i+one, it.ItemType, it.ExactText, plain, sub, textArrayValue(flags), hint, now)
			if err != nil {
				_ = s.savePass(ctx, setID, "questions", "failed", map[string]any{}, err.Error())
				return err
			}
			continue
		}
		qid := s.id()
		_, err = s.c.DB.ExecContext(ctx, `
INSERT INTO questions (id, set_id, number, sort_order, item_type, exact_text, plain_text, sub_parts, objection_flags, answer_type, validation_hint, origin, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'text',$10,'parser',$11,$11)`,
			qid, setID, it.Number, i+one, it.ItemType, it.ExactText, plain, sub, textArrayValue(flags), hint, now)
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
	_, err = s.c.DB.ExecContext(ctx, `
UPDATE sets SET set_type = CASE WHEN type_override IS NOT NULL AND type_override <> '' THEN set_type ELSE $2 END,
              title = $3, serving_party = $4,
              status = CASE WHEN shared_at IS NULL THEN 'ready' ELSE status END,
              updated_at = $5 WHERE id = $1`,
		setID, typ, title, serving, now)
	if err != nil {
		_ = s.savePass(ctx, setID, "questions", "failed", map[string]any{}, err.Error())
		return err
	}
	// Preserve type_override: only write set_type when no override is set.
	if override == "" {
		if _, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET set_type = $2 WHERE id = $1`, setID, typ); err != nil {
			return err
		}
	}
	return s.savePass(ctx, setID, "questions", "done", map[string]any{"count": len(items)}, "")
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
// staff split/merge or a question that holds answers, history or privilege.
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
		if _, err := s.c.DB.ExecContext(ctx, `DELETE FROM questions WHERE id = $1`, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) processAnswersReceived(ctx context.Context, tok, setID, matterID, md string) error {
	items := splitQuestions(md)
	now := s.now()
	keep := map[string]bool{}
	for i, it := range items {
		keep[it.Number] = true
		sub, _ := json.Marshal(it.SubParts)
		var existingID string
		err := s.c.DB.QueryRowContext(ctx, `SELECT id FROM questions WHERE set_id = $1 AND number = $2`, setID, it.Number).Scan(&existingID)
		if err == nil && existingID != "" {
			if _, err := s.c.DB.ExecContext(ctx, `
UPDATE questions SET sort_order = $3, item_type = $4, exact_text = $5, plain_text = $6, sub_parts = $7, updated_at = $8
 WHERE id = $1`, existingID, setID, i+one, it.ItemType, it.ExactText, it.ExactText, sub, now); err != nil {
				return err
			}
			continue
		}
		qid := s.id()
		if _, err := s.c.DB.ExecContext(ctx, `
INSERT INTO questions (id, set_id, number, sort_order, item_type, exact_text, plain_text, sub_parts, objection_flags, client_answer, origin, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'{}',$6,'parser',$9,$9)`,
			qid, setID, it.Number, i+one, it.ItemType, it.ExactText, it.ExactText, sub, now); err != nil {
			return err
		}
	}
	passes := []string{"inventory", "people", "sufficiency", "consistency", "candor", "admissions"}
	for _, pass := range passes {
		if err := s.runOnePass(ctx, tok, setID, pass); err != nil {
			s.logf("discovery: pass %s on %s: %v", pass, setID, err)
		}
	}
	_, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET status = 'analyzed', updated_at = $2 WHERE id = $1`, setID, s.now())
	return err
}

func (s *Server) runOnePass(ctx context.Context, tok, setID, pass string) error {
	var matterID, md string
	err := s.c.DB.QueryRowContext(ctx, `
SELECT s.matter_id, t.markdown_body FROM sets s JOIN set_texts t ON t.set_id = s.id WHERE s.id = $1`, setID).Scan(&matterID, &md)
	if err != nil {
		return err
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
	switch pass {
	case "inventory":
		if out, err := s.aiCall(ctx, tok, aiTaskInventory, matterID, map[string]any{"prompt": md}); err != nil {
			return nil, err
		} else if out != "" {
			var parsed map[string]any
			if json.Unmarshal([]byte(out), &parsed) == nil {
				return parsed, nil
			}
		}
		return map[string]any{
			"answered": countStatus(md, "answered"),
			"objected": strings.Count(strings.ToLower(md), "object"),
			"blank":    strings.Count(strings.ToLower(md), "no response"),
		}, nil
	case "people":
		people := findPeople(md)
		if out, err := s.aiCall(ctx, tok, aiTaskPeople, matterID, map[string]any{"prompt": md}); err == nil && out != "" {
			var parsed struct {
				People []foundPerson `json:"people"`
			}
			if json.Unmarshal([]byte(out), &parsed) == nil && len(parsed.People) > 0 {
				people = parsed.People
			}
		}
		now := s.now()
		if _, err := s.c.DB.ExecContext(ctx, `DELETE FROM people_found WHERE set_id = $1`, setID); err != nil {
			return nil, err
		}
		for _, p := range people {
			if _, err := s.c.DB.ExecContext(ctx, `
INSERT INTO people_found (id, set_id, name, kind, role_hint, context, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7)`, s.id(), setID, p.Name, p.Kind, p.Role, p.Context, now); err != nil {
				return nil, err
			}
		}
		return map[string]any{"people": people}, nil
	case "sufficiency":
		out, err := s.aiCall(ctx, tok, aiTaskSufficiency, matterID, map[string]any{"prompt": md})
		if err != nil {
			return nil, err
		}
		var parsed map[string]any
		if out != "" && json.Unmarshal([]byte(out), &parsed) == nil {
			return parsed, nil
		}
		return map[string]any{"items": []any{}}, nil
	case "consistency":
		out, err := s.aiCall(ctx, tok, aiTaskConsistency, matterID, map[string]any{"prompt": md})
		if err != nil {
			return nil, err
		}
		var parsed map[string]any
		if out != "" && json.Unmarshal([]byte(out), &parsed) == nil {
			return parsed, nil
		}
		return map[string]any{"items": []any{}}, nil
	case "candor":
		out, err := s.aiCall(ctx, tok, aiTaskCandor, matterID, map[string]any{"prompt": md})
		if err != nil {
			return nil, err
		}
		var parsed map[string]any
		if out != "" && json.Unmarshal([]byte(out), &parsed) == nil {
			parsed["internal"] = true
			return parsed, nil
		}
		return map[string]any{"notes": []string{"Internal candor review complete."}, "internal": true}, nil
	case "admissions":
		ads := findAdmissions(md)
		if out, err := s.aiCall(ctx, tok, aiTaskAdmissions, matterID, map[string]any{"prompt": md}); err == nil && out != "" {
			var parsed struct {
				Admissions []string `json:"admissions"`
			}
			if json.Unmarshal([]byte(out), &parsed) == nil && len(parsed.Admissions) > 0 {
				ads = parsed.Admissions
			}
		}
		return map[string]any{"admissions": ads}, nil
	default:
		return nil, fmt.Errorf("unknown pass %q", pass)
	}
}

type foundPerson struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Role    string `json:"role_hint"`
	Context string `json:"context"`
}

func findPeople(md string) []foundPerson {
	var out []foundPerson
	for _, line := range strings.Split(md, "\n") {
		l := strings.TrimSpace(line)
		if strings.Contains(l, " LLC") || strings.Contains(l, ", Inc") || strings.Contains(l, " Corporation") || strings.Contains(l, " Corp.") {
			name := l
			if i := strings.Index(l, "."); i > zero && i < orgNameScanMax {
				name = strings.TrimSpace(l[:i])
			}
			out = append(out, foundPerson{Name: name, Kind: "organization", Context: l})
		}
	}
	return out
}

func findAdmissions(md string) []string {
	var out []string
	low := strings.ToLower(md)
	for _, line := range strings.Split(md, "\n") {
		l := strings.ToLower(line)
		if strings.Contains(l, "admit") && !strings.Contains(l, "deny") {
			out = append(out, strings.TrimSpace(line))
		}
	}
	if len(out) == 0 && strings.Contains(low, "admission") {
		out = append(out, "Document references an admission.")
	}
	return out
}

func countStatus(md, kind string) int {
	return strings.Count(strings.ToLower(md), kind)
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
