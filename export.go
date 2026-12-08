package discovery

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
)

func (s *Server) exportResponse(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m, err := s.requireMatter(ctx, v.Token, set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	role := set.PartyRole
	if role == "" {
		role = partyRoleFromPosition(m.ClientPosition)
	}
	if role == "" {
		if !set.ClientPositionAsked {
			if _, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET client_position_asked = true, updated_at = $2 WHERE id = $1`, set.ID, s.now()); err != nil {
				s.c.Log.Printf("discovery: client_position_asked: %v", err)
			}
		}
		s.fail(w, r, &inputError{Status: http.StatusUnprocessableEntity, Code: "needs_client_position",
			Msg: "Choose the party's role for the caption (petitioner/plaintiff or respondent/defendant)."})
		return
	}
	if role != "" {
		if _, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET party_role = $2, updated_at = $3 WHERE id = $1`, set.ID, role, s.now()); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	body, err := s.buildResponseDOCX(ctx, v.Token, set, m, role)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f, err := s.publishMatterFile(ctx, v.Token, set.MatterID, set.Title+"-responses.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", body, true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Export does not mark the set served; serving is POST .../serve.
	s.done(w, r, http.StatusCreated, map[string]any{"file_id": f.ID, "party_role": role})
}

func partyRoleFromPosition(cp string) string {
	switch strings.ToLower(strings.TrimSpace(cp)) {
	case "petitioner":
		return "Petitioner"
	case "plaintiff":
		return "Plaintiff"
	case "respondent":
		return "Respondent"
	case "defendant":
		return "Defendant"
	default:
		return ""
	}
}

// defaultResponseTemplate is the shipped firm-editable response template body (placeholders
// only; no firm identity). Stored as a core library file referenced from templates.
const defaultResponseTemplate = `IN THE CIRCUIT COURT OF {{court}}
Case No. {{case_number}}
{{matter}}
{{title}}
{{role}}'s Answers and Responses

{{body}}

Respectfully submitted,

_________________________________
Attorney for {{role}}

CERTIFICATE OF SERVICE
I certify that a copy of the foregoing was served on all counsel of record.`

// defaultMotionTemplate is the shipped motion-to-compel library file. It states the
// Rule 56.01(b)(1) relevance and proportionality standard; rule citations stay fields
// the attorney confirms. {{body}} is Count I and Count II built from the passes.
const defaultMotionTemplate = `IN THE CIRCUIT COURT OF {{court}}
Case No. {{case_number}}
{{matter}}

{{role}}'s Motion to Compel Discovery

{{role}} moves the Court for an order compelling {{opposing_role}} to serve full and complete answers to {{title}}. In support, {{role}} states:

Under Missouri Rule 56.01(b)(1), parties may obtain discovery regarding any matter, not privileged, that is relevant to any party's claim or defense and proportional to the needs of the case. [Confirm rule citations before filing: Rule 56.01(b)(1); Rule 57.01; Rule 58.01; Rule 59.01; Rule 61.01.]

{{role}} conferred in good faith with counsel for {{opposing_role}} before filing this motion. [Confirm the dates of the Golden Rule letter and any conference.]

{{body}}

WHEREFORE, {{role}} asks the Court to overrule {{opposing_role}}'s objections, to compel full and complete answers within a time the Court sets, and for such other relief as the Court finds just.

Respectfully submitted,

_________________________________
Attorney for {{role}}

CERTIFICATE OF SERVICE
I certify that a copy of the foregoing was served on all counsel of record.`

// defaultLetterTemplate is the shipped Golden Rule letter library file, addressed to the
// matter's opposing counsel party. {{body}} lists the unanswered and incomplete items.
const defaultLetterTemplate = `{{date}}

{{via}}

{{recipient}}

Re: {{matter}}
Case No. {{case_number}}
{{title}}

Dear {{salutation}}:

I write in a good faith effort to resolve, without the Court's help, the following problems with {{opposing_role}}'s answers to {{title}}. Each item below was either not answered or answered incompletely:

{{body}}
Please serve complete answers within [number] days of the date of this letter. If you would like to talk about any of these items, please call me.

Sincerely,

_________________________________
Attorney for {{role}}`

func (s *Server) buildResponseDOCX(ctx context.Context, tok string, set setRow, m coreMatter, role string) ([]byte, error) {
	tmpl, err := s.libraryTemplateText(ctx, tok, "response")
	if err != nil {
		return nil, err
	}
	var bodyParts []string
	for _, q := range set.Questions {
		bodyParts = append(bodyParts, "QUESTION "+q.Number+":")
		bodyParts = append(bodyParts, q.ExactText)
		firm := s.latestFirmAnswer(ctx, q.ID)
		ans := firm
		if ans == "" {
			ans = q.ClientAnswer
		}
		if q.ObjectionText != "" {
			bodyParts = append(bodyParts, q.ObjectionText)
			bodyParts = append(bodyParts, "Subject to and without waiving the foregoing objection, "+role+" states:")
		}
		if strings.TrimSpace(ans) == "" {
			bodyParts = append(bodyParts, "[Documents produced.]")
		} else {
			bodyParts = append(bodyParts, ans)
		}
		bodyParts = append(bodyParts, "")
	}
	body := strings.Join(bodyParts, "\n")
	filled := tmpl
	filled = strings.ReplaceAll(filled, "{{court}}", strings.TrimSpace(m.Court))
	filled = strings.ReplaceAll(filled, "{{case_number}}", m.CaseNumber)
	filled = strings.ReplaceAll(filled, "{{matter}}", m.Name)
	filled = strings.ReplaceAll(filled, "{{title}}", set.Title)
	filled = strings.ReplaceAll(filled, "{{role}}", role)
	filled = strings.ReplaceAll(filled, "{{body}}", body)
	filled = strings.ReplaceAll(filled, "{{signature}}", "Attorney for "+role)
	return buildDOCX(strings.Split(filled, "\n")), nil
}

// libraryTemplateText loads an active firm template of the given kind from the core
// document library. There is no silent fallback: if the library file cannot be
// published or downloaded, export fails. Tests without a core set Config.TemplateText.
func (s *Server) libraryTemplateText(ctx context.Context, tok, kind string) (string, error) {
	if s.c.TemplateText != nil {
		return s.c.TemplateText(kind)
	}
	var fileID string
	err := s.c.DB.QueryRowContext(ctx, `
SELECT file_id FROM templates WHERE kind = $1 AND active
 ORDER BY updated_at DESC LIMIT 1`, kind).Scan(&fileID)
	if err == sql.ErrNoRows {
		f, err := s.ensureLibraryTemplate(ctx, tok, kind)
		if err != nil {
			return "", fmt.Errorf("discovery: could not publish the %s template to the firm library: %w", kind, err)
		}
		fileID = f.ID
	} else if err != nil {
		return "", err
	}
	b, err := s.downloadFileBytes(ctx, tok, fileID)
	if err != nil {
		return "", fmt.Errorf("discovery: could not download the %s template from the firm library: %w", kind, err)
	}
	if strings.TrimSpace(string(b)) == "" {
		return "", fmt.Errorf("discovery: the %s template in the firm library is empty", kind)
	}
	return string(b), nil
}

func (s *Server) ensureLibraryTemplate(ctx context.Context, tok, kind string) (coreFile, error) {
	var name, fileName, body string
	switch kind {
	case "response":
		name, fileName, body = "Response export", "discovery-response-template.txt", defaultResponseTemplate
	case "motion":
		name, fileName, body = "Motion to compel", "discovery-motion-template.txt", defaultMotionTemplate
	case "letter":
		name, fileName, body = "Golden Rule letter", "discovery-letter-template.txt", defaultLetterTemplate
	default:
		return coreFile{}, fmt.Errorf("discovery: unknown template kind %q", kind)
	}
	f, err := s.publishLibraryText(ctx, tok, fileName, []byte(body))
	if err != nil {
		return coreFile{}, err
	}
	_, err = s.c.DB.ExecContext(ctx, `
INSERT INTO templates (id, kind, name, file_id, active, updated_at)
VALUES ($1,$2,$3,$4,true,$5)`, s.id(), kind, name, f.ID, s.now())
	return f, err
}

// responseTemplateText is kept for callers that still ask for the response kind.
func (s *Server) responseTemplateText(ctx context.Context, tok string) (string, error) {
	return s.libraryTemplateText(ctx, tok, "response")
}

func (s *Server) latestFirmAnswer(ctx context.Context, qid string) string {
	var ans string
	err := s.c.DB.QueryRowContext(ctx, `SELECT answer_text FROM firm_answers WHERE question_id = $1 ORDER BY version_number DESC LIMIT 1`, qid).Scan(&ans)
	if err == sql.ErrNoRows {
		return ""
	}
	return ans
}

func (s *Server) draftMotion(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m, err := s.requireMatter(ctx, v.Token, set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	text, err := s.buildMotionOrLetter(ctx, v.Token, set, m, "motion")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	text = stripCandor(text)
	body := buildDOCX(strings.Split(text, "\n"))
	f, err := s.publishMatterFile(ctx, v.Token, set.MatterID, set.Title+"-motion-to-compel.docx", docxType, body, true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusCreated, map[string]any{"file_id": f.ID})
}

func (s *Server) draftLetter(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m, err := s.requireMatter(ctx, v.Token, set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	text, err := s.buildMotionOrLetter(ctx, v.Token, set, m, "letter")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	text = stripCandor(text)
	body := buildDOCX(strings.Split(text, "\n"))
	f, err := s.publishMatterFile(ctx, v.Token, set.MatterID, set.Title+"-golden-rule-letter.docx", docxType, body, true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusCreated, map[string]any{"file_id": f.ID})
}

func stripCandor(s string) string {
	lines := strings.Split(s, "\n")
	var out []string
	skip := false
	for _, line := range lines {
		low := strings.ToLower(line)
		if strings.Contains(low, "[candor]") || strings.Contains(low, "internal candor") {
			skip = true
			continue
		}
		if skip && strings.HasPrefix(line, "[") {
			skip = false
		}
		if !skip {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}
