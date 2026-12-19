package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Outputs from answers received: the analysis report, the motion to compel and the
// Golden Rule letter. Each reads the saved passes, never the candor pass.

// opposingRead is what the outputs read from a set of answers received.
type opposingRead struct {
	Items       []splitItem
	Inventory   []inventoryItem
	Sufficiency []sufficiencyItem
	HasInv      bool
	HasSuff     bool
}

// readOpposing loads the split items and the inventory and sufficiency passes. Only
// passes that finished are read, and candor is never selected.
func (s *Server) readOpposing(ctx context.Context, setID string) (opposingRead, error) {
	var out opposingRead
	items, err := s.splitItems(ctx, setID)
	if err != nil {
		return out, err
	}
	out.Items = items
	for _, pass := range []string{"inventory", "sufficiency"} {
		var raw []byte
		err := s.c.DB.QueryRowContext(ctx, `SELECT result FROM analyses WHERE set_id = $1 AND pass = $2 AND status = 'done'`, setID, pass).Scan(&raw)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return out, err
		}
		switch pass {
		case "inventory":
			var r struct {
				Items []inventoryItem `json:"items"`
			}
			if json.Unmarshal(raw, &r) == nil {
				out.Inventory, out.HasInv = r.Items, true
			}
		case "sufficiency":
			var r struct {
				Items []sufficiencyItem `json:"items"`
			}
			if json.Unmarshal(raw, &r) == nil {
				out.Sufficiency, out.HasSuff = r.Items, true
			}
		}
	}
	if out.HasInv {
		out.Inventory = guardInventory(out.Inventory, items)
	}
	return out, nil
}

var numberHeadingRe = regexp.MustCompile(`(?i)^\s*(?:INTERROGATOR(?:Y|IES)|REQUEST(?:\s+FOR\s+(?:PRODUCTION|ADMISSION))?)\s+(?:NO\.?|#|NUMBER)\s*\d+[a-z]?\s*[:.)\-]?\s*`)

// stripNumberHeading drops the "INTERROGATORY NO. 1:" lead-in; drafts print their own label.
func stripNumberHeading(text string) string {
	return strings.TrimSpace(numberHeadingRe.ReplaceAllString(text, ""))
}

type motionDeficiency struct {
	Number, Question, Summary, Completeness string
}

type motionObjection struct {
	Number, Question, Answer, Grounds, Text string
}

// motionSections builds Count I (blank or short answers that were not objected to) and
// Count II (one section per objected item).
func motionSections(a opposingRead) ([]motionDeficiency, []motionObjection) {
	q := map[string]splitItem{}
	for _, it := range a.Items {
		q[it.Number] = it
	}
	objected := map[string]bool{}
	for _, i := range a.Inventory {
		if i.Objection != nil {
			objected[i.QuestionNumber.String()] = true
		}
	}
	var defs []motionDeficiency
	seen := map[string]bool{}
	for _, i := range a.Inventory {
		n := i.QuestionNumber.String()
		if i.State != "blank" || objected[n] {
			continue
		}
		seen[n] = true
		defs = append(defs, motionDeficiency{Number: n, Question: stripNumberHeading(q[n].Question),
			Summary: "No answer was provided.", Completeness: "refused"})
	}
	for _, s := range a.Sufficiency {
		n := s.QuestionNumber.String()
		if s.MeetsCall || seen[n] || objected[n] {
			continue
		}
		seen[n] = true
		var parts []string
		if m := strings.TrimSpace(s.Missing); m != "" {
			parts = append(parts, "Missing: "+strings.TrimRight(m, ". ")+".")
		}
		if w := strings.TrimSpace(s.Why); w != "" {
			parts = append(parts, w)
		}
		defs = append(defs, motionDeficiency{Number: n, Question: stripNumberHeading(q[n].Question),
			Summary: strings.Join(parts, " "), Completeness: s.Completeness})
	}
	var objs []motionObjection
	for _, i := range a.Inventory {
		if i.Objection == nil {
			continue
		}
		n := i.QuestionNumber.String()
		objs = append(objs, motionObjection{Number: n, Question: stripNumberHeading(q[n].Question),
			Answer: strings.TrimSpace(q[n].Answer), Grounds: i.Objection.Grounds, Text: i.Objection.Text})
	}
	return defs, objs
}

