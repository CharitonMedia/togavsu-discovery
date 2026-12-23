package discovery

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Local rules (PRD-2 section 11). An admin uploads a court's local rules and names the
// court the way the core stores a matter's court (court name and county). The text is
// split into numbered rules with headings by the discovery_local_rules AI task, or by
// rule numbers when the AI call fails, and kept by court. The rules are a reference for
// the attorney: nothing in the module changes a deadline, a template or a document
// because of a local rule.

const aiTaskLocalRules = "discovery_local_rules"

// Topic tags a rule can carry. The first four are about discovery and show first.
const (
	topicDiscovery = "discovery"
	topicDeadlines = "deadlines"
	topicCompel    = "motions_to_compel"
	topicConfer    = "meet_and_confer"
	topicOther     = "other"
)

var topicOrder = []string{topicDiscovery, topicDeadlines, topicCompel, topicConfer, topicOther}

var topicWords = map[string]string{
	topicDiscovery: "Discovery",
	topicDeadlines: "Deadlines",
	topicCompel:    "Motions to compel",
	topicConfer:    "Meet and confer",
	topicOther:     "Other",
}

// localRulesNote is the line every local rules panel shows.
const localRulesNote = "These rules are a reference. Discovery never changes a deadline, template or document because of a local rule."

// Fixed sizes, named per MODULE-KIT.md.
var (
	ruleHeadingMax        = (one << 7) + (one << 4) // 144 characters: a longer first line is the rule's text
	courtNameMax          = one << 8                // 256 characters
	fallbackRulesUploadMB = one << 6                // 64 MiB, the local_rules_upload_max_mb default
	localRuleSearch       = "rules_q"               // the search box's query parameter
)

const promptLocalRules = `You split a court's local rules into its numbered rules.

For each rule return:
- "number": the rule's number exactly as written (for example "33.01", "4", "LR 26.1" becomes "26.1").
- "heading": the rule's heading or title as written, or "" when it has none.
- "text": the rule's full text as written, word for word. Never summarize, shorten or change a word.
- "topics": every topic that fits from "discovery" (interrogatories, requests for production or admission, depositions, disclosure), "deadlines" (time limits, days to act, extensions, continuances), "motions_to_compel", "meet_and_confer" (conferring in good faith before a motion), or "other" when none fits.

Keep sub-parts such as (a) and (b) inside their rule. Leave out tables of contents and page headers.

Respond with ONLY a JSON object, no markdown fences and no prose:
{"rules": [{"number": "33.01", "heading": "Interrogatories", "text": "...", "topics": ["discovery"]}]}`

// localRule is one numbered rule.
type localRule struct {
	Number  string   `json:"number"`
	Heading string   `json:"heading"`
	Text    string   `json:"text"`
	Topics  []string `json:"topics"`
}

// Rule-based split, used when the AI call fails.

var (
	ruleMarkup    = regexp.MustCompile(`^\s*#{1,6}\s*`)
	ruleBold      = regexp.MustCompile(`^\s*(\*\*|__)(.*?)(\*\*|__)\s*(.*)$`)
	rulePrefixed  = regexp.MustCompile(`(?i)^\s*(?:local\s+rules?|rules?|l\.?\s?r\.?|section|sec\.|\x{00a7}+)\s*(\d+(?:[.\-]\d+)*[a-z]?)\b\.?\s*(.*)$`)
	ruleDotted    = regexp.MustCompile(`^\s*(\d+\.\d+(?:\.\d+)*[a-zA-Z]?)\.?\s+(\S.*)$`)
	ruleBare      = regexp.MustCompile(`^\s*(\d+[a-zA-Z]?)\.?\s+(\S.*)$`)
	rulePlainBare = regexp.MustCompile(`^\s*(\d+[a-zA-Z]?)[.)]\s+(\S.*)$`)
)

// ruleLine is one line of the source with what the splitter can see in it.
type ruleLine struct {
	text    string // the line without Markdown heading marks or bold
	heading bool   // a Markdown heading or a bold line
}

