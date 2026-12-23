package discovery

import (
	"strings"
	"testing"
	"time"
)

// sampleSetPage is the set page's Requests tab as setPage builds it, from the shared
// sample requests.
func sampleSetPage(qs []questionRow, st strip, today time.Time) setPageData {
	cards := make([]requestCard, zero, len(qs))
	var jump []chip
	for i, q := range qs {
		c := requestCard{questionRow: q, Status: questionStatus(q), Open: q.ClientAnswer == ""}
		c.Split = action{Label: "Split", API: "sets/s1/questions/split", Return: "/sets/s1", Fields: map[string]string{"question_id": q.ID}}
		if i+one < len(qs) {
			c.Merge = &action{Label: "Merge with " + qs[i+one].Number, API: "sets/s1/questions/merge", Return: "/sets/s1",
				Fields: map[string]string{"question_ids": q.ID + "," + qs[i+one].ID}}
		}
		cards = append(cards, c)
		jump = append(jump, chip{Label: q.Number, Href: "#" + questionAnchor(q.Number), Status: c.Status})
	}
	return setPageData{ID: "s1", Title: "First interrogatories", Status: stProgress, Word: "Client answering", Type: "Interrogatories",
		ServingParty: "Riley Placeholder", Received: "Dec 1, 2026", Due: newDeadline("2026-12-19", today), ClientDue: newDeadline("2026-12-14", today),
		Counts: countTypes(qs), Strip: st, Total: len(qs), Cards: cards, Jump: jump,
		Panel:   []panelSection{{Heading: "Instructions", Text: "Answer under oath."}, {Heading: "Definitions"}},
		Filters: []filterChip{{Label: "All", Href: "/m/discovery/sets/s1?context=x", Current: true, Count: len(qs)}, {Label: "Needs attention", Href: "/m/discovery/sets/s1?context=x&filter=attention", Count: 2}},
		Flags:   []string{"Firm reviewed: attorney review"}, Back: "/m/discovery/matter", NoObjections: true,
		Tabs:               []tab{{Label: "Requests", Href: "/m/discovery/sets/s1?context=x", Current: true, Count: len(qs)}, {Label: "Client", Href: "/m/discovery/sets/s1?context=x&tab=client"}},
		NoObjectionsToggle: action{Label: "Turn off No objections needed", API: "sets/s1/no-objections", Return: "/sets/s1", Fields: map[string]string{"no_objections": "false"}},
	}
}

func TestSetPageClientTabDraws(t *testing.T) {
	base := samplePages(t)["set"]
	for _, shared := range []bool{false, true} {
		pd := base
		d := base.Data.(setPageData)
		d.Cards, d.Jump, d.Filters = nil, nil, nil
		d.Strip = questionStrip("Client answers", nil, nil, false, true)
		d.Client = &clientPanel{
			Shared: shared,
			Send:   action{Label: "Send to client", API: "sets/s1/share", Return: "/sets/s1?tab=client"},
			Open:   []openItem{{QuestionID: "q3", Number: "5a", Text: "Admit the contract was signed."}},
		}
		pd.Data = d
		pd.Head.Actions = nil
		page := drawPage(t, "set", pd)
		checkMarkup(t, "set/client", page)
		for _, m := range textRE.FindAllStringSubmatch(page, -1) {
			checkCopy(t, "set/client", m[one])
		}
		if !strings.Contains(page, "Admit the contract was signed.") || strings.Contains(page, `<article class="request"`) {
			t.Errorf("wrong client tab content (shared = %t)", shared)
		}
		if strings.Contains(page, `action="/m/discovery/api/sets/s1/share"`) == shared || strings.Contains(page, "Regenerate link") {
			t.Errorf("wrong client tab actions (shared = %t)", shared)
		}
	}
	reqs := drawPage(t, "set", base)
	for _, want := range []string{"No objections needed", "Merge with 2", ">Split<", "Client answers due", "Needs attention", "2 interrogatories"} {
		if !strings.Contains(reqs, want) {
			t.Errorf("requests tab lacks %q", want)
		}
	}
}