type letterItem struct {
	Number, Question, Problem, Missing string
}

// letterItems lists each unanswered and each incomplete answer, in number order.
func letterItems(a opposingRead) []letterItem {
	q := map[string]string{}
	for _, it := range a.Items {
		q[it.Number] = stripNumberHeading(it.Question)
	}
	var out []letterItem
	seen := map[string]bool{}
	for _, i := range a.Inventory {
		n := i.QuestionNumber.String()
		if i.State != "blank" {
			continue
		}
		seen[n] = true
		out = append(out, letterItem{Number: n, Question: q[n], Problem: "unanswered"})
	}
	for _, s := range a.Sufficiency {
		n := s.QuestionNumber.String()
		if s.MeetsCall || seen[n] {
			continue
		}
		seen[n] = true
		missing := strings.TrimSpace(s.Missing)
		if missing == "" {
			missing = strings.TrimSpace(s.Why)
		}
		out = append(out, letterItem{Number: n, Question: q[n], Problem: "incomplete", Missing: missing})
	}
	sort.SliceStable(out, func(i, j int) bool { return numericLess(out[i].Number, out[j].Number) })
	return out
}

var leadDigitsRe = regexp.MustCompile(`^\d+`)

// numericLess orders "2" before "10" and "5a" before "5b".
func numericLess(a, b string) bool {
	da, db := leadDigitsRe.FindString(a), leadDigitsRe.FindString(b)
	if da != "" && db != "" {
		na, _ := strconv.Atoi(da)
		nb, _ := strconv.Atoi(db)
		if na != nb {
			return na < nb
		}
	}
	return a < b
}

// requestLabel is the item word for a set type ("Interrogatory 3").
func requestLabel(setType string) string {
	switch setType {
	case "interrogatories":
		return "Interrogatory"
	case "requests_for_production":
		return "Request for Production"
	case "requests_for_admission":
		return "Request for Admission"
	default:
		return "Item"
	}
}

// discoveryWords names the set in a sentence ("Interrogatories").
func discoveryWords(setType string) string {
	switch setType {
	case "interrogatories":
		return "Interrogatories"
	case "requests_for_production":
		return "Requests for Production"
	case "requests_for_admission":
		return "Requests for Admission"
	default:
		return "discovery requests"
	}
}

func itemLabel(setType, number string) string {
	if number == "" || (number[zero] >= '0' && number[zero] <= '9') {
		return requestLabel(setType) + " " + number
	}
	return number
}

// opposingRole is the other side of a caption role.
func opposingRole(role string) string {
	switch role {
	case "Plaintiff":
		return "Defendant"
	case "Defendant":
		return "Plaintiff"
	case "Petitioner":
		return "Respondent"
	case "Respondent":
		return "Petitioner"
	}
	return ""
}

const (
	blankRole      = "[Party role: confirm before filing]"
	blankOpposing  = "[Opposing party role: confirm before filing]"
	blankRecipient = "[Opposing counsel name and address: add before sending]"
	blankAddress   = "[Opposing counsel address: add before sending]"
)

// counsel is the opposing counsel party on the matter, if one is on file.
type counsel struct {
	Name, Address, Email string
}