func ruleLines(md string) []ruleLine {
	md = strings.ReplaceAll(strings.ReplaceAll(md, "\r\n", "\n"), "\r", "\n")
	var out []ruleLine
	for _, raw := range strings.Split(md, "\n") {
		l := ruleLine{text: raw}
		if loc := ruleMarkup.FindStringIndex(raw); loc != nil {
			l.text, l.heading = raw[loc[one]:], true
		}
		if m := ruleBold.FindStringSubmatch(l.text); m != nil {
			l.text, l.heading = strings.TrimSpace(m[one+one]+" "+m[one<<2]), true
		}
		out = append(out, l)
	}
	return out
}

// splitLocalRules splits rules text on its rule numbers. It tries, in order: lines that
// start with Rule, LR, Section or a section mark and a number; numbered Markdown or bold
// headings; lines that start with a dotted number such as 33.01; and plain-text integer
// headings such as "1. Scope". The first kind found decides. A number listed twice (a
// table of contents, say) keeps the copy with the most text.
func splitLocalRules(md string) []localRule {
	lines := ruleLines(md)
	starts := func(match func(ruleLine) (num, rest string, ok bool)) []localRule {
		var out []localRule
		var cur *localRule
		var body []string
		flush := func() {
			if cur != nil {
				cur.Text = strings.TrimSpace(strings.Join(append(headText(cur), body...), "\n"))
				out = append(out, *cur)
			}
		}
		for _, l := range lines {
			if num, rest, ok := match(l); ok {
				flush()
				cur, body = &localRule{Number: num}, nil
				cur.Heading = rest
				continue
			}
			if cur != nil {
				body = append(body, strings.TrimRight(l.text, " \t"))
			}
		}
		flush()
		return out
	}
	tries := []func(ruleLine) (string, string, bool){
		func(l ruleLine) (string, string, bool) {
			m := rulePrefixed.FindStringSubmatch(l.text)
			if m == nil || (!l.heading && utf8.RuneCountInString(l.text) > ruleHeadingMax) {
				return "", "", false
			}
			return m[one], cleanHeading(m[one+one]), true
		},
		func(l ruleLine) (string, string, bool) {
			if !l.heading {
				return "", "", false
			}
			if m := ruleDotted.FindStringSubmatch(l.text); m != nil {
				return m[one], cleanHeading(m[one+one]), true
			}
			if m := ruleBare.FindStringSubmatch(l.text); m != nil {
				return m[one], cleanHeading(m[one+one]), true
			}
			return "", "", false
		},
		func(l ruleLine) (string, string, bool) {
			m := ruleDotted.FindStringSubmatch(l.text)
			if m == nil {
				return "", "", false
			}
			return m[one], cleanHeading(m[one+one]), true
		},
		func(l ruleLine) (string, string, bool) {
			m := rulePlainBare.FindStringSubmatch(l.text)
			if m == nil || utf8.RuneCountInString(l.text) > ruleHeadingMax {
				return "", "", false
			}
			return m[one], cleanHeading(m[one+one]), true
		},
	}
	for _, try := range tries {
		if rules := starts(try); len(rules) > zero {
			return finishRules(keepFullest(rules))
		}
	}
	return nil
}

// headText moves a heading that reads as the rule's first sentence into its text.
func headText(r *localRule) []string {
	if utf8.RuneCountInString(r.Heading) <= ruleHeadingMax {
		return nil
	}
	h := r.Heading
	r.Heading = ""
	return []string{h}
}

// cleanHeading trims the marks between a rule number and its heading.
func cleanHeading(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, ".:-)\u2013\u2014 \t")
	return strings.TrimSpace(strings.Trim(s, "*_"))
}

// keepFullest drops repeated numbers, keeping the copy with the most text in the place
// of the first.
func keepFullest(rules []localRule) []localRule {
	best := map[string]int{}
	for i, r := range rules {
		j, seen := best[r.Number]
		if !seen || len(r.Text) > len(rules[j].Text) {
			best[r.Number] = i
		}
	}
	var out []localRule
	placed := map[string]bool{}
	for _, r := range rules {
		if placed[r.Number] {
			continue
		}
		placed[r.Number] = true
		out = append(out, rules[best[r.Number]])
	}
	return out
}

