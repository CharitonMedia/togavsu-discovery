package discovery

import (
	"database/sql"
	"strings"
	"testing"
	"time"
)

func diffString(ops []diffOp) string {
	var b strings.Builder
	for _, op := range ops {
		switch op.Op {
		case diffAdded:
			b.WriteString("{+" + op.Text + "+}")
		case diffRemoved:
			b.WriteString("[-" + op.Text + "-]")
		default:
			b.WriteString(op.Text)
		}
	}
	return b.String()
}

// The word diff marks whole words, joins runs, puts removed words before the words that
// replace them, and keeps line breaks.
func TestWordDiff(t *testing.T) {
	cases := []struct{ before, after, want string }{
		{"", "", ""},
		{"same words here", "same words here", "same words here"},
		{"", "new answer", "{+new answer+}"},
		{"old answer", "", "[-old answer-]"},
		{"I lived at 1 Test Way", "I lived at 2 Test Way", "I lived at[- 1-]{+ 2+} Test Way"},
		// "Sample" became "Sample," so that word changed: removed, then added.
		{"Avery Sample", "Avery Sample, 1 Test Way, Testville", "Avery[- Sample-]{+ Sample, 1 Test Way, Testville+}"},
		{"one two three four", "one three four five", "one[- two-] three four{+ five+}"},
		{"line one\nline two", "line one\nline three", "line one\nline[- two-]{+ three+}"},
		{"a b c", "x y z", "[-a b c-]{+x y z+}"},
	}
	for _, c := range cases {
		if got := diffString(wordDiff(c.before, c.after)); got != c.want {
			t.Errorf("diff(%q, %q) = %q, want %q", c.before, c.after, got, c.want)
		}
	}
	added, removed := diffCounts(wordDiff("one two three four", "one three four five six"))
	if added != 2 || removed != 1 {
		t.Errorf("counts %d added, %d removed; want 2 and 1", added, removed)
	}
}

// Two long answers past the table limit still diff, as the old text out and the new in.
func TestWordDiffLongAnswers(t *testing.T) {
	saved := diffCellLimit
	t.Cleanup(func() { diffCellLimit = saved })
	diffCellLimit = 4
	got := diffString(wordDiff("keep a b c end", "keep x y z end"))
	if got != "keep[- a b c-]{+ x y z+} end" {
		t.Errorf("long diff %q", got)
	}
}

func sampleReviewItems() []reviewItem {
	qs := []questionRow{
		{ID: "q1", Number: "1", ClientAnswer: "Avery Sample", ValidationStatus: "pass"},
		{ID: "q2", Number: "2", ClientAnswer: "Short", ValidationStatus: "needs_attention"},
		{ID: "q3", Number: "3", ComeBack: true},
		{ID: "q4", Number: "4", ObjectionText: "Overbroad."},
		{ID: "q5", Number: "5", ClientAnswer: "See files", ValidationStatus: "unchecked"},
		{ID: "q6", Number: "6"},
	}
	return []reviewItem{
		newReviewItem(qs[0], 0, false, false),
		newReviewItem(qs[1], 0, false, false),
		newReviewItem(qs[2], 0, false, false),
		newReviewItem(qs[3], 0, true, false),
		newReviewItem(qs[4], 2, false, false),
		newReviewItem(qs[5], 0, false, true),
	}
}

