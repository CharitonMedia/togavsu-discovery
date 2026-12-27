package discovery

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Home tab and widget (slice J owns this file). Home lists every open set on the
// matters the viewer can see, soonest firm deadline first, in four groups: Overdue,
// Due in the next 7 days, Later and No deadline yet.
// The widget is the same list cut to the sets due in widget_due_days. GET /api/home
// answers the same list as JSON with the same filters, for agents.

// What a set waits on, as the Waiting on filter names it.
const (
	waitClient   = "client"   // shared with the client, who is answering
	waitReview   = "review"   // the client finished; the firm reviews
	waitResponse = "response" // approved; the response isn't made yet
	waitServe    = "serve"    // the response is made; it waits to be served
)

// Groups on Home, in the order they show.
const (
	groupOverdue = "overdue"
	groupSoon    = "soon"
	groupLater   = "later"
	groupNone    = "none"
)

// typeAnswersReceived is the Type filter's key for answers received from the other side.
const typeAnswersReceived = "answers_received"

// homeSoonDays is how far ahead "Due in the next 7 days" reaches, today included.
var homeSoonDays = (one << 3) - one // 7

// homeOption is one choice in a filter's list.
type homeOption struct {
	Key, Label string
	Selected   bool
}

// homeTypes are the Type filter's choices.
var homeTypes = []homeOption{
	{Key: "interrogatories", Label: "Interrogatories"},
	{Key: "requests_for_production", Label: "Requests for production"},
	{Key: "requests_for_admission", Label: "Requests for admission"},
	{Key: "mixed", Label: "Mixed requests"},
	{Key: "checklist", Label: "Checklist"},
	{Key: typeAnswersReceived, Label: "Answers received"},
	{Key: "unknown", Label: "Type not set"},
}

// homeWaits are the Waiting on filter's choices.
var homeWaits = []homeOption{
	{Key: waitClient, Label: "The client"},
	{Key: waitReview, Label: "Firm review"},
	{Key: waitResponse, Label: "The response"},
	{Key: waitServe, Label: "Service"},
}

// homeGroupTitles are the section headings on Home.
var homeGroupTitles = []struct{ Key, Title string }{
	{groupOverdue, "Overdue"},
	{groupSoon, "Due in the next 7 days"},
	{groupLater, "Later"},
	{groupNone, "No deadline yet"},
}

// homeFilter is what Home and GET /api/home narrow the list by. Unknown values are
// dropped, so a stale link shows everything instead of nothing.
type homeFilter struct {
	Type      string // a homeTypes key
	Waiting   string // a homeWaits key
	Query     string // words that must all appear in the title, matter or type
	DueWithin int    // only sets due within this many days, overdue included; 0 is no limit
}

// parseHomeFilter reads type, waiting, q and due_within from a query string.
func parseHomeFilter(q url.Values) homeFilter {
	f := homeFilter{Query: strings.Join(strings.Fields(q.Get("q")), " ")}
	for _, t := range homeTypes {
		if q.Get("type") == t.Key {
			f.Type = t.Key
		}
	}
	for _, w := range homeWaits {
		if q.Get("waiting") == w.Key {
			f.Waiting = w.Key
		}
	}
	if n, err := strconv.Atoi(q.Get("due_within")); err == nil && n > zero {
		f.DueWithin = n
	}
	return f
}

// Set reports whether any filter narrows the list.
func (f homeFilter) Set() bool {
	return f.Type != "" || f.Waiting != "" || f.Query != "" || f.DueWithin > zero
}

// values is the filter as query pairs, for links that keep it.
func (f homeFilter) values() url.Values {
	q := url.Values{}
	for k, v := range map[string]string{"type": f.Type, "waiting": f.Waiting, "q": f.Query} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if f.DueWithin > zero {
		q.Set("due_within", strconv.Itoa(f.DueWithin))
	}
	return q
}