func finishRules(rules []localRule) []localRule {
	for i := range rules {
		if len(rules[i].Topics) == zero {
			rules[i].Topics = tagTopics(rules[i].Heading + "\n" + rules[i].Text)
		}
	}
	return rules
}

var topicPatterns = []struct {
	topic string
	re    *regexp.Regexp
}{
	{topicDiscovery, regexp.MustCompile(`(?i)\b(discover\w*|interrogator\w*|requests? for (production|admission)|production of documents|depositions?|disclosures?)\b`)},
	{topicDeadlines, regexp.MustCompile(`(?i)\b(deadlines?|time limits?|days (after|before|from|of)|within [\w()-]+ (\(\d+\) )?(court |business )?days|extensions? of time|enlarge(ment)? of time|continuances?)\b`)},
	{topicCompel, regexp.MustCompile(`(?i)\b(motions? to compel|compel\w*)\b`)},
	{topicConfer, regexp.MustCompile(`(?i)\b(meet and confer|conferr?(ed|ing)?|good[ -]faith (effort|attempt)s?)\b`)},
}

// tagTopics tags a rule by the words in it. A rule with no tag is other.
func tagTopics(text string) []string {
	var out []string
	for _, p := range topicPatterns {
		if p.re.MatchString(text) {
			out = append(out, p.topic)
		}
	}
	if len(out) == zero {
		out = []string{topicOther}
	}
	return out
}

// cleanTopics keeps known topics in their order, or tags the rule when the model gave
// none.
func cleanTopics(topics []string, text string) []string {
	have := map[string]bool{}
	for _, t := range topics {
		have[strings.ToLower(strings.TrimSpace(t))] = true
	}
	var out []string
	for _, t := range topicOrder {
		if have[t] {
			out = append(out, t)
		}
	}
	if len(out) > one && have[topicOther] {
		out = slicesWithout(out, topicOther)
	}
	if len(out) == zero {
		return tagTopics(text)
	}
	return out
}

func slicesWithout(list []string, drop string) []string {
	var out []string
	for _, v := range list {
		if v != drop {
			out = append(out, v)
		}
	}
	return out
}

// relatedTopic reports whether a rule is about discovery, deadlines, motions to compel
// or meeting and conferring.
func relatedTopic(topics []string) bool {
	for _, t := range topics {
		if t != topicOther {
			return true
		}
	}
	return false
}

// courtKey is a court name as the module matches it: lower case, single spaces, no
// trailing period.
func courtKey(name string) string {
	return strings.TrimRight(strings.ToLower(strings.Join(strings.Fields(name), " ")), ".")
}

// Parsing a court's rules.

type localRulesAnswer struct {
	Rules []struct {
		Number  flexString `json:"number"`
		Heading flexString `json:"heading"`
		Text    flexString `json:"text"`
		Topics  []string   `json:"topics"`
	} `json:"rules"`
}

// parseRulesText splits rules text by the AI task, falling back to the rule numbers.
func (s *Server) parseRulesText(ctx context.Context, tok, court, text string) (rules []localRule, by string, aiErr error) {
	var ans localRulesAnswer
	aiErr = s.aiJSON(ctx, tok, aiTaskLocalRules, "", promptLocalRules, "<court>"+court+"</court>\n\n<document>\n"+text+"\n</document>", &ans)
	if aiErr == nil {
		for _, r := range ans.Rules {
			lr := localRule{Number: strings.TrimSpace(string(r.Number)), Heading: strings.TrimSpace(string(r.Heading)), Text: strings.TrimSpace(string(r.Text))}
			if lr.Number == "" || (lr.Text == "" && lr.Heading == "") {
				continue
			}
			lr.Topics = cleanTopics(r.Topics, lr.Heading+"\n"+lr.Text)
			rules = append(rules, lr)
		}
		if len(rules) > zero {
			return rules, "ai", nil
		}
		aiErr = errors.New("the model found no rules")
	}
	s.logf("discovery: local rules AI: %v", aiErr)
	return splitLocalRules(text), "rules", aiErr
}

// Storage.