// Each request's status and flags come from its answer, check, marks, objection,
// privilege claims and firm answer.
func TestReviewItemFlags(t *testing.T) {
	items := sampleReviewItems()
	want := []struct {
		status, word string
		flags        string
		answered     bool
	}{
		{stDone, "Answered", "", true},
		{stAttention, flagAttention, "", true},
		{stAttention, flagComeBack, "", false},
		{stNone, "Not answered", flagObjected + "," + flagPrivileged, false},
		{stAttention, flagAttention, "", true},
		{stDone, "Answered", "", true},
	}
	for i, w := range want {
		it := items[i]
		if it.Status != w.status || it.StatusWord != w.word || strings.Join(it.FlagWords, ",") != w.flags || it.Answered != w.answered {
			t.Errorf("request %s: %s %q flags %v answered %v; want %s %q %q %v", it.Number, it.Status, it.StatusWord, it.FlagWords, it.Answered,
				w.status, w.word, w.flags, w.answered)
		}
	}
	// A request that is both flagged and marked shows the mark as its word and the
	// check as a flag.
	both := newReviewItem(questionRow{ID: "x", Number: "7", ClientAnswer: "a", ValidationStatus: "fail", ComeBack: true}, 0, false, false)
	if both.StatusWord != flagComeBack || strings.Join(both.FlagWords, ",") != flagAttention {
		t.Errorf("both: %q %v", both.StatusWord, both.FlagWords)
	}
	// An unchecked request with no answer is just not answered.
	if it := newReviewItem(questionRow{ID: "y", Number: "8", ValidationStatus: "unchecked"}, 0, false, false); it.NeedsAttention {
		t.Error("an empty unchecked request needs attention")
	}
}

// Filters pick the right requests, count them, and an unknown filter is all.
func TestReviewFilters(t *testing.T) {
	items := sampleReviewItems()
	ids := func(list []reviewItem) string {
		var out []string
		for _, it := range list {
			out = append(out, it.Number)
		}
		return strings.Join(out, ",")
	}
	cases := map[string]string{
		reviewAll:        "1,2,3,4,5,6",
		reviewAttention:  "2,5",
		reviewComeBack:   "3",
		reviewUnanswered: "3,4",
		reviewObjected:   "4",
	}
	counts := reviewCounts(items)
	for f, want := range cases {
		if got := ids(filterItems(items, f)); got != want {
			t.Errorf("filter %s: %s, want %s", f, got, want)
		}
		if counts[f] != len(strings.Split(want, ",")) {
			t.Errorf("count %s: %d", f, counts[f])
		}
	}
	if normalizeFilter("bogus") != reviewAll || normalizeFilter(reviewObjected) != reviewObjected {
		t.Error("normalizeFilter")
	}
}

// Previous and next step through the filter around the current request, even when the
// current request has left the filter.
func TestReviewNeighbors(t *testing.T) {
	items := sampleReviewItems()
	prev, next, pos, total := neighbors(items, reviewAll, "q3")
	if prev != "q2" || next != "q4" || pos != 3 || total != 6 {
		t.Errorf("all around q3: %s %s %d %d", prev, next, pos, total)
	}
	prev, next, pos, total = neighbors(items, reviewAttention, "q3")
	if prev != "q2" || next != "q5" || pos != 0 || total != 2 {
		t.Errorf("attention around q3 (outside): %s %s %d %d", prev, next, pos, total)
	}
	prev, next, pos, _ = neighbors(items, reviewAll, "q1")
	if prev != "" || next != "q2" || pos != 1 {
		t.Errorf("first: %q %q %d", prev, next, pos)
	}
	prev, next, _, _ = neighbors(items, reviewAll, "q6")
	if prev != "q5" || next != "" {
		t.Errorf("last: %q %q", prev, next)
	}
	cur := questionReview{Position: 2, Total: 5}
	if positionText(cur, reviewAll, "All") != "Request 2 of 5" || positionText(cur, reviewObjected, "Objected") != "2 of 5 in Objected" ||
		positionText(questionReview{}, reviewComeBack, "Come back") != "Not in Come back now" {
		t.Error("positionText")
	}
}

func TestAppendObjectionAndReturn(t *testing.T) {
	if got := appendObjection("", "Overbroad."); got != "Overbroad." {
		t.Errorf("empty: %q", got)
	}
	if got := appendObjection("Vague.\n", "Overbroad."); got != "Vague.\n\nOverbroad." {
		t.Errorf("append: %q", got)
	}
	if got := appendObjection("Vague.\n\nOverbroad.", "Overbroad."); got != "Vague.\n\nOverbroad." {
		t.Errorf("twice: %q", got)
	}
	if got := reviewReturn("s1", "q2", reviewComeBack); got != "/sets/s1/review?q=q2&filter=come_back" {
		t.Errorf("return %q", got)
	}
	if got := reviewReturn("s1", "", reviewAll); got != "/sets/s1/review" {
		t.Errorf("return %q", got)
	}
}