// homeRow is one open set on Home and the widget.
type homeRow struct {
	setSummary
	Stored    string // the set's stored status
	Direction string
	Type      string // a homeTypes key
	TypeWord  string
	Stage     string // the step the set is at, shown beside an Overdue badge
	ClientDue deadline
	Client    progressBar // client answers: requests answered of all requests
	HasClient bool        // a set of requests the client answers
	Waiting   string      // a homeWaits key, or "" when it waits on none of them
	FirmTurn  bool        // the firm's move: not with the client, not being read
	Group     string
	Next      action
}

// homeGroup is one section of Home.
type homeGroup struct {
	Key, Title string
	Rows       []homeRow
}

// CountText reads like "1 set" or "3 sets".
func (g homeGroup) CountText() string { return setCount(len(g.Rows)) }

func setCount(n int) string {
	if n == one {
		return "1 set"
	}
	return fmt.Sprintf("%d sets", n)
}

// homeSummary is the line across the top of Home.
type homeSummary struct {
	Open          int `json:"open"`
	Overdue       int `json:"overdue"`
	WaitingOnFirm int `json:"waiting_on_firm"`
	OpenQuestions int `json:"open_questions"`
}

// Text reads like "12 open sets. 2 overdue. 5 waiting on the firm."
func (s homeSummary) Text() string {
	open := fmt.Sprintf("%d open sets.", s.Open)
	if s.Open == one {
		open = "1 open set."
	}
	return fmt.Sprintf("%s %d overdue. %d waiting on the firm.", open, s.Overdue, s.WaitingOnFirm)
}

// QuestionsText reads like "3 open questions from clients".
func (s homeSummary) QuestionsText() string {
	if s.OpenQuestions == one {
		return "1 open question from a client"
	}
	return fmt.Sprintf("%d open questions from clients", s.OpenQuestions)
}

// waitingOn is what a set of requests waits on, by its stored status and whether its
// response working copy is made.
func waitingOn(status, direction string, responseMade bool) string {
	if direction != "requests_received" {
		return ""
	}
	switch status {
	case "shared", "in_progress":
		return waitClient
	case "submitted", "firm_reviewed":
		return waitReview
	case "attorney_approved":
		if responseMade {
			return waitServe
		}
		return waitResponse
	}
	return ""
}

// firmTurn reports whether the next move is the firm's: anything not with the client and
// not being read or checked by Discovery.
func firmTurn(status, waiting string) bool {
	if waiting == waitClient {
		return false
	}
	switch status {
	case "processing", "analyzing":
		return false
	}
	return true
}

// homeGroupOf is the section a deadline puts a set in.
func homeGroupOf(d deadline) string {
	switch {
	case !d.Set():
		return groupNone
	case d.Overdue:
		return groupOverdue
	case d.Days <= homeSoonDays:
		return groupSoon
	}
	return groupLater
}

// sortHomeRows puts the soonest firm deadline first and sets with no deadline last,
// keeping the order rows came in among equal dates.
func sortHomeRows(rows []homeRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i].Due, rows[j].Due
		if a.Set() != b.Set() {
			return a.Set()
		}
		return a.Date < b.Date
	})
}

// matches reports whether a row passes the filter.
func (f homeFilter) matches(r homeRow) bool {
	if f.Type != "" && r.Type != f.Type {
		return false
	}
	if f.Waiting != "" && r.Waiting != f.Waiting {
		return false
	}
	if f.DueWithin > zero && (!r.Due.Set() || r.Due.Days > f.DueWithin) {
		return false
	}
	if f.Query != "" {
		hay := strings.ToLower(r.Title + " " + r.Matter + " " + r.TypeWord)
		for _, w := range strings.Fields(strings.ToLower(f.Query)) {
			if !strings.Contains(hay, w) {
				return false
			}
		}
	}
	return true
}