type ruleCourt struct {
	ID           string      `json:"id"`
	Court        string      `json:"court"`
	CountyID     string      `json:"county_id,omitempty"`
	CountyName   string      `json:"county_name"`
	SourceFileID string      `json:"source_file_id,omitempty"`
	SourceName   string      `json:"source_name"`
	SourceKind   string      `json:"source_kind"`
	Status       string      `json:"status"`
	ParsedBy     string      `json:"parsed_by"`
	Message      string      `json:"message"`
	RuleCount    int         `json:"rule_count"`
	UpdatedAt    string      `json:"updated_at"`
	Rules        []localRule `json:"rules,omitempty"`
}

// Place is the court and county as one line: "Circuit Court, Testcounty".
func (c ruleCourt) Place() string {
	if c.CountyName == "" {
		return c.Court + ", any county"
	}
	return c.Court + ", " + c.CountyName
}

// StatusKey and StatusWord show the court's parse status in the shared status set.
func (c ruleCourt) StatusKey() string {
	switch c.Status {
	case "parsed":
		return stDone
	case "failed":
		return stAttention
	}
	return stProgress
}

func (c ruleCourt) StatusWord() string {
	switch c.Status {
	case "parsed":
		return "Rules read"
	case "failed":
		return "Could not read the rules"
	}
	return "Waiting for the Markdown copy"
}

const ruleCourtCols = `c.id, c.court, c.county_id, c.county_name, COALESCE(c.source_file_id, ''), c.source_name, c.source_kind,
       c.status, c.parsed_by, c.message, to_char(c.updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
       (SELECT COUNT(*) FROM local_rules r WHERE r.court_id = c.id)`

func scanRuleCourt(sc interface{ Scan(...any) error }) (ruleCourt, error) {
	var c ruleCourt
	err := sc.Scan(&c.ID, &c.Court, &c.CountyID, &c.CountyName, &c.SourceFileID, &c.SourceName, &c.SourceKind,
		&c.Status, &c.ParsedBy, &c.Message, &c.UpdatedAt, &c.RuleCount)
	return c, err
}