// The header offers Firm review done once the client submits, then Attorney approved.
func TestReviewStage(t *testing.T) {
	at := sql.NullTime{Time: time.Date(2026, time.December, 18, 15, 0, 0, 0, time.UTC), Valid: true}
	_, rd, ap := reviewStage(setRow{}, time.UTC)
	if rd || ap {
		t.Error("an unsubmitted set offers a mark")
	}
	_, rd, ap = reviewStage(setRow{SubmittedAt: at}, time.UTC)
	if !rd || ap {
		t.Error("a submitted set should offer firm review done")
	}
	_, rd, ap = reviewStage(setRow{SubmittedAt: at, FirmReviewDoneAt: at}, time.UTC)
	if rd || !ap {
		t.Error("a reviewed set should offer attorney approved")
	}
	stage, rd, ap := reviewStage(setRow{SubmittedAt: at, FirmReviewDoneAt: at, AttorneyApprovedAt: at}, time.UTC)
	if rd || ap || !strings.Contains(stage, "Attorney approved Dec 18, 2026") {
		t.Errorf("approved: %q", stage)
	}
}

// sampleReviewPages is the review page drawn three ways: a request mid-review, the no
// objections switch on, and a filter with nothing in it.
func sampleReviewPages() map[string]pageData {
	admin := viewer{UserID: "u1", Roles: []string{"staff"}, Token: "ctx-token"}
	m := &coreMatter{ID: "m1", Number: "2026-0001", Name: "Sample v. Placeholder"}
	items := sampleReviewItems()
	for i := range items {
		items[i].Href = "/m/discovery/sets/s1/review?q=" + items[i].ID
	}
	items[1].Current = true
	when := time.Date(2026, time.December, 18, 15, 4, 0, 0, time.UTC)
	hist := withDiffs([]reviewVersion{{Version: 1, Text: "Short", SavedAt: when}, {Version: 2, Text: "Short answer with more", SavedAt: when}}, time.UTC)
	firm := withDiffs([]reviewVersion{{Version: 1, Text: "Respondent states Avery Sample.", SavedAt: when}}, time.UTC)
	cur := questionReview{
		Question: questionRow{ID: "q2", Number: "2", ItemType: "interrogatory", ExactText: "State your name.\nInclude every name used.", PlainText: "What is your name?",
			ClientAnswer: "Short answer with more", ValidationStatus: "needs_attention", ValidationMessage: "The answer leaves out other names.", ValidationMissing: "names used",
			ReviewNotes: "Call the client.", ObjectionText: "Vague."},
		Item: items[1], Files: []answerFile{{FileID: "f1", Name: "Bank statement March.pdf"}}, History: hist, FirmAnswer: firm[0].Text, FirmVersions: firm,
		Claims:  []reviewClaim{{ID: "p1", Description: "Letter to counsel", Basis: "Attorney-client privilege", ExhibitNumber: "1"}},
		Library: []reviewObjection{{Key: "overbroad", Label: "Overbroad", Text: "This Interrogatory is overbroad."}},
		PrevID:  "q1", NextID: "q3", Position: 2, Total: 6, Filter: reviewAll,
	}
	tabs := []tab{{Label: "All", Href: "/a", Current: true, Count: 6}, {Label: "Needs attention", Href: "/b", Count: 2}}
	head := pageHead{Title: "Review: First interrogatories", Subtitle: "2026-0001 Sample v. Placeholder", Nav: "sets",
		Actions: []action{{Label: "Mark firm review done", Kind: "primary", API: "sets/s1/review-done", Return: "/sets/s1/review?q=q2"}}}
	nav := (&Server{}).nav(admin, "ctx-token", m.ID, "sets")
	full := reviewPageData{SetID: "s1", Title: "First interrogatories", SetHref: "/m/discovery/sets/s1", Flags: []string{"Client completed: review"},
		Stage: "The client submitted Dec 18, 2026.", Filters: tabs, FilterWord: "All", Items: items, Total: 6, Current: &cur,
		PrevHref: "/p", NextHref: "/n", PrevNumber: "1", NextNumber: "3", Return: "/sets/s1/review?q=q2", AllHref: "/a", Position: "Request 2 of 6"}
	noObj := full
	c2 := cur
	c2.NoObjections, c2.Library, c2.Claims, c2.FirmVersions, c2.History, c2.Files = true, nil, nil, nil, nil, nil
	c2.PrevID, c2.NextID = "", ""
	noObj.Current, noObj.PrevHref, noObj.NextHref = &c2, "", ""
	empty := full
	empty.Current, empty.Items, empty.FilterWord = nil, nil, "Objected"
	none := empty
	none.Total = 0
	pd := func(d reviewPageData) pageData {
		return pageData{Title: head.Title, Context: "ctx-token", CSRF: "csrf", Viewer: admin, Matter: m, Head: head, Nav: nav, Data: d}
	}
	return map[string]pageData{"review": pd(full), "review/noobj": pd(noObj), "review/empty": pd(empty), "review/none": pd(none)}
}