// filterHomeRows keeps the rows that pass the filter, in order.
func filterHomeRows(rows []homeRow, f homeFilter) []homeRow {
	out := make([]homeRow, zero, len(rows))
	for _, r := range rows {
		if f.matches(r) {
			out = append(out, r)
		}
	}
	return out
}

// groupHomeRows splits sorted rows into Home's sections, leaving out empty ones.
func groupHomeRows(rows []homeRow) []homeGroup {
	var out []homeGroup
	for _, g := range homeGroupTitles {
		grp := homeGroup{Key: g.Key, Title: g.Title}
		for _, r := range rows {
			if r.Group == g.Key {
				grp.Rows = append(grp.Rows, r)
			}
		}
		if len(grp.Rows) > zero {
			out = append(out, grp)
		}
	}
	return out
}

// summarizeHome counts every open set, before filters.
func summarizeHome(rows []homeRow) homeSummary {
	sum := homeSummary{Open: len(rows)}
	for _, r := range rows {
		if r.Due.Overdue {
			sum.Overdue++
		}
		if r.FirmTurn {
			sum.WaitingOnFirm++
		}
	}
	return sum
}

// homeItem is one open set as the list query reads it.
type homeItem struct {
	setListItem
	Direction string
	Type      string
	ClientDue string
	// ParseFlag and ParseReviewed are the set's requests-quality read, and QCount its
	// request count, so the next step can offer the correction instead of Send to
	// client without loading the set's questions.
	ParseFlag     string
	ParseReviewed bool
	QCount        int
}