func (s *Server) listRuleCourts(ctx context.Context) ([]ruleCourt, error) {
	rows, err := s.c.DB.QueryContext(ctx, `SELECT `+ruleCourtCols+` FROM local_rule_courts c ORDER BY c.court_key, c.county_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ruleCourt
	for rows.Next() {
		c, err := scanRuleCourt(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Server) loadRuleCourt(ctx context.Context, id string, withRules bool) (ruleCourt, error) {
	c, err := scanRuleCourt(s.c.DB.QueryRowContext(ctx, `SELECT `+ruleCourtCols+` FROM local_rule_courts c WHERE c.id = $1`, id))
	if err == sql.ErrNoRows {
		return ruleCourt{}, notFound()
	}
	if err != nil {
		return ruleCourt{}, err
	}
	if withRules {
		if c.Rules, err = s.loadLocalRules(ctx, id); err != nil {
			return ruleCourt{}, err
		}
	}
	return c, nil
}

func (s *Server) loadLocalRules(ctx context.Context, courtID string) ([]localRule, error) {
	rows, err := s.c.DB.QueryContext(ctx, `SELECT number, heading, body, topics FROM local_rules WHERE court_id = $1 ORDER BY sort_order`, courtID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []localRule{}
	for rows.Next() {
		var r localRule
		if err := rows.Scan(&r.Number, &r.Heading, &r.Text, textArray(&r.Topics)); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// courtForMatter finds the rules for a matter's court: the same court name in the
// matter's county, or the same court with no county named. Rules for a county win over
// rules for any county.
func (s *Server) courtForMatter(ctx context.Context, m coreMatter) (ruleCourt, bool, error) {
	key := courtKey(m.Court)
	if key == "" {
		return ruleCourt{}, false, nil
	}
	county := ""
	if m.CountyID != nil {
		county = *m.CountyID
	}
	c, err := scanRuleCourt(s.c.DB.QueryRowContext(ctx, `SELECT `+ruleCourtCols+` FROM local_rule_courts c
 WHERE c.court_key = $1 AND (c.county_id = '' OR c.county_id = $2)
 ORDER BY c.county_id DESC LIMIT 1`, key, county))
	if err == sql.ErrNoRows {
		return ruleCourt{}, false, nil
	}
	if err != nil {
		return ruleCourt{}, false, err
	}
	return c, true, nil
}

// readRuleSource reads a court's source as text: a text file's bytes, or the Markdown
// copy Doc Tender made of a PDF or DOCX. ok is false while the copy isn't there yet.
func (s *Server) readRuleSource(ctx context.Context, tok string, c ruleCourt) (text string, ok bool, err error) {
	if c.SourceKind == "text" {
		b, err := s.downloadFileBytes(ctx, tok, c.SourceFileID)
		if err != nil {
			return "", false, err
		}
		if !utf8.Valid(b) {
			return "", false, unprocessable("the rules file is not plain text; upload a PDF or DOCX, or save it as UTF-8 text", nil)
		}
		return strings.TrimPrefix(string(b), "\ufeff"), true, nil
	}
	md, err := s.markdownRendition(ctx, tok, c.SourceFileID)
	if err != nil {
		var ie *inputError
		if errors.As(err, &ie) {
			return "", false, nil
		}
		return "", false, err
	}
	return md, true, nil
}

func (s *Server) loadRuleCourtForParse(ctx context.Context, id string) (ruleCourt, time.Time, error) {
	var c ruleCourt
	var updated time.Time
	err := s.c.DB.QueryRowContext(ctx, `SELECT `+ruleCourtCols+`, c.updated_at FROM local_rule_courts c WHERE c.id = $1`, id).Scan(
		&c.ID, &c.Court, &c.CountyID, &c.CountyName, &c.SourceFileID, &c.SourceName, &c.SourceKind,
		&c.Status, &c.ParsedBy, &c.Message, &c.UpdatedAt, &c.RuleCount, &updated)
	if err == sql.ErrNoRows {
		return ruleCourt{}, time.Time{}, notFound()
	}
	return c, updated, err
}

// parseRuleCourt reads a court's source again and replaces its rules. Replacement is
// serialized per court with FOR UPDATE on the court row, and a parse whose source file
// or parsed version has since been superseded is skipped so concurrent parses neither
// duplicate rules nor overwrite a newer upload.
func (s *Server) parseRuleCourt(ctx context.Context, tok, id string) (ruleCourt, error) {
	c, seenUpdated, err := s.loadRuleCourtForParse(ctx, id)
	if err != nil {
		return ruleCourt{}, err
	}
	text, ok, err := s.readRuleSource(ctx, tok, c)
	if err != nil {
		return ruleCourt{}, err
	}
	status, by, msg := "waiting", "", "Doc Tender has not made the Markdown copy of this file yet. Read the rules again in a few minutes."
	var rules []localRule
	if ok {
		var aiErr error
		rules, by, aiErr = s.parseRulesText(ctx, tok, c.Court, text)
		switch {
		case len(rules) == zero:
			status, by, msg = "failed", "", "No numbered rules were found in this file. Check that each rule starts with its number, such as Rule 33.01."
		case aiErr != nil:
			status, msg = "parsed", "Split by rule numbers because the AI task could not be run."
		default:
			status, msg = "parsed", ""
		}
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return ruleCourt{}, err
	}
	defer tx.Rollback()
	var curSource, curStatus string
	var curUpdated time.Time
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(source_file_id, ''), status, updated_at FROM local_rule_courts WHERE id = $1 FOR UPDATE`, id).Scan(&curSource, &curStatus, &curUpdated)
	if err == sql.ErrNoRows {
		return ruleCourt{}, notFound()
	}
	if err != nil {
		return ruleCourt{}, err
	}
	if curSource != c.SourceFileID || (curStatus == "parsed" && (status == "waiting" || !curUpdated.Equal(seenUpdated))) {
		_ = tx.Rollback()
		return s.loadRuleCourt(ctx, id, true)
	}
	now := s.now()
	if _, err := tx.ExecContext(ctx, `DELETE FROM local_rules WHERE court_id = $1`, id); err != nil {
		return ruleCourt{}, err
	}
	for i, r := range rules {
		if _, err := tx.ExecContext(ctx, `INSERT INTO local_rules (id, court_id, sort_order, number, heading, body, topics, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, s.id(), id, i+one, r.Number, r.Heading, r.Text, textArrayValue(r.Topics), now); err != nil {
			return ruleCourt{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE local_rule_courts SET status = $2, parsed_by = $3, message = $4, updated_at = $5 WHERE id = $1`,
		id, status, by, msg, now); err != nil {
		return ruleCourt{}, err
	}
	if err := tx.Commit(); err != nil {
		return ruleCourt{}, err
	}
	return s.loadRuleCourt(ctx, id, true)
}

// ruleSourceKind is text or markdown from a file name, or "" when the module can't read it.
func ruleSourceKind(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".txt", ".text", ".md":
		return "text"
	case ".pdf", ".docx", ".doc":
		return "markdown"
	}
	return ""
}

