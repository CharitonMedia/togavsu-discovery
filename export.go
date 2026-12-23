package discovery

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
)

func (s *Server) exportResponse(w http.ResponseWriter, r *http.Request, v viewer) {
	s.exportAnswers(w, r, v, false)
}

// exportSupplemental is the Supplemental Answers DOCX: only questions with client
// supplements, each with the firm's reviewed version or else the client's.
func (s *Server) exportSupplemental(w http.ResponseWriter, r *http.Request, v viewer) {
	s.exportAnswers(w, r, v, true)
}

func (s *Server) exportAnswers(w http.ResponseWriter, r *http.Request, v viewer, supplemental bool) {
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
	noObjections := false
	if !supplemental {
		noObjections, err = s.noObjections(ctx, set.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
	}
	body, err := s.buildResponseDOCX(ctx, v.Token, set, m, role, supplemental, noObjections)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name := set.Title + "-responses.docx"
	if supplemental {
		name = set.Title + "-supplemental-answers.docx"
	}
	// Staff and attorneys have the same access (PRD-2 section 1): the export is a draft
	// every firm user can open, never attorney-only.
	f, err := s.publishMatterFile(ctx, v.Token, set.MatterID, name, docxMedia, body, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The export is the set's working copy: edits to it in the editor flow back.
	kind := copyResponse
	if supplemental {
		kind = copySupplemental
	}
	wc, err := s.trackWorkingCopy(ctx, v.Token, set, f.ID, kind, v.UserID, body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Export does not mark the set served; serving is POST .../serve.
	s.done(w, r, http.StatusCreated, map[string]any{"file_id": f.ID, "party_role": role, "working_copy_id": wc.ID, "kind": kind})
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
{{role}}'s {{heading}}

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

var errNoSupplements = &inputError{Status: http.StatusConflict, Code: "no_supplements",
	Msg: "This set has no client supplements to export."}

func (s *Server) buildResponseDOCX(ctx context.Context, tok string, set setRow, m coreMatter, role string, supplemental, noObjections bool) ([]byte, error) {
	var bodyParts, exhibit []string
	if supplemental {
		sups, err := s.loadSupplements(ctx, set.ID, true)
		if err != nil {
			return nil, err
		}
		byQ := map[string][]string{}
		byQFiles := map[string][]string{}
		hasQ := map[string]bool{}
		for _, sp := range sups {
			hasQ[sp.QuestionID] = true
			text := ""
			if sp.FirmText != nil {
				text = strings.TrimSpace(*sp.FirmText)
			} else {
				text = strings.TrimSpace(sp.Text)
			}
			if text != "" {
				byQ[sp.QuestionID] = append(byQ[sp.QuestionID], text)
			}
			if produced := filesProduced(sp.Files); produced != "" {
				byQFiles[sp.QuestionID] = append(byQFiles[sp.QuestionID], produced)
			}
		}
		if len(hasQ) == zero {
			return nil, errNoSupplements
		}
		for _, q := range set.Questions {
			if !hasQ[q.ID] {
				continue
			}
			// Keep the editable supplemental text inside the bookmark (an empty bookmarked
			// paragraph for upload-only supplements so staff can add text in the editor)
			// and any generated produced-files line outside it.
			bodyParts = append(bodyParts, "QUESTION "+q.Number+":", q.ExactText, "SUPPLEMENTAL ANSWER:", markAnswer(q.Number, strings.Join(byQ[q.ID], "\n\n")))
			for _, produced := range byQFiles[q.ID] {
				bodyParts = append(bodyParts, produced)
			}
			bodyParts = append(bodyParts, "")
		}
	} else {
		logNum, claims, err := s.setPrivilegeLog(ctx, tok, set)
		if err != nil {
			return nil, err
		}
		items, err := s.responseItems(ctx, set, role, logNum, claims, noObjections)
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			bodyParts = append(bodyParts, "QUESTION "+it.Number+":", it.Exact)
			if it.Objection != "" {
				bodyParts = append(bodyParts, it.Objection, it.SubjectTo)
			}
			// Each answer carries a bookmark named for its request number, so an edit
			// to the working copy flows back to the right firm answer.
			bodyParts = append(bodyParts, markAnswer(it.Number, it.Answer))
			if it.Withheld != "" {
				bodyParts = append(bodyParts, it.Withheld)
			}
			bodyParts = append(bodyParts, "")
		}
		if len(claims) > zero {
			// The privilege log follows the signature as the matter's next exhibit, never
			// a fixed "Exhibit A".
			exhibit = append(exhibit, "", "EXHIBIT "+logNum+": PRIVILEGE LOG", "")
			for _, c := range claims {
				line := "Question " + c.Number + ": " + strings.TrimSpace(c.Description)
				if b := strings.TrimSpace(c.Basis); b != "" {
					line += " Basis: " + b + "."
				}
				exhibit = append(exhibit, line)
			}
		}
	}
	tmpl, err := s.libraryTemplateText(ctx, tok, "response")
	if err != nil {
		return nil, err
	}
	heading := "Answers and Responses"
	if supplemental {
		heading = "Supplemental Answers and Responses"
		if !strings.Contains(tmpl, "{{heading}}") {
			// A firm template from before the heading field: say so above the answers.
			bodyParts = append([]string{"SUPPLEMENTAL ANSWERS AND RESPONSES", ""}, bodyParts...)
		}
	}
	body := strings.Join(bodyParts, "\n")
	filled := strings.NewReplacer(
		"{{court}}", strings.TrimSpace(m.Court),
		"{{case_number}}", m.CaseNumber,
		"{{matter}}", m.Name,
		"{{title}}", set.Title,
		"{{role}}", role,
		"{{heading}}", heading,
		"{{signature}}", "Attorney for "+role,
	).Replace(tmpl)
	filled = strings.ReplaceAll(filled, "{{body}}", body)
	return buildMarkedDOCX(append(strings.Split(filled, "\n"), exhibit...)), nil
}

// responseItem is one request as the response states it.
type responseItem struct {
	QuestionID string `json:"question_id"`
	Number     string `json:"number"`
	ItemType   string `json:"item_type"`
	Exact      string `json:"exact_text"`
	Objection  string `json:"objection_text,omitempty"`
	SubjectTo  string `json:"subject_to,omitempty"`
	Answer     string `json:"answer"`
	// Source says where the answer came from: firm (the firm answer), client (the
	// client's answer), not_applicable, files (the documents produced) or none.
	Source   string `json:"source"`
	Withheld string `json:"withheld,omitempty"`
}

// responseItems is what the response says for each request: the firm answer over the
// client's, a Not applicable reason, or the documents produced; the objection text and
// the subject-to line before it unless the set has no objections; and the privilege
// line. logNum is the privilege log's exhibit number, or empty for a preview.
func (s *Server) responseItems(ctx context.Context, set setRow, role, logNum string, claims []setClaim, noObjections bool) ([]responseItem, error) {
	claimed := map[string]bool{}
	for _, c := range claims {
		claimed[c.QuestionID] = true
	}
	if role == "" {
		role = "the responding party"
	}
	out := make([]responseItem, zero, len(set.Questions))
	for _, q := range set.Questions {
		it := responseItem{QuestionID: q.ID, Number: q.Number, ItemType: q.ItemType, Exact: q.ExactText}
		if q.ObjectionText != "" && !noObjections {
			it.Objection = q.ObjectionText
			it.SubjectTo = "Subject to and without waiving the foregoing objection, " + role + " states:"
		}
		if firmAns, hasFirm := s.latestFirmAnswerRecord(ctx, q.ID); hasFirm {
			it.Answer, it.Source = firmAns, "firm"
		} else {
			if reason := strings.TrimSpace(q.NotApplicableReason); reason != "" {
				it.Answer, it.Source = "Not applicable: "+reason, "not_applicable"
			} else {
				it.Answer, it.Source = q.ClientAnswer, "client"
			}
			if strings.TrimSpace(it.Answer) == "" && q.ID != "" {
				// An upload-only answer lists the documents produced.
				files, err := s.answerFiles(ctx, q.ID)
				if err != nil {
					return nil, err
				}
				it.Answer, it.Source = filesProduced(files), "files"
			}
			if strings.TrimSpace(it.Answer) == "" {
				it.Answer, it.Source = noAnswerText, "none"
			}
		}
		if claimed[q.ID] {
			noun := "request"
			if q.ItemType == "interrogatory" {
				noun = "interrogatory"
			}
			see := "the privilege log"
			if logNum != "" {
				see = "Exhibit " + logNum + ", Privilege Log"
			}
			it.Withheld = "Information responsive to this " + noun + " is withheld under a claim of privilege; see " + see + "."
		}
		out = append(out, it)
	}
	return out, nil
}

// noAnswerText stands where a request has no answer at all.
const noAnswerText = "[No answer provided.]"

// libraryTemplateText loads an active firm template of the given kind from the core
// document library. There is no silent fallback: if the library file cannot be
// published or downloaded, export fails. Tests without a core set Config.TemplateText.
func (s *Server) libraryTemplateText(ctx context.Context, tok, kind string) (string, error) {
	if s.c.TemplateText != nil {
		return s.c.TemplateText(kind)
	}
	fileID, err := s.activeTemplateFileID(ctx, kind)
	if err != nil {
		return "", err
	}
	if fileID == "" {
		f, err := s.ensureLibraryTemplate(ctx, tok, kind)
		if err != nil {
			return "", fmt.Errorf("discovery: could not publish the %s template to the firm library: %w", kind, err)
		}
		fileID = f.ID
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

// activeTemplateFileID is the library file of the firm's active template of kind, or ""
// when none is loaded. The answers received page reads the same lookup to decide
// whether the letter and motion buttons show.
func (s *Server) activeTemplateFileID(ctx context.Context, kind string) (string, error) {
	var fileID string
	err := s.c.DB.QueryRowContext(ctx, `
SELECT file_id FROM templates WHERE kind = $1 AND active
 ORDER BY updated_at DESC LIMIT 1`, kind).Scan(&fileID)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return fileID, err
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

func (s *Server) latestFirmAnswerRecord(ctx context.Context, qid string) (string, bool) {
	var ans string
	err := s.c.DB.QueryRowContext(ctx, `SELECT answer_text FROM firm_answers WHERE question_id = $1 ORDER BY version_number DESC LIMIT 1`, qid).Scan(&ans)
	if err != nil {
		return "", false
	}
	return ans, true
}

func (s *Server) latestFirmAnswer(ctx context.Context, qid string) string {
	ans, _ := s.latestFirmAnswerRecord(ctx, qid)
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
	f, err := s.publishMatterFile(ctx, v.Token, set.MatterID, set.Title+"-motion-to-compel.docx", docxMedia, body, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.doneMessage(w, r, http.StatusCreated, map[string]any{"file_id": f.ID}, "The motion to compel is on the matter as a draft Word file.")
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
	f, err := s.publishMatterFile(ctx, v.Token, set.MatterID, set.Title+"-golden-rule-letter.docx", docxMedia, body, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.doneMessage(w, r, http.StatusCreated, map[string]any{"file_id": f.ID}, "The Golden Rule letter is on the matter as a draft Word file.")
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