// homeSets reads every open set on the given matters: everything not served and not
// done checking, soonest firm deadline first. The client due date is slice A's (the
// staff override when there is one), as clientDueDate reads it, joined in one query.
func (s *Server) homeSets(ctx context.Context, matters map[string]coreMatter) ([]homeItem, error) {
	ids := make([]string, zero, len(matters))
	for id := range matters {
		ids = append(ids, id)
	}
	if len(ids) == zero {
		return nil, nil
	}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT s.id, s.title, s.status, COALESCE(to_char(s.response_deadline, 'YYYY-MM-DD'), ''), s.matter_id,
       s.direction, COALESCE(NULLIF(s.type_override, ''), s.set_type), COALESCE(to_char(d.client_due_date, 'YYYY-MM-DD'), ''),
       s.parse_flag, s.parse_reviewed_at IS NOT NULL,
       (SELECT count(*) FROM questions q WHERE q.set_id = s.id)
  FROM sets s LEFT JOIN set_deadlines d ON d.set_id = s.id
 WHERE s.status NOT IN ('served', 'analyzed')
   AND s.matter_id = ANY($1::text[])
 ORDER BY s.response_deadline NULLS LAST, s.created_at, s.id`, textArrayValue(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []homeItem
	for rows.Next() {
		var it homeItem
		if err := rows.Scan(&it.ID, &it.Title, &it.Status, &it.Deadline, &it.MatterID, &it.Direction, &it.Type, &it.ClientDue,
			&it.ParseFlag, &it.ParseReviewed, &it.QCount); err != nil {
			return nil, err
		}
		it.MatterName = matterLine(matters[it.MatterID])
		if it.Direction != "requests_received" {
			it.Type = typeAnswersReceived
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// clientCounts is how many requests the client has answered in each set and how many
// there are, by openItems' rule (an answer, a file or Not applicable), in one query
// instead of one openItemsFor call per set.
func (s *Server) clientCounts(ctx context.Context, setIDs []string) (map[string]progressBar, error) {
	out := map[string]progressBar{}
	if len(setIDs) == zero {
		return out, nil
	}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT set_id, id, number, item_type, exact_text, plain_text, client_answer,
       jsonb_array_length(COALESCE(client_answer_files, '[]'::jsonb)),
       btrim(COALESCE(not_applicable_reason, '')) <> ''
  FROM questions WHERE set_id = ANY($1::text[]) ORDER BY set_id, sort_order, number`, textArrayValue(setIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := map[string][]itemAnswer{}
	for rows.Next() {
		var setID string
		var it itemAnswer
		if err := rows.Scan(&setID, &it.Q.ID, &it.Q.Number, &it.Q.ItemType, &it.Q.ExactText, &it.Q.PlainText, &it.Q.ClientAnswer, &it.Files, &it.NotApplicable); err != nil {
			return nil, err
		}
		items[setID] = append(items[setID], it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for id, its := range items {
		out[id] = progressBar{Value: len(its) - len(openItems(its)), Max: len(its), Label: "Client answers"}
	}
	return out, nil
}

// homeData is the open sets the viewer can see, built into rows with each set's next
// step, plus the matters they come from. ret is where a next step's form comes back to.
func (s *Server) homeData(ctx context.Context, v viewer, ctxTok, ret string) ([]homeRow, map[string]coreMatter, error) {
	matters, err := s.visibleMatters(ctx, v.Token)
	if err != nil {
		return nil, nil, err
	}
	items, err := s.homeSets(ctx, matters)
	if err != nil {
		return nil, nil, err
	}
	list := make([]setListItem, zero, len(items))
	ids := make([]string, zero, len(items))
	for _, it := range items {
		list = append(list, it.setListItem)
		ids = append(ids, it.ID)
	}
	today := s.firmNow(ctx, v.Token)
	sums, err := s.summarizeSets(ctx, list, today)
	if err != nil {
		return nil, nil, err
	}
	counts, err := s.clientCounts(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	reviewPage, responsePage := s.hasPage(reviewPagePath), s.hasPage(responsePagePath)
	receivedPage := s.hasPage(receivedPagePath)
	rows := make([]homeRow, zero, len(items))
	for i, it := range items {
		set := setRow{ID: it.ID, MatterID: it.MatterID, Direction: it.Direction, Status: it.Status, Title: it.Title,
			ParseFlag: it.ParseFlag, QuestionsRead: true, QuestionCount: it.QCount}
		if it.ParseReviewed {
			// Only the stamp matters here: the next step asks whether the review ran.
			set.ParseReviewedAt = sql.NullTime{Valid: true}
		}
		flow := setFlow{Set: set, ReviewPage: reviewPage, ResponsePage: responsePage}
		if it.Status == "attorney_approved" {
			// Only an approved set's next step depends on its response working copy.
			if flow, err = s.setFlowFor(ctx, set); err != nil {
				return nil, nil, err
			}
		}
		row := homeRow{setSummary: sums[i], Stored: it.Status, Direction: it.Direction, Type: it.Type,
			ClientDue: newDeadline(it.ClientDue, today), Group: homeGroupOf(sums[i].Due)}
		row.TypeWord = typeWord(it.Type)
		if it.Type == typeAnswersReceived {
			row.TypeWord = "Answers received"
		}
		if row.Status == stOverdue {
			_, row.Stage = setTone(it.Status, false)
		}
		if it.Direction == "requests_received" {
			row.HasClient = true
			row.Client = counts[it.ID]
			row.Client.Label = "Client answers"
		}
		row.Waiting = waitingOn(it.Status, it.Direction, flow.ResponseMade)
		row.FirmTurn = firmTurn(it.Status, row.Waiting)
		row.Next = homeNext(flow, ctxTok, ret, receivedPage)
		rows = append(rows, row)
	}
	sortHomeRows(rows)
	return rows, matters, nil
}

// homeNext is a set's one next step as a button: the set page's next step, coming back
// to Home after a form posts; for answers received, checking them; else opening the set.
func homeNext(f setFlow, ctxTok, ret string, receivedPage bool) action {
	if a, ok := nextSetAction(f, ctxTok); ok {
		if a.API != "" {
			a.Return = ret
		}
		return a
	}
	set := f.Set
	if set.Direction == "answers_received" && receivedPage && set.Status != "processing" && set.Status != "analyzing" {
		return action{Label: "Check the answers", Kind: "primary", Href: pageLink(ctxTok, "/sets/"+set.ID+"/received")}
	}
	return action{Label: "Open set", Href: pageLink(ctxTok, "/sets/"+set.ID)}
}

// openQuestionCount is how many client questions on the matters are still open, and
// whether the Questions from clients page is there to count them for.
func (s *Server) openQuestionCount(ctx context.Context, matters map[string]coreMatter) (int, bool, error) {
	if !s.hasPage("/questions") {
		return zero, false, nil
	}
	if len(matters) == zero {
		return zero, true, nil
	}
	ids := make([]string, zero, len(matters))
	for id := range matters {
		ids = append(ids, id)
	}
	asks, err := s.loadAsks(ctx, askFilter{MatterIDs: ids})
	return len(asks), true, err
}

// homeReturn is where a form posted from Home comes back to: Home with its filters.
func homeReturn(f homeFilter) string {
	if q := f.values().Encode(); q != "" {
		return "/home?" + q
	}
	return "/home"
}

// homePageData is what the Home template draws.
type homePageData struct {
	Summary       homeSummary
	Groups        []homeGroup
	Filter        homeFilter
	Types, Waits  []homeOption
	Shown         int
	Questions     bool // the Questions from clients page is there
	QuestionsHref string
	Clear         string
	Start         empty // what to do when there is no open set at all
}

// ShownText reads like "Showing 3 of 12 open sets".
func (d homePageData) ShownText() string {
	return fmt.Sprintf("Showing %d of %d open sets", d.Shown, d.Summary.Open)
}

// homeStart is Home's empty state: how staff start a set.
var homeStart = empty{Title: "No open discovery sets",
	Body: "To start a set, open the matter and select the served document in its Documents, then press ROGs / RFP. Or press ROGs / RFP on the matter's Discovery line and pick the document there."}

// options marks the chosen key in a filter's choices.
func options(all []homeOption, chosen string) []homeOption {
	out := make([]homeOption, zero, len(all))
	for _, o := range all {
		o.Selected = o.Key == chosen
		out = append(out, o)
	}
	return out
}

// homeCounts is the summary over every open set, with the open client questions.
func (s *Server) homeCounts(ctx context.Context, rows []homeRow, matters map[string]coreMatter) (homeSummary, bool, error) {
	sum := summarizeHome(rows)
	n, ok, err := s.openQuestionCount(ctx, matters)
	sum.OpenQuestions = n
	return sum, ok, err
}

func (s *Server) homePage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx, ctxTok := r.Context(), contextToken(r)
	f := parseHomeFilter(r.URL.Query())
	rows, matters, err := s.homeData(ctx, v, ctxTok, homeReturn(f))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sum, hasQuestions, err := s.homeCounts(ctx, rows, matters)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	shown := filterHomeRows(rows, f)
	d := homePageData{Summary: sum, Groups: groupHomeRows(shown), Filter: f, Shown: len(shown),
		Types: options(homeTypes, f.Type), Waits: options(homeWaits, f.Waiting),
		Questions: hasQuestions, QuestionsHref: pageLink(ctxTok, "/questions"), Clear: pageLink(ctxTok, "/home"), Start: homeStart}
	s.page(w, r, v, "home", pageHead{Title: "Discovery", Subtitle: "Open sets on every matter you can see, soonest deadline first", Nav: "sets"}, nil, d)
}

// homeStepJSON is a set's next step for an agent: the endpoint to post to, or the page.
type homeStepJSON struct {
	Label    string `json:"label"`
	Method   string `json:"method,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
	Page     string `json:"page,omitempty"`
}

// homeSetJSON is one open set as GET /api/home answers it.
type homeSetJSON struct {
	ID             string       `json:"id"`
	Title          string       `json:"title"`
	MatterID       string       `json:"matter_id"`
	MatterName     string       `json:"matter_name"`
	Type           string       `json:"type"`
	TypeWord       string       `json:"type_word"`
	Status         string       `json:"status"`
	StatusKey      string       `json:"status_key"`
	StatusWord     string       `json:"status_word"`
	Deadline       string       `json:"deadline"`
	Overdue        bool         `json:"overdue"`
	DaysLeft       *int         `json:"days_left"`
	ClientDueDate  string       `json:"client_due_date"`
	ClientOverdue  bool         `json:"client_overdue"`
	Group          string       `json:"group"`
	WaitingOn      string       `json:"waiting_on"`
	WaitingOnFirm  bool         `json:"waiting_on_firm"`
	RequestsDone   int          `json:"requests_done"`
	RequestsTotal  int          `json:"requests_total"`
	ClientAnswered *int         `json:"client_answered"`
	NextStep       homeStepJSON `json:"next_step"`
}

func homeJSON(r homeRow) homeSetJSON {
	out := homeSetJSON{ID: r.ID, Title: r.Title, MatterID: r.MatterID, MatterName: r.Matter, Type: r.Type, TypeWord: r.TypeWord,
		Status: r.Stored, StatusKey: r.Status, StatusWord: r.Word, Deadline: r.Due.Date, Overdue: r.Due.Overdue,
		ClientDueDate: r.ClientDue.Date, ClientOverdue: r.ClientDue.Overdue, Group: r.Group, WaitingOn: r.Waiting,
		WaitingOnFirm: r.FirmTurn, RequestsDone: r.Strip.Done, RequestsTotal: r.Strip.Total,
		NextStep: homeStepJSON{Label: r.Next.Label}}
	if r.Due.Set() {
		days := r.Due.Days
		out.DaysLeft = &days
	}
	if r.HasClient {
		n := r.Client.Value
		out.ClientAnswered = &n
	}
	if r.Next.API != "" {
		out.NextStep.Method, out.NextStep.Endpoint = http.MethodPost, Prefix+"/api/"+r.Next.API
	} else {
		out.NextStep.Page = r.Next.Href
	}
	return out
}

// listHome answers Home's list: the open sets that pass the filters, soonest deadline
// first, a page at a time, with the summary counts over every open set and the groups.
func (s *Server) listHome(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	f := parseHomeFilter(r.URL.Query())
	rows, matters, err := s.homeData(ctx, v, contextToken(r), homeReturn(f))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sum, _, err := s.homeCounts(ctx, rows, matters)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	shown := filterHomeRows(rows, f)
	groups := []map[string]any{}
	for _, g := range groupHomeRows(shown) {
		groups = append(groups, map[string]any{"key": g.Key, "title": g.Title, "count": len(g.Rows)})
	}
	page := parseListPage(r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
	data := []homeSetJSON{}
	for i := page.Offset; i < len(shown) && i < page.Offset+page.Limit; i++ {
		data = append(data, homeJSON(shown[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data, "total": len(shown), "summary": sum, "groups": groups})
}

// widgetRows is the open sets due within days, Overdue first.
func widgetRows(rows []homeRow, days int) []homeRow {
	return filterHomeRows(rows, homeFilter{DueWithin: days})
}

func (s *Server) widgetPage(w http.ResponseWriter, r *http.Request, v viewer) {
	days, err := s.intSetting(r.Context(), "widget_due_days")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if days < one {
		s.fail(w, r, unprocessable("widget_due_days must be at least 1", nil))
		return
	}
	ctxTok := contextToken(r)
	rows, _, err := s.homeData(r.Context(), v, ctxTok, "/home")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	due := widgetRows(rows, days)
	overdue := zero
	for _, row := range due {
		if row.Due.Overdue {
			overdue++
		}
	}
	s.page(w, r, v, "widget", pageHead{Title: "Discovery due"}, nil,
		map[string]any{"Sets": due, "Days": days, "Overdue": overdue, "Home": pageLink(ctxTok, "/home")})
}