// countyName reads a county's name from the core.
func (s *Server) countyName(ctx context.Context, tok, id string) (string, error) {
	var c struct {
		Name string `json:"name"`
	}
	if err := s.call(ctx, http.MethodGet, "/api/v1/counties/"+url.PathEscape(id), tok, nil, &c); err != nil {
		return "", err
	}
	return c.Name, nil
}

type countyOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Server) counties(ctx context.Context, tok string) ([]countyOption, error) {
	list, err := listAll[countyOption](ctx, s, "/api/v1/counties", url.Values{"active": {"true"}}, tok)
	if err != nil {
		return nil, err
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list, nil
}

// Handlers.

func (s *Server) listLocalRules(w http.ResponseWriter, r *http.Request, v viewer) {
	list, err := s.listRuleCourts(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if list == nil {
		list = []ruleCourt{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": list})
}

func (s *Server) getLocalRules(w http.ResponseWriter, r *http.Request, v viewer) {
	c, err := s.loadRuleCourt(r.Context(), r.PathValue("id"), true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// uploadLocalRules takes a court's rules file (PDF, DOCX or text) with the court's name
// and county, keeps the file as a core file, and reads its rules. Uploading for a court
// and county that already have rules replaces them.
func (s *Server) uploadLocalRules(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	limit := s.uploadLimitBytes(ctx, "local_rules_upload_max_mb", fallbackRulesUploadMB)
	name, media, data, err := readFormFile(w, r, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	court := strings.Join(strings.Fields(formOrQuery(r, "court")), " ")
	countyID := strings.TrimSpace(formOrQuery(r, "county_id"))
	if court == "" {
		s.fail(w, r, unprocessable("Name the court, such as Circuit Court.", map[string]any{"field": "court"}))
		return
	}
	if utf8.RuneCountInString(court) > courtNameMax {
		s.fail(w, r, unprocessable("The court's name is too long.", map[string]any{"field": "court"}))
		return
	}
	kind := ruleSourceKind(name)
	if kind == "" {
		s.fail(w, r, unprocessable("Upload the rules as a PDF, DOCX or text file.", map[string]any{"field": "file"}))
		return
	}
	countyName := ""
	if countyID != "" {
		if countyName, err = s.countyName(ctx, v.Token, countyID); err != nil {
			s.fail(w, r, unprocessable("Pick the county from the list.", map[string]any{"field": "county_id"}))
			return
		}
	}
	if kind == "text" {
		media = textMedia
	}
	up, err := s.stageUpload(ctx, v.Token, name, media, "", false, data)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var f coreFile
	if err := s.call(ctx, http.MethodPost, "/api/v1/files", v.Token, map[string]any{"upload_id": up, "name": name}, &f); err != nil {
		s.fail(w, r, err)
		return
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer tx.Rollback()
	now := s.now()
	var id, oldFile string
	err = tx.QueryRowContext(ctx, `SELECT id, COALESCE(source_file_id, '') FROM local_rule_courts WHERE court_key = $1 AND county_id = $2 FOR UPDATE`,
		courtKey(court), countyID).Scan(&id, &oldFile)
	switch {
	case err == sql.ErrNoRows:
		id = s.id()
		_, err = tx.ExecContext(ctx, `INSERT INTO local_rule_courts (id, court, court_key, county_id, county_name, source_file_id, source_name, source_kind,
  status, created_by, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'waiting',$9,$10,$10)`,
			id, court, courtKey(court), countyID, countyName, f.ID, name, kind, v.UserID, now)
	case err == nil:
		_, err = tx.ExecContext(ctx, `UPDATE local_rule_courts SET court = $2, county_name = $3, source_file_id = $4, source_name = $5, source_kind = $6,
  status = 'waiting', parsed_by = '', message = '', updated_at = $7 WHERE id = $1`, id, court, countyName, f.ID, name, kind, now)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := tx.Commit(); err != nil {
		s.fail(w, r, err)
		return
	}
	if oldFile != "" && oldFile != f.ID {
		if err := s.trashFile(ctx, v.Token, oldFile); err != nil {
			s.logf("discovery: trash replaced rules file: %v", err)
		}
	}
	c, err := s.parseRuleCourt(ctx, v.Token, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.doneAt(w, r, http.StatusCreated, c, "/admin/local-rules/"+id)
}

func (s *Server) reparseLocalRules(w http.ResponseWriter, r *http.Request, v viewer) {
	c, err := s.parseRuleCourt(r.Context(), v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.doneAt(w, r, http.StatusOK, c, "/admin/local-rules/"+c.ID)
}

func (s *Server) removeLocalRules(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	c, err := s.loadRuleCourt(ctx, r.PathValue("id"), false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.c.DB.ExecContext(ctx, `DELETE FROM local_rule_courts WHERE id = $1`, c.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	if c.SourceFileID != "" {
		if err := s.trashFile(ctx, v.Token, c.SourceFileID); err != nil {
			s.logf("discovery: trash removed rules file: %v", err)
		}
	}
	s.doneAt(w, r, http.StatusOK, map[string]any{"ok": true, "id": c.ID}, "/admin/local-rules")
}

// The reference panel.

// ruleView is one rule as the panel shows it.
type ruleView struct {
	Number  string   `json:"number"`
	Heading string   `json:"heading"`
	Text    string   `json:"text"`
	Topics  []string `json:"topics"` // topic words
	Anchor  string   `json:"-"`
}

// localRulesPanel is the Local rules panel for one matter: its court's rules, the ones
// about discovery, deadlines, motions to compel and meeting and conferring first, then
// the rest, filtered by the search box.
type localRulesPanel struct {
	MatterID string     `json:"matter_id"`
	Court    string     `json:"court"`
	County   string     `json:"county"`
	Place    string     `json:"place"`    // the court and county as one line
	NoCourt  bool       `json:"no_court"` // the matter names no court yet
	Found    bool       `json:"found"`    // rules are loaded for the matter's court
	CourtID  string     `json:"court_id,omitempty"`
	Status   string     `json:"status,omitempty"`
	Message  string     `json:"message,omitempty"`
	Query    string     `json:"query"`
	Total    int        `json:"total"`
	Shown    int        `json:"shown"`
	Note     string     `json:"note"`
	Related  []ruleView `json:"related"`
	Other    []ruleView `json:"other"`
	Search   string     `json:"-"` // the page path the search box goes to
	Add      *action    `json:"-"` // Add local rules, for admins
}

// forPage readies the panel for a page: the path its search box goes to, and the link
// to add rules when the viewer is an admin.
func (p localRulesPanel) forPage(search, ctxTok string, admin bool) localRulesPanel {
	p.Search = search
	if admin {
		p.Add = &action{Label: "Add local rules", Kind: "primary", Href: pageLink(ctxTok, "/admin/local-rules")}
	}
	return p
}

// localRulesFor builds the Local rules panel for a matter. Any page can call it with a
// matter id and draw it with {{template "local-rules-panel" (dict "P" .Rules "Ctx" $.Context)}}.
func (s *Server) localRulesFor(ctx context.Context, tok, matterID, query string) (localRulesPanel, error) {
	m, err := s.requireMatter(ctx, tok, matterID)
	if err != nil {
		return localRulesPanel{}, err
	}
	p := localRulesPanel{MatterID: matterID, Court: strings.TrimSpace(m.Court), Query: strings.TrimSpace(query), Note: localRulesNote,
		Related: []ruleView{}, Other: []ruleView{}}
	if p.Court == "" {
		p.NoCourt = true
		return p, nil
	}
	if m.CountyID != nil && *m.CountyID != "" {
		if name, err := s.countyName(ctx, tok, *m.CountyID); err == nil {
			p.County = name
		}
	}
	p.Place = p.Court
	if p.County != "" {
		p.Place += ", " + p.County
	}
	c, ok, err := s.courtForMatter(ctx, m)
	if err != nil || !ok {
		return p, err
	}
	p.Found, p.Status, p.Message, p.CourtID = true, c.Status, c.Message, c.ID
	rules, err := s.loadLocalRules(ctx, c.ID)
	if err != nil {
		return localRulesPanel{}, err
	}
	p.Total = len(rules)
	q := strings.ToLower(p.Query)
	for _, r := range rules {
		if q != "" && !strings.Contains(strings.ToLower(r.Number+"\n"+r.Heading+"\n"+r.Text), q) {
			continue
		}
		rv := ruleView{Number: r.Number, Heading: r.Heading, Text: r.Text, Anchor: "rule-" + strings.TrimPrefix(questionAnchor(r.Number), "q-")}
		for _, t := range r.Topics {
			rv.Topics = append(rv.Topics, topicWords[t])
		}
		if relatedTopic(r.Topics) {
			p.Related = append(p.Related, rv)
		} else {
			p.Other = append(p.Other, rv)
		}
		p.Shown++
	}
	p.dedupeAnchors()
	return p, nil
}

// dedupeAnchors keeps every rule's anchor unique on the page.
func (p *localRulesPanel) dedupeAnchors() {
	seen := map[string]int{}
	fix := func(list []ruleView) {
		for i := range list {
			a := list[i].Anchor
			seen[a]++
			if n := seen[a]; n > one {
				list[i].Anchor = a + "-" + strings.Repeat("x", n-one)
			}
		}
	}
	fix(p.Related)
	fix(p.Other)
}

// matterLocalRules is the panel as JSON for agents.
func (s *Server) matterLocalRules(w http.ResponseWriter, r *http.Request, v viewer) {
	p, err := s.localRulesFor(r.Context(), v.Token, r.PathValue("matter_id"), r.URL.Query().Get("q"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// Pages.

func (s *Server) localRulesAdminPage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	list, err := s.listRuleCourts(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	counties, err := s.counties(ctx, v.Token)
	if err != nil {
		s.logf("discovery: counties: %v", err)
	}
	s.page(w, r, v, "checklists-rules-admin", pageHead{Title: "Local rules", Subtitle: "Each court's local rules, for reference on its matters", Nav: "setup"}, nil,
		map[string]any{"Courts": list, "Counties": counties, "CountiesRead": err == nil, "Admin": v.admin()})
}

func (s *Server) localRulesCourtPage(w http.ResponseWriter, r *http.Request, v viewer) {
	c, err := s.loadRuleCourt(r.Context(), r.PathValue("id"), true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var views []ruleView
	for _, rl := range c.Rules {
		rv := ruleView{Number: rl.Number, Heading: rl.Heading, Text: rl.Text}
		for _, t := range rl.Topics {
			rv.Topics = append(rv.Topics, topicWords[t])
		}
		views = append(views, rv)
	}
	s.page(w, r, v, "checklists-rules-court", pageHead{Title: c.Place(), Subtitle: "Local rules", Nav: "setup"}, nil,
		map[string]any{"Court": c, "Rules": views, "Admin": v.admin(), "Note": localRulesNote, "Back": pageLink(contextToken(r), "/admin/local-rules")})
}

// setLocalRulesPage is the Local rules panel for a set's matter, so the set page can
// link to it.
func (s *Server) setLocalRulesPage(w http.ResponseWriter, r *http.Request, v viewer) {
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
	p, err := s.localRulesFor(ctx, v.Token, set.MatterID, r.URL.Query().Get(localRuleSearch))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p = p.forPage("/sets/"+set.ID+"/local-rules", contextToken(r), v.admin())
	s.page(w, r, v, "checklists-set-rules", pageHead{Title: "Local rules", Subtitle: set.Title + ": " + matterLine(m), Nav: "sets"}, &m,
		map[string]any{"Rules": p, "Back": pageLink(contextToken(r), "/sets/"+set.ID)})
}