// opposingCounsel reads the matter's opposing counsel party, its primary address and
// email. A missing party or a failed read leaves the letter's fields for the attorney.
func (s *Server) opposingCounsel(ctx context.Context, tok, matterID string) *counsel {
	parties, err := listAll[coreParty](ctx, s, "/api/v1/matter-parties", url.Values{"matter_id": {matterID}}, tok)
	if err != nil {
		s.logf("discovery: matter parties for %s: %v", matterID, err)
		return nil
	}
	var pick *coreParty
	for i := range parties {
		if strings.EqualFold(strings.TrimSpace(parties[i].Role), "opposing counsel") {
			if pick == nil || (parties[i].Primary && !pick.Primary) {
				pick = &parties[i]
			}
		}
	}
	if pick == nil {
		return nil
	}
	var ct coreContact
	if err := s.call(ctx, http.MethodGet, "/api/v1/contacts/"+url.PathEscape(pick.ContactID), tok, nil, &ct); err != nil {
		s.logf("discovery: opposing counsel contact: %v", err)
		return nil
	}
	c := &counsel{Name: strings.TrimSpace(ct.FullName)}
	if c.Name == "" {
		c.Name = strings.TrimSpace(ct.GivenName + " " + ct.FamilyName)
	}
	q := url.Values{"contact_id": {pick.ContactID}}
	if addrs, err := listAll[coreAddress](ctx, s, "/api/v1/contact-addresses", q, tok); err == nil {
		var a *coreAddress
		for i := range addrs {
			if pick.ServiceAddressID != nil && addrs[i].ID == *pick.ServiceAddressID {
				a = &addrs[i]
				break
			}
			if addrs[i].EffectiveTo != nil && *addrs[i].EffectiveTo != "" {
				continue
			}
			if a == nil || (addrs[i].Primary && !a.Primary) {
				a = &addrs[i]
			}
		}
		if a != nil {
			c.Address = formatAddress(*a)
		}
	}
	if emails, err := listAll[coreEmail](ctx, s, "/api/v1/contact-emails", url.Values{"contact_id": {pick.ContactID}}, tok); err == nil {
		for _, e := range emails {
			if e.EffectiveTo != nil && *e.EffectiveTo != "" {
				continue
			}
			if c.Email == "" || e.Primary {
				c.Email = e.Email
			}
		}
	}
	return c
}

func formatAddress(a coreAddress) string {
	var lines []string
	for _, l := range []string{a.Line1, a.Line2} {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, strings.TrimSpace(l))
		}
	}
	city := strings.TrimSpace(a.City)
	tail := strings.TrimSpace(strings.TrimSpace(a.Region) + " " + strings.TrimSpace(a.PostalCode))
	switch {
	case city != "" && tail != "":
		lines = append(lines, city+", "+tail)
	case city != "" || tail != "":
		lines = append(lines, city+tail)
	}
	return strings.Join(lines, "\n")
}

// firmNow is now in the firm's time zone, so "today" is the firm's day, not UTC's.
func (s *Server) firmNow(ctx context.Context, tok string) time.Time {
	now := s.now()
	if f, err := s.firm(ctx, tok); err == nil && f.TimeZone != "" {
		if loc, err := time.LoadLocation(f.TimeZone); err == nil {
			now = now.In(loc)
		}
	}
	return now
}

// firmToday is today's date in the firm's time zone, as a letter date.
func (s *Server) firmToday(ctx context.Context, tok string) string {
	return s.firmNow(ctx, tok).Format("January 2, 2006")
}

// outputCaption fills the caption fields every outgoing template shares.
func outputCaption(tmpl string, set setRow, m coreMatter) string {
	role := set.PartyRole
	if role == "" {
		role = partyRoleFromPosition(m.ClientPosition)
	}
	opp := opposingRole(role)
	if role == "" {
		role = blankRole
	}
	if opp == "" {
		opp = blankOpposing
	}
	r := strings.NewReplacer(
		"{{court}}", strings.TrimSpace(m.Court),
		"{{case_number}}", m.CaseNumber,
		"{{matter}}", m.Name,
		"{{title}}", set.Title,
		"{{role}}", role,
		"{{opposing_role}}", opp,
		"{{discovery}}", discoveryWords(set.EffectiveType()),
	)
	return r.Replace(tmpl)
}

// motionBody is Count I and Count II as plain paragraphs.
func motionBody(setType string, defs []motionDeficiency, objs []motionObjection) string {
	var b []string
	b = append(b, "COUNT I: BLANK OR DEFICIENT ANSWERS", "")
	if len(defs) == zero {
		b = append(b, "None.", "")
	}
	for _, d := range defs {
		b = append(b, itemLabel(setType, d.Number)+":")
		if d.Question != "" {
			b = append(b, d.Question)
		}
		b = append(b, "Deficiency: "+d.Summary, "")
	}
	b = append(b, "COUNT II: OBJECTIONS", "")
	if len(objs) == zero {
		b = append(b, "None.", "")
	}
	for _, o := range objs {
		b = append(b, itemLabel(setType, o.Number)+":")
		if o.Question != "" {
			b = append(b, o.Question)
		}
		obj := o.Text
		if o.Grounds != "" && !strings.Contains(strings.ToLower(obj), strings.ToLower(o.Grounds)) {
			obj = strings.TrimSpace(obj + " (Grounds: " + o.Grounds + ")")
		}
		b = append(b, "Objection: "+obj)
		if o.Answer != "" {
			b = append(b, "Answer given: "+o.Answer)
		}
		b = append(b, "The objection should be overruled and a full answer compelled.", "")
	}
	return strings.Join(b, "\n")
}