// The next step follows the set's state and the pages other slices have registered.
func TestNextSetAction(t *testing.T) {
	set := func(status, dir string) setRow { return setRow{ID: "s1", Status: status, Direction: dir} }
	cases := []struct {
		name  string
		flow  setFlow
		label string
		post  string // API path, or "" for a link
		href  string // part of the link
	}{
		{"ready", setFlow{Set: set("ready", "requests_received")}, "Send to client", "sets/s1/share", ""},
		{"shared", setFlow{Set: set("shared", "requests_received")}, "Send to client", "", "tab=client"},
		{"answering", setFlow{Set: set("in_progress", "requests_received")}, "Send to client", "", "tab=client"},
		{"submitted", setFlow{Set: set("submitted", "requests_received")}, "Review answers", "", "filter=attention"},
		{"submitted, review page", setFlow{Set: set("submitted", "requests_received"), ReviewPage: true}, "Review answers", "", "/sets/s1/review?"},
		{"firm reviewed", setFlow{Set: set("firm_reviewed", "requests_received"), ReviewPage: true}, "Review answers", "", "/sets/s1/review?"},
		{"approved", setFlow{Set: set("attorney_approved", "requests_received")}, "Make the response", "sets/s1/export", ""},
		{"approved, response page", setFlow{Set: set("attorney_approved", "requests_received"), ResponsePage: true}, "Make the response", "", "/sets/s1/response?"},
		{"response made", setFlow{Set: set("attorney_approved", "requests_received"), ResponseMade: true}, "Serve", "sets/s1/serve", ""},
	}
	for _, c := range cases {
		a, ok := nextSetAction(c.flow, "x")
		if !ok || a.Label != c.label || a.Kind != "primary" {
			t.Errorf("%s: %+v %v, want %s", c.name, a, ok, c.label)
			continue
		}
		if a.API != c.post {
			t.Errorf("%s: posts to %q, want %q", c.name, a.API, c.post)
		}
		if c.href != "" && !strings.Contains(a.Href, c.href) {
			t.Errorf("%s: goes to %q, want %q in it", c.name, a.Href, c.href)
		}
	}
	for _, none := range []setRow{set("processing", "requests_received"), set("served", "requests_received"), set("failed", "requests_received"), set("analyzed", "answers_received"), set("ready", "answers_received")} {
		if a, ok := nextSetAction(setFlow{Set: none}, "x"); ok {
			t.Errorf("%s/%s: unexpected next step %+v", none.Status, none.Direction, a)
		}
	}
	if steps := setSteps(setFlow{Set: set("submitted", "requests_received")}); len(steps) != one || steps[zero].API != "sets/s1/review-done" {
		t.Errorf("without a review page, Mark firm review done stays: %+v", steps)
	}
	if steps := setSteps(setFlow{Set: set("submitted", "requests_received"), ReviewPage: true}); len(steps) != zero {
		t.Errorf("with a review page, the quiet steps go: %+v", steps)
	}
}

// Only requests with no answer, no file and no not-applicable mark are open, in order.
func TestAttentionFilterKeepsLockedRequestsWithFlags(t *testing.T) {
	for _, test := range []struct {
		status   string
		comeBack bool
		want     bool
	}{
		{status: "needs_attention", want: true},
		{status: "fail", want: true},
		{status: "pass", comeBack: true, want: true},
		{status: "pass"},
	} {
		q := questionRow{AnswerState: "locked", ValidationStatus: test.status, ComeBack: test.comeBack}
		card := requestCard{questionRow: q, Status: questionStatus(q)}
		if got := cardMatches(card, filterAttention); got != test.want {
			t.Errorf("locked answer with status %q and come back %t: got %t, want %t", test.status, test.comeBack, got, test.want)
		}
	}
}