// The review page draws into balanced markup with working labels and references, one
// h1, no inline styles, and words that follow the writing rules.
func TestReviewPageDraws(t *testing.T) {
	for key, data := range sampleReviewPages() {
		page := drawPage(t, key, data)
		checkMarkup(t, key, page)
		for _, m := range textRE.FindAllStringSubmatch(page, -1) {
			checkCopy(t, key, m[1])
		}
		if strings.Contains(page, "<no value>") || strings.Contains(page, " style=") {
			t.Errorf("%s: <no value> or an inline style", key)
		}
	}
	sp := sampleReviewPages()
	full := drawPage(t, "review", sp["review"])
	for _, want := range []string{
		`action="/m/discovery/api/sets/s1/questions/q2/review"`, `name="notes"`, `name="come_back" value="true"`,
		`name="library_key"`, `name="add_objection"`, `name="objection_text"`,
		`action="/m/discovery/api/sets/s1/questions/q2/privilege"`, `action="/m/discovery/api/sets/s1/questions/q2/privilege/p1/remove"`,
		`action="/m/discovery/api/sets/s1/questions/q2/firm-answer"`, `name="_return" value="/sets/s1/review?q=q2"`,
		"<ins><span class=\"sr\">Added: </span> answer with more</ins>", "Bank statement March.pdf", "Mark firm review done",
		`aria-current="true"`, "data-review-next", "Request 2 of 6", "Missing: names used", "Letter to counsel",
	} {
		if !strings.Contains(full, want) {
			t.Errorf("the review page lacks %q", want)
		}
	}
	noObj := drawPage(t, "review/noobj", sp["review/noobj"])
	if strings.Contains(noObj, "library_key") || strings.Contains(noObj, "objection_text") || !strings.Contains(noObj, "marked no objections") {
		t.Error("the objection picker shows on a no objections set")
	}
	if e := drawPage(t, "review/empty", sp["review/empty"]); !strings.Contains(e, "Show all requests") {
		t.Error("an empty filter doesn't offer all requests")
	}
	if e := drawPage(t, "review/none", sp["review/none"]); !strings.Contains(e, "Open the set") {
		t.Error("a set with no requests doesn't point to the set")
	}
}

// The review route group registers the page and its endpoints, all firm routes, none
// admin-only: staff and attorneys review alike.
func TestReviewRoutes(t *testing.T) {
	ops := map[string]bool{}
	for _, rt := range (&Server{}).reviewRoutes() {
		if rt.Admin || rt.Client {
			t.Errorf("%s %s is admin or client only", rt.Method, rt.Path)
		}
		ops[rt.Op] = true
	}
	for _, op := range []string{"getReviewQueue", "getQuestionReview", "getAnswerDiff", "saveQuestionReview", "postFirmAnswer", "removePrivilegeClaim"} {
		if !ops[op] {
			t.Errorf("review routes lack %s", op)
		}
	}
	if _, ok := (&Server{}).pageRoute("/sets/{id}/review"); !ok {
		t.Error("the review page isn't registered")
	}
}