// letterBody lists each item with its problem.
func letterBody(setType string, items []letterItem) string {
	var b []string
	for _, i := range items {
		b = append(b, itemLabel(setType, i.Number)+":")
		if i.Question != "" {
			b = append(b, i.Question)
		}
		if i.Problem == "unanswered" {
			b = append(b, "Not answered.")
		} else {
			b = append(b, "Incomplete: "+i.Missing)
		}
		b = append(b, "")
	}
	return strings.Join(b, "\n")
}

var errNothingToCompel = &inputError{Status: http.StatusUnprocessableEntity, Code: "nothing_to_compel",
	Msg: "No objections or deficient answers to compel. Run the inventory and sufficiency passes first."}

var errNothingToList = &inputError{Status: http.StatusUnprocessableEntity, Code: "nothing_to_list",
	Msg: "No unanswered or incomplete answers to list. Run the inventory and sufficiency passes first."}

var errNotAnswersReceived = &inputError{Status: http.StatusConflict, Code: "not_answers_received",
	Msg: "This output is drafted from answers received."}

// buildMotionOrLetter fills the firm's motion or letter template from the saved passes.
func (s *Server) buildMotionOrLetter(ctx context.Context, tok string, set setRow, m coreMatter, kind string) (string, error) {
	if set.Direction != "answers_received" {
		return "", errNotAnswersReceived
	}
	a, err := s.readOpposing(ctx, set.ID)
	if err != nil {
		return "", err
	}
	setType := set.EffectiveType()
	var body string
	switch kind {
	case "motion":
		defs, objs := motionSections(a)
		if len(defs) == zero && len(objs) == zero {
			return "", errNothingToCompel
		}
		body = motionBody(setType, defs, objs)
	default:
		items := letterItems(a)
		if len(items) == zero {
			return "", errNothingToList
		}
		body = letterBody(setType, items)
	}
	tmpl, err := s.libraryTemplateText(ctx, tok, kind)
	if err != nil {
		return "", err
	}
	text := outputCaption(tmpl, set, m)
	if kind == "letter" {
		c := s.opposingCounsel(ctx, tok, set.MatterID)
		via, recipient, salutation := "Via First Class Mail Postage Prepaid", blankRecipient, "Counsel"
		if c != nil && c.Name != "" {
			addr := c.Address
			if addr == "" {
				addr = blankAddress
			}
			recipient, salutation = c.Name+"\n"+addr, c.Name
			if c.Email != "" {
				via = "Via Email: " + c.Email + ", and First Class Mail Postage Prepaid"
			}
		}
		text = strings.NewReplacer(
			"{{date}}", s.firmToday(ctx, tok),
			"{{via}}", via,
			"{{recipient}}", recipient,
			"{{salutation}}", salutation,
		).Replace(text)
	}
	return strings.ReplaceAll(text, "{{body}}", body), nil
}