func TestOpenItems(t *testing.T) {
	q := func(id, num, answer, plain, exact string) questionRow {
		return questionRow{ID: id, Number: num, ClientAnswer: answer, PlainText: plain, ExactText: exact, ItemType: "interrogatory"}
	}
	items := []itemAnswer{
		{Q: q("q1", "1", "Avery Sample", "Your name?", "State your name.")},
		{Q: q("q2", "2", "", "Your addresses?", "List every address.")},
		{Q: q("q3", "3", "", "", "Produce\n  all bank   statements.")},
		{Q: q("q4", "4", "  ", "Tax returns?", "Produce tax returns."), Files: 3},
		{Q: q("q5", "5", "", "Your employer?", "Name your employer."), NotApplicable: true},
		{Q: q("q6", "5a", " \n", "Your boss?", "Name your supervisor.")},
	}
	got := openItems(items)
	var nums []string
	for _, it := range got {
		nums = append(nums, it.Number)
	}
	if strings.Join(nums, ",") != "2,3,5a" {
		t.Fatalf("open items %v, want 2,3,5a", nums)
	}
	if got[zero].Text != "Your addresses?" || got[one].Text != "Produce all bank statements." {
		t.Errorf("open item text: %+v", got)
	}
	if len(openItems(nil)) != zero || openItems(nil) == nil {
		t.Error("no requests gives an empty list, not nil")
	}
	long := strings.Repeat("word ", plainTextMax)
	if it := openItems([]itemAnswer{{Q: q("q9", "9", "", long, "")}}); len([]rune(it[zero].Text)) != plainTextMax {
		t.Errorf("a long request is cut to %d characters: %d", plainTextMax, len([]rune(it[zero].Text)))
	}
}

func TestSetSubtitle(t *testing.T) {
	today := time.Date(2026, time.December, 19, 9, 0, 0, 0, time.UTC)
	m := coreMatter{Number: "2026-0001", Name: "Sample v. Placeholder"}
	d := setPageData{Type: "Interrogatories", Due: newDeadline("2027-01-04", today), ClientDue: newDeadline("2026-12-18", today)}
	want := "2026-0001 Sample v. Placeholder · Interrogatories · Firm response due Jan 4, 2027 · Client answers due Dec 18, 2026 (Overdue)"
	if got := setSubtitle(m, d); got != want {
		t.Errorf("subtitle %q, want %q", got, want)
	}
	if got := setSubtitle(m, setPageData{Type: "Type not set"}); got != "2026-0001 Sample v. Placeholder · Type not set" {
		t.Errorf("subtitle without dates %q", got)
	}
}

// With every slice joined, the set page's tabs reach each part of a set: the review,
// response, produced list, deadlines and local rules for requests served on the client,
// and the answers received page for answers received.
func TestSetTabsLinkEverySlice(t *testing.T) {
	s := &Server{}
	labels := func(set setRow) []string {
		var out []string
		for _, tb := range s.setTabs(set, "x", "requests") {
			out = append(out, tb.Label+" "+tb.Href)
		}
		return out
	}
	got := strings.Join(labels(setRow{ID: "s1", MatterID: "m1", Direction: "requests_received"}), "\n")
	for _, want := range []string{"Requests ", "Client ", "Review /m/discovery/sets/s1/review", "Response /m/discovery/sets/s1/response",
		"Produced /m/discovery/sets/s1/produced", "Deadlines /m/discovery/sets/s1/deadlines", "Local rules /m/discovery/sets/s1/local-rules"} {
		if !strings.Contains(got, want) {
			t.Errorf("requests received tabs lack %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Answers received") {
		t.Errorf("requests received tabs link the answers received page:\n%s", got)
	}
	got = strings.Join(labels(setRow{ID: "s2", MatterID: "m1", Direction: "answers_received"}), "\n")
	if !strings.Contains(got, "Answers received /m/discovery/sets/s2/received") || strings.Contains(got, "Review ") || strings.Contains(got, "Deadlines ") {
		t.Errorf("answers received tabs:\n%s", got)
	}
}

// When slice A asks staff to pick the date the deadlines count from, the set page says
// so and links to the Deadlines page.
func TestSetPagePickNotice(t *testing.T) {
	sp := samplePages(t)
	p := sp["set"]
	d := p.Data.(setPageData)
	d.DatesHref, d.PickHref = "/m/discovery/sets/s1/deadlines?context=x", "/m/discovery/sets/s1/deadlines?context=x"
	p.Data = d
	page := drawPage(t, "set", p)
	for _, want := range []string{"Pick the date the deadlines count from", `<a href="/m/discovery/sets/s1/deadlines?context=x">Pick the date</a>`} {
		if !strings.Contains(page, want) {
			t.Errorf("the set page lacks %q", want)
		}
	}
	d.PickHref = ""
	p.Data = d
	if strings.Contains(drawPage(t, "set", p), "Pick the date") {
		t.Error("the pick notice shows with nothing to pick")
	}
}
