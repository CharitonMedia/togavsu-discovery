package discovery

import (
	"context"
	"database/sql"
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
	f, err := s.publishMatterFile(ctx, v.Token, set.MatterID, name, docxMedia, body, false)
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
		for _, sp := range sups {
			text := ""
			if sp.FirmText != nil {
				text = strings.TrimSpace(*sp.FirmText)
			}
			if text == "" {
				text = strings.TrimSpace(sp.Text)
			}
			if produced := filesProduced(sp.Files); produced != "" {
				text = strings.TrimSpace(text + "\n" + produced)
			}
			byQ[sp.QuestionID] = append(byQ[sp.QuestionID], text)
		}
		if len(byQ) == zero {
			return nil, errNoSupplements
		}
		for _, q := range set.Questions {
			texts, ok := byQ[q.ID]
			if !ok {
				continue
			}
			bodyParts = append(bodyParts, "QUESTION "+q.Number+":", q.ExactText, "SUPPLEMENTAL ANSWER:", strings.Join(texts, "\n\n"), "")
		}
	} else {
		logNum, claims, err := s.setPrivilegeLog(ctx, tok, set)
		if err != nil {
			return nil, err
		}
		claimed := map[string]bool{}
		for _, c := range claims {
			claimed[c.QuestionID] = true
		}
		for _, q := range set.Questions {
			bodyParts = append(bodyParts, "QUESTION "+q.Number+":")
			bodyParts = append(bodyParts, q.ExactText)
			ans := s.latestFirmAnswer(ctx, q.ID)
			if ans == "" {
				ans = q.ClientAnswer
				if q.NotApplicableReason != "" {
					ans = "Not applicable: " + q.NotApplicableReason
				}
			}
			if !noObjections && q.ObjectionText != "" {
				bodyParts = append(bodyParts, q.ObjectionText)
				bodyParts = append(bodyParts, "Subject to and without waiving the foregoing objection, "+role+" states:")
			}
			if strings.TrimSpace(ans) == "" {
				// An upload-only answer lists the documents produced.
				files, err := s.answerFiles(ctx, q.ID)
				if err != nil {
					return nil, err
				}
				ans = filesProduced(files)
			}
			if strings.TrimSpace(ans) == "" {
				ans = "[No answer provided.]"
			}
			bodyParts = append(bodyParts, ans)
			if claimed[q.ID] {
				noun := "request"
				if q.ItemType == "interrogatory" {
					noun = "interrogatory"
				}
				bodyParts = append(bodyParts, "Information responsive to this "+noun+" is withheld under a claim of privilege; see Exhibit "+logNum+", Privilege Log.")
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
	heading := "Answers and Responses"
	kinds := []string{"response"}
	if supplemental {
		heading = "Supplemental Answers and Responses"
		kinds = []string{"supplemental", "response"}
	}
	vals, c, err := s.mergeValues(ctx, tok, m, role)
	if err != nil {
		return nil, err
	}
	vals["title"], vals["heading"], vals["role"] = set.Title, heading, role
	vals["opposing_role"] = opposingRoleOr(role)
	vals["discovery"] = discoveryWords(set.EffectiveType())
	vals["signature"] = "Attorney for " + role
	tmpl, err := s.firstTemplate(ctx, tok, kinds)
	if isTemplateMissing(err) {
		// No firm template: Discovery's plain layout, which is formatting only.
		return plainResponseDOCX(c, vals, bodyParts, exhibit), nil
	}
	if err != nil {
		return nil, err
	}
	if supplemental && tmpl.Kind == "response" && !tmpl.hasField("heading") {
		// Falling back to a responses template without {{heading}}: identify the document
		// as supplemental above the answers so it is not mislabeled as the original.
		bodyParts = append([]string{"SUPPLEMENTAL ANSWERS AND RESPONSES", ""}, bodyParts...)
	}
	vals["body"] = strings.Join(bodyParts, "\n")
	out, _, err := tmpl.render(vals, map[string]string{"caption": c.XML()}, exhibit)
	return out, err
}

// firstTemplate is the first of kinds the firm has loaded.
func (s *Server) firstTemplate(ctx context.Context, tok string, kinds []string) (templateBody, error) {
	var err error
	for _, k := range kinds {
		var t templateBody
		t, err = s.loadTemplate(ctx, tok, k)
		if !isTemplateMissing(err) {
			return t, err
		}
	}
	return templateBody{}, err
}

// opposingRoleOr is the other side's role, or the blank the attorney fills.
func opposingRoleOr(role string) string {
	if o := opposingRole(role); o != "" {
		return o
	}
	return blankOpposing
}

// activeTemplateFileID is the library file of the firm's active template of kind, or ""
// when none is loaded. The answers received page reads the same lookup to decide
// whether the letter and motion buttons show.
func (s *Server) activeTemplateFileID(ctx context.Context, kind string) (string, error) {
	var fileID string
	err := s.c.DB.QueryRowContext(ctx, `
SELECT file_id FROM templates WHERE kind = $1 AND active AND origin = 'firm'
 ORDER BY updated_at DESC LIMIT 1`, kind).Scan(&fileID)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return fileID, err
}

// libraryTemplateText loads the firm's template of kind as text: a DOCX template's text,
// or a text template as written. There is no fallback to text Discovery wrote: with no
// firm template it refuses with the line to finish on the Setup screen.
func (s *Server) libraryTemplateText(ctx context.Context, tok, kind string) (string, error) {
	t, err := s.loadTemplate(ctx, tok, kind)
	if err != nil {
		return "", err
	}
	if t.DOCX != nil {
		return docxPlainText(t.DOCX), nil
	}
	return t.Text, nil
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
	body, _, err := s.motionOrLetterDoc(ctx, v.Token, set, m, "motion")
	if err != nil {
		s.fail(w, r, err)
		return
	}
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
	body, _, err := s.motionOrLetterDoc(ctx, v.Token, set, m, "letter")
	if err != nil {
		s.fail(w, r, err)
		return
	}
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