// buildReport is the analysis report filed to the matter: inventory, sufficiency,
// consistency, people and admissions. Candor is internal and never read here.
func (s *Server) buildReport(ctx context.Context, set setRow, m coreMatter) ([]string, error) {
	if set.Direction != "answers_received" {
		return nil, errNotAnswersReceived
	}
	a, err := s.readOpposing(ctx, set.ID)
	if err != nil {
		return nil, err
	}
	setType := set.EffectiveType()
	lines := []string{"ANSWERS RECEIVED ANALYSIS", m.Name, "Case No. " + m.CaseNumber, set.Title, ""}

	lines = append(lines, "INVENTORY")
	if !a.HasInv {
		lines = append(lines, "Not run yet.")
	}
	for _, i := range a.Inventory {
		l := itemLabel(setType, i.QuestionNumber.String()) + ": " + i.State
		if i.Objection != nil && strings.TrimSpace(i.Objection.Text) != "" {
			l += ". Objection: " + strings.TrimSpace(i.Objection.Text)
		}
		lines = append(lines, l)
	}
	lines = append(lines, "", "SUFFICIENCY")
	if !a.HasSuff {
		lines = append(lines, "Not run yet.")
	}
	for _, x := range a.Sufficiency {
		if x.MeetsCall {
			lines = append(lines, itemLabel(setType, x.QuestionNumber.String())+": meets the call.")
			continue
		}
		l := itemLabel(setType, x.QuestionNumber.String()) + ": " + strings.TrimSpace(x.Completeness)
		if strings.TrimSpace(x.Missing) != "" {
			l += ". Missing: " + strings.TrimSpace(x.Missing)
		}
		if strings.TrimSpace(x.Why) != "" {
			l += ". " + strings.TrimSpace(x.Why)
		}
		lines = append(lines, l)
	}

	lines = append(lines, "", "CONSISTENCY")
	var conflicts struct {
		Conflicts []struct {
			Kind        string `json:"kind"`
			Description string `json:"description"`
			A, B        struct {
				QuestionNumber flexString `json:"question_number"`
				Quote          string     `json:"quote"`
			}
		} `json:"conflicts"`
	}
	if ok, err := s.donePass(ctx, set.ID, "consistency", &conflicts); err != nil {
		return nil, err
	} else if !ok {
		lines = append(lines, "Not run yet.")
	} else if len(conflicts.Conflicts) == zero {
		lines = append(lines, "No conflicts found.")
	}
	for _, c := range conflicts.Conflicts {
		lines = append(lines, c.Description,
			"  "+itemLabel(setType, c.A.QuestionNumber.String())+": \""+c.A.Quote+"\"",
			"  "+itemLabel(setType, c.B.QuestionNumber.String())+": \""+c.B.Quote+"\"")
	}

	lines = append(lines, "", "PEOPLE AND ORGANIZATIONS")
	rows, err := s.c.DB.QueryContext(ctx, `SELECT name, kind, role_hint, context FROM people_found WHERE set_id = $1 ORDER BY name`, set.ID)
	if err != nil {
		return nil, err
	}
	n := zero
	for rows.Next() {
		var name, kind, role, ctxLine string
		if err := rows.Scan(&name, &kind, &role, &ctxLine); err != nil {
			rows.Close()
			return nil, err
		}
		n++
		l := name + " (" + kind + ")"
		if role != "" {
			l += ", " + role
		}
		if ctxLine != "" {
			l += ": " + ctxLine
		}
		lines = append(lines, l)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if n == zero {
		lines = append(lines, "None found.")
	}

	lines = append(lines, "", "ADMISSIONS")
	var ads struct {
		Admissions []admission `json:"admissions"`
	}
	if ok, err := s.donePass(ctx, set.ID, "admissions", &ads); err != nil {
		return nil, err
	} else if !ok {
		lines = append(lines, "Not run yet.")
	} else if len(ads.Admissions) == zero {
		lines = append(lines, "None found.")
	}
	for _, ad := range ads.Admissions {
		lines = append(lines, itemLabel(setType, ad.QuestionNumber.String())+": "+ad.Fact, "  \""+ad.Quote+"\"")
	}
	return lines, nil
}

// donePass decodes a finished pass's result. Candor is refused so no output can read it.
func (s *Server) donePass(ctx context.Context, setID, pass string, out any) (bool, error) {
	if pass == "candor" {
		return false, nil
	}
	var raw []byte
	err := s.c.DB.QueryRowContext(ctx, `SELECT result FROM analyses WHERE set_id = $1 AND pass = $2 AND status = 'done'`, setID, pass).Scan(&raw)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return json.Unmarshal(raw, out) == nil, nil
}

func (s *Server) fileReport(w http.ResponseWriter, r *http.Request, v viewer) {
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
	lines, err := s.buildReport(ctx, set, m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f, err := s.publishMatterFile(ctx, v.Token, set.MatterID, set.Title+"-answers-analysis.docx", docxMedia, buildDOCX(lines), false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.doneMessage(w, r, http.StatusCreated, map[string]any{"file_id": f.ID}, "The analysis report is on the matter as a draft Word file.")
}
