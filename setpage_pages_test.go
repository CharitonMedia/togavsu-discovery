package discovery

import (
	"database/sql"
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

// The Client tab draws in every link state, with and without open items and texting.
func TestSetPageClientTabDraws(t *testing.T) {
	sp := samplePages(t)
	base := sp["set"]
	today := time.Date(2026, time.December, 19, 9, 0, 0, 0, time.UTC)
	exp := today.AddDate(zero, zero, fallbackClientLinkDays)
	open := []openItem{{QuestionID: "q3", Number: "5a", Text: "Admit the contract was signed."}}
	panels := map[string]clientPanel{
		"active": {Shared: true, Link: clientLink{State: linkActive, ShareID: "sh1", LinkPath: clientLinkPath("s1", "sh1"), ExpiresAt: &exp, CreatedAt: &today},
			Times:  linkTimes{Expires: "Jan 18, 2027 at 9:00 AM", Created: "Dec 19, 2026 at 9:00 AM", Opened: "Dec 19, 2026 at 10:00 AM"},
			Access: portalAccess{Checked: true, HasAccess: true}, Open: open, Texting: textingMissing,
			Last: &lastNotice{SentAt: "Dec 19, 2026 at 11:00 AM", Count: 1, Email: "Sent", Text: "Texting isn't set up"}},
		"revoked": {Shared: true, Link: clientLink{State: linkRevoked}, Times: linkTimes{Revoked: "Dec 19, 2026 at 9:00 AM"},
			Access: portalAccess{Checked: true, Message: "The client has no client portal sign-in yet."}},
		"expired": {Shared: true, Link: clientLink{State: linkExpired}, Open: open},
		"legacy":  {Shared: true, Link: clientLink{State: linkNone, Shared: true, Legacy: true}},
		"unsent":  {Link: clientLink{State: linkNone}, Open: open},
	}
	for name, p := range panels {
		p := p
		p.Send = action{Label: "Send to client", Kind: "primary", API: "sets/s1/share", Return: "/sets/s1?tab=client"}
		p.Regenerate = action{Label: "Regenerate link", API: "sets/s1/client-link/regenerate", Return: "/sets/s1?tab=client"}
		p.Revoke = action{Label: "Revoke link", Kind: "danger", API: "sets/s1/client-link/revoke", Return: "/sets/s1?tab=client"}
		p.Notice = action{Label: "Send what's still open", Kind: "primary", API: "sets/s1/open-items/notice", Return: "/sets/s1?tab=client"}
		d := base.Data.(setPageData)
		d.Client = &p
		d.Cards, d.Jump, d.Filters = nil, nil, nil
		d.Strip = questionStrip("Client answers", nil, nil, false, true)
		pd := base
		pd.Data = d
		page := drawPage(t, "set", pd)
		checkMarkup(t, "set/client/"+name, page)
		for _, m := range textRE.FindAllStringSubmatch(page, -1) {
			checkCopy(t, "set/client/"+name, m[one])
		}
		if strings.Contains(page, "<no value>") || strings.Contains(page, " style=") {
			t.Errorf("%s: <no value> or an inline style", name)
		}
		if strings.Contains(page, `<article class="request"`) {
			t.Errorf("%s: the Client tab shows request cards", name)
		}
		switch name {
		case "active":
			for _, want := range []string{`id="client-link"`, "data-setpage-copy", "Revoke link", "Regenerate link", "Client last opened it", "Send what&#39;s still open", "Texting isn&#39;t set up"} {
				if !strings.Contains(page, want) {
					t.Errorf("active: lacks %q", want)
				}
			}
		case "revoked":
			if strings.Contains(page, `id="client-link"`) || !strings.Contains(page, "The link is off") || strings.Contains(page, ">Revoke link<") {
				t.Error("revoked: shows the link or Revoke")
			}
		case "unsent":
			if !strings.Contains(page, "Send to client") || strings.Contains(page, "Send what&#39;s still open") {
				t.Error("unsent: should offer Send to client and no notice")
			}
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
	w := buildNotice("First interrogatories", got, "Jan 4, 2027")
	if !strings.Contains(w.Email, "Question 2: Your addresses?") || !strings.Contains(w.Email, "Question 5a") || strings.Contains(w.Email, "Question 1:") {
		t.Errorf("email lists the wrong requests:\n%s", w.Email)
	}
	if !strings.Contains(w.Text, "(2, 3, 5a)") || !strings.Contains(w.Text, "Jan 4, 2027") {
		t.Errorf("text: %s", w.Text)
	}
	checkCopy(t, "notice email", w.Email)
	checkCopy(t, "notice text", w.Text)
	if one := buildNotice("Set", got[:one], ""); !strings.Contains(one.Text, "1 question in") {
		t.Errorf("one open request reads as one: %s", one.Text)
	}
}

// A client may open a set only through its newest link while it's on and unexpired.
func TestLinkVerdict(t *testing.T) {
	now := time.Date(2026, time.December, 19, 9, 0, 0, 0, time.UTC)
	later := now.AddDate(zero, zero, fallbackClientLinkDays)
	at := sql.NullTime{Time: now.Add(-time.Hour), Valid: true}
	active := shareRow{ID: "new", Active: true, ExpiresAt: later}
	old := shareRow{ID: "old", ExpiresAt: later, SupersededAt: at}
	revoked := shareRow{ID: "off", ExpiresAt: later, RevokedAt: at}
	expired := shareRow{ID: "late", Active: true, ExpiresAt: now.Add(-time.Minute)}
	cases := []struct {
		name   string
		shares []shareRow
		id     string
		opened string
		err    error
	}{
		{"shared before links", nil, "", "", nil},
		{"newest link", []shareRow{active, old}, "new", "new", nil},
		{"no link id, active link", []shareRow{active, old}, "", "new", nil},
		{"old link", []shareRow{active, old}, "old", "", errLinkReplaced},
		{"revoked link", []shareRow{revoked, old}, "off", "", errLinkRevoked},
		{"revoked, no link id", []shareRow{revoked, old}, "", "", errLinkRevoked},
		{"expired link", []shareRow{expired}, "late", "", errLinkExpired},
		{"expired, no link id", []shareRow{expired}, "", "", errLinkExpired},
	}
	for _, c := range cases {
		opened, err := linkVerdict(c.shares, c.id, now)
		if opened != c.opened || err != c.err {
			t.Errorf("%s: %q %v, want %q %v", c.name, opened, err, c.opened, c.err)
		}
	}
	if _, err := linkVerdict([]shareRow{active}, "someone-else", now); !isNotFound(err) {
		t.Errorf("an unknown link id: %v", err)
	}
	if p := clientLinkPath("s1", "sh1"); p != "/portal/discovery/answers?set_id=s1&share=sh1" {
		t.Errorf("link path %q", p)
	}
}

func isNotFound(err error) bool {
	ie, ok := err.(*inputError)
	return ok && ie.Code == "not_found"
}

// The sticky header keeps the matter, type and due dates in view.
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
