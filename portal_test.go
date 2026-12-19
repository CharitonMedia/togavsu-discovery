package discovery

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPortalPageAllowsSameOriginConnections(t *testing.T) {
	page := portalSamplePages(t)["client"]
	rec := httptest.NewRecorder()
	(&Server{}).render(rec, http.StatusOK, "client", page)
	if rec.Code != http.StatusOK {
		t.Fatalf("render returned status %d", rec.Code)
	}
	policy := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(policy, "default-src 'none';") || !strings.Contains(policy, "connect-src 'self';") {
		t.Fatalf("unexpected portal content security policy: %q", policy)
	}
}

func TestPortalKeepsOutstandingChipsWhenAllRequestsAreAnswered(t *testing.T) {
	page := portalSamplePages(t)["client"]
	view := page.Data.(portalView)
	view.Todo = nil
	view.Requests[1].Status = stDone
	view.Strip.Cells[1].Status = stDone
	page.Data = view
	html := drawPage(t, "client", page)
	for _, want := range []string{
		"Every question has an answer.",
		`<ul class="chips" data-portal-todo hidden>`,
		`<li hidden><a class="chip st-done" href="#q-1">Question 1`,
		`<p data-portal-send-todo hidden>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("portal lacks %q", want)
		}
	}
}

// portalSamplePages is every slice D page with data shaped like its handler's. The
// foundation's samplePages adds them, so TestPagesDraw checks their markup and words.
func portalSamplePages(t *testing.T) map[string]pageData {
	t.Helper()
	today := time.Date(2026, time.December, 19, 9, 0, 0, 0, time.UTC)
	loc := time.FixedZone("CST", -6*3600)
	at := portalStamp(today.Add(-2*time.Hour), loc)
	client := viewer{UserID: "c1", Roles: []string{"client"}, Token: "ctx-token"}
	staff := viewer{UserID: "u2", Roles: []string{"staff"}, Token: "ctx-token"}
	reply := "Yes, include the joint account."
	open := portalView{ID: "s1", Title: "First interrogatories", Status: stOverdue, Word: "Overdue", Due: newDeadline("2026-12-10", today),
		Instructions: "Answer each one under oath.", SetsHref: "/m/discovery/client/sets?context=x", ReceiptHref: "/m/discovery/client/sets/s1/receipt?context=x",
		PageHref: "/m/discovery/client/sets/s1?context=x",
		Types:    []progressBar{{Value: 1, Max: 2, Label: "Questions to answer"}, {Value: 1, Max: 2, Label: "Documents to send"}},
		Requests: []portalRequestView{
			{Q: questionRow{ID: "q1", Number: "1", ItemType: "interrogatory", ExactText: "State your full name and every address.", PlainText: "What is your name?", ClientAnswer: "Avery Sample"},
				Anchor: "q-1", Title: "What is your name?", TypeWord: "Question to answer", Status: stDone, Word: "Done", CanAnswer: true, CanUpload: true,
				Saved: at, CheckTone: stDone, CheckMessage: "This answer covers the question.", Next: "#q-2", Return: "/client/sets/s1#q-1", UploadURL: "/m/discovery/api/sets/s1/questions/q1/files?context=x"},
			{Q: questionRow{ID: "q2", Number: "2", ItemType: "request_for_production", ExactText: "Produce all bank statements.", SubParts: []string{"checking", "savings"}},
				Anchor: "q-2", Title: "Send your bank statements.", TypeWord: "Documents to send", Status: stAttention, Word: "Needs attention", CanAnswer: true, CanUpload: true,
				Files:     []portalFileView{{Name: "march.pdf", At: at}, {Name: "april.pdf", At: at}, {Name: "may.pdf"}},
				Asks:      []portalAskView{{Text: "Do you need the joint account too?", Asked: at, Reply: reply, Replied: at}, {Text: "And the old one?", Asked: at}},
				CheckTone: stAttention, CheckMessage: "Some months are missing.", CheckMissing: "June 2026", Prev: "#q-1", Next: "#q-3", Return: "/client/sets/s1#q-2"},
			{Q: questionRow{ID: "q3", Number: "3", ItemType: "interrogatory", ExactText: "Describe your business."},
				Anchor: "q-3", Title: "Question 3", TypeWord: "Question to answer", Status: stDone, Word: "Done", NA: true, NAReason: "I have no business.",
				CanAnswer: true, CanUpload: true, CheckTone: stDone, CheckMessage: "You said this one does not apply to you.", Prev: "#q-2", Next: "#q-4", Return: "/client/sets/s1#q-3"},
			{Q: questionRow{ID: "q4", Number: "4", ItemType: "request_for_production", ExactText: "Produce every email you ever sent.", ObjectionText: "This request is overbroad."},
				Anchor: "q-4", Title: "Question 4", TypeWord: "Documents to send", Status: stDone, Word: "Your lawyer's office has this one", Objected: true,
				ObjectionPlain: objectionReason("This request is overbroad."), Prev: "#q-3", Next: "#portal-send", Return: "/client/sets/s1#q-4"},
		},
	}
	var cells []stripCell
	for _, rv := range open.Requests {
		cells = append(cells, stripCell{Number: rv.Q.Number, Status: rv.Status, Href: "#" + rv.Anchor})
	}
	open.Strip = newStrip("Your answers", cells, true).Called("Question")
	open.Todo = []chip{{Label: "Question 2", Href: "#q-2", Status: stAttention}}

	sent := open
	sent.Submitted, sent.SubmittedAt, sent.CanSupplement, sent.Status, sent.Word = true, at, true, stDone, "Sent to your lawyer's office"
	sent.Todo = nil
	sent.Requests = append([]portalRequestView(nil), open.Requests...)
	for i := range sent.Requests {
		rv := &sent.Requests[i]
		rv.Locked, rv.CanAnswer, rv.Supplement, rv.CanUpload = true, false, true, !rv.Objected
		rv.SupplementURL = "/m/discovery/api/sets/s1/supplements?context=x"
	}
	sent.Requests[len(sent.Requests)-1].Next = ""
	sent.Requests[0].Supplements = []portalSupplementView{{Text: "Also Riley Placeholder.", At: at}}

	setStrip := open.Strip
	setStrip.Cells = append([]stripCell(nil), setStrip.Cells...)
	for i := range setStrip.Cells {
		setStrip.Cells[i].Href = "/m/discovery/client/sets/s1?context=x" + setStrip.Cells[i].Href
	}
	rows := []portalSetRow{{ID: "s1", Title: "First interrogatories", Status: stOverdue, Word: "Overdue", Left: 1, Total: 4, Done: 3,
		Href: "/m/discovery/client/sets/s1?context=x", Deadline: newDeadline("2026-12-10", today), Strip: setStrip},
		{ID: "s2", Title: "Requests for production", Status: stDone, Word: "Sent to your lawyer's office", Sent: true, Total: 2, Done: 2,
			Href: "/m/discovery/client/sets/s2?context=x", Strip: setStrip}}
	inbox := map[string]any{"Status": "open", "Count": 2, "Return": "/questions?status=open", "PrintHref": "/m/discovery/questions/print?context=x",
		"Tabs": []tab{{Label: "Open", Href: "#", Current: true}, {Label: "Done", Href: "/m/discovery/questions?status=done"}, {Label: "All", Href: "/m/discovery/questions?status=all"}},
		"Groups": []inboxMatter{{ID: "m1", Name: "2026-0001 Sample v. Placeholder", Sets: []inboxSet{{ID: "s1", Title: "First interrogatories", Href: "/m/discovery/sets/s1?context=x",
			Items: []inboxItem{
				{clientAsk: clientAsk{ID: "a1", Number: "2", Text: "Do you need the joint account too?"}, Asked: at, Request: "Send your bank statements.", ReplyText: reply, Replied: at},
				{clientAsk: clientAsk{ID: "a2", Number: "2", Text: "And the old one?"}, Asked: at, Request: "Send your bank statements.", Closed: at},
			}}}}}}
	inboxEmpty := map[string]any{"Status": "open", "Count": 0, "Return": "/questions?status=open", "PrintHref": "#", "Tabs": inbox["Tabs"], "Groups": []inboxMatter(nil)}
	s := &Server{}
	nav := s.nav(staff, "ctx-token", "", "questions")
	cp := func(title string, data any) pageData {
		return pageData{Title: title, Context: "ctx-token", CSRF: "csrf", Viewer: client, Head: pageHead{Title: title}, Data: data}
	}
	return map[string]pageData{
		"client":                cp("First interrogatories", open),
		"client/sent":           cp("First interrogatories", sent),
		"client/0":              cp("First interrogatories", portalView{ID: "s9", Title: "Empty", Strip: newStrip("Your answers", nil, true), Status: stNone, Word: "Not started"}),
		"portal-sets":           cp("Your discovery questions", map[string]any{"Sets": rows}),
		"portal-sets/0":         cp("Your discovery questions", map[string]any{"Sets": []portalSetRow(nil)}),
		"portal-receipt":        cp("Your answers: First interrogatories", sent),
		"portal-receipt/unsent": cp("Your answers: First interrogatories", open),
		"portal-questions": {Title: "Questions from clients", Context: "ctx-token", CSRF: "csrf", Viewer: staff, Nav: nav,
			Head: pageHead{Title: "Questions from clients", Nav: "questions", Actions: []action{{Label: "Print this list", Href: "#"}}}, Data: inbox},
		"portal-questions/0": {Title: "Questions from clients", Context: "ctx-token", CSRF: "csrf", Viewer: staff, Nav: nav,
			Head: pageHead{Title: "Questions from clients", Nav: "questions"}, Data: inboxEmpty},
		"portal-questions-print": {Title: "Questions from clients", Context: "ctx-token", Viewer: staff, Head: pageHead{Title: "Questions from clients"}, Data: inbox},
	}
}

// The client page puts the plain words first and the full question below, always shown;
// every open request has the answer box, Not applicable with a reason, uploads by camera
// and file, the check with its Missing: line, and Ask your attorney; an objected request
// shows plain words and no answer box.
func TestPortalClientPage(t *testing.T) {
	sp := portalSamplePages(t)
	page := drawPage(t, "client", sp["client"])
	plain := strings.Index(page, "What is your name?")
	served := strings.Index(page, "State your full name and every address.")
	if plain < zero || served < plain {
		t.Error("the plain words don't come before the full question")
	}
	for _, want := range []string{
		`name="answer"`, `name="not_applicable"`, `name="not_applicable_reason"`, `name="__present" value="not_applicable"`,
		`accept="image/*" capture="environment"`, ` multiple data-portal-file`, "data-portal-drop",
		"<strong>Missing:</strong> June 2026", "Ask your attorney", "Do you need the joint account too?", "Yes, include the joint account.",
		"Your lawyer&#39;s office will handle this one.", "It asks for more than the case needs.",
		"march.pdf", "may.pdf", "sent earlier", "Saved at", "data-autosave", `href="#instructions"`, `id="instructions"`,
		"data-text-size-control", "Send my answers", `data-portal-nav>Next<`, `data-portal-nav>Back<`,
		"1 question still needs an answer",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the client page lacks %q", want)
		}
	}
	if strings.Contains(page, "This request is overbroad.") {
		t.Error("the client sees the legal objection text")
	}
	art := page[strings.Index(page, `id="q-4"`):]
	art = art[:strings.Index(art, "</article>")]
	if strings.Contains(art, `name="answer"`) || strings.Contains(art, "data-portal-upload") {
		t.Error("an objected request has an answer box or uploads")
	}
	sent := drawPage(t, "client/sent", sp["client/sent"])
	if strings.Contains(sent, "data-autosave") || strings.Contains(sent, "Send my answers") {
		t.Error("sent answers still have answer boxes or Send")
	}
	for _, want := range []string{"See and print your receipt", "Add something new to this answer", "data-portal-supplement", "Also Riley Placeholder."} {
		if !strings.Contains(sent, want) {
			t.Errorf("the sent page lacks %q", want)
		}
	}
	for _, key := range []string{"client", "portal-sets", "portal-receipt"} {
		if !strings.Contains(drawPage(t, key, sp[key]), "data-text-size-control") {
			t.Errorf("%s has no text size control", key)
		}
	}
	receipt := drawPage(t, "portal-receipt", sp["portal-receipt"])
	for _, want := range []string{`class="portal receipt`, "Does not apply:</strong> I have no business.", "march.pdf", "Sent to your lawyer's office", "Print this receipt"} {
		if !strings.Contains(receipt, want) {
			t.Errorf("the receipt lacks %q", want)
		}
	}
}

// The inbox groups by matter and set and has Reply, Mark done and Print.
func TestPortalInboxPage(t *testing.T) {
	sp := portalSamplePages(t)
	page := drawPage(t, "portal-questions", sp["portal-questions"])
	for _, want := range []string{"2026-0001 Sample v. Placeholder", "First interrogatories", "/api/questions/a1/reply", "/api/questions/a2/reply",
		"/api/questions/a1/done", "Print this list", `aria-current="page">Questions from clients<`} {
		if !strings.Contains(page, want) {
			t.Errorf("the inbox lacks %q", want)
		}
	}
	if strings.Contains(page, "/api/questions/a2/done") {
		t.Error("a done question still offers Mark done")
	}
	if !strings.Contains(drawPage(t, "portal-questions-print", sp["portal-questions-print"]), `class="receipt portal-print"`) {
		t.Error("the print view doesn't print as a receipt")
	}
}

// MOD-DSC-35 (rendering): nothing in slice D's CSS or client templates is wider than a
// 375px phone. Lengths count at the largest text size (A+ twice: 23px to the rem).
func TestPortalFitsPhone(t *testing.T) {
	const phone, largestRem = 375.0, 23.0
	css, err := os.ReadFile("pages/portal.css")
	if err != nil {
		t.Fatal(err)
	}
	decl := regexp.MustCompile(`(?m)(?:^|[;{\s])((?:min-|max-)?width|flex-basis|flex|grid-template-columns)\s*:\s*([^;}]+)`)
	length := regexp.MustCompile(`(\d+(?:\.\d+)?)(px|rem|em|vw|%)`)
	for _, d := range decl.FindAllStringSubmatch(string(css), -1) {
		prop := d[1]
		for _, l := range length.FindAllStringSubmatch(d[2], -1) {
			n, _ := strconv.ParseFloat(l[1], 64)
			px := n
			switch l[2] {
			case "rem", "em":
				px = n * largestRem
			case "vw", "%":
				continue
			}
			if prop == "max-width" {
				continue // a cap never makes a page wider
			}
			if px > phone {
				t.Errorf("pages/portal.css: %s: %s is %.0fpx, wider than a %.0fpx phone", prop, l[0], px, phone)
			}
		}
	}
	sp := portalSamplePages(t)
	for _, key := range []string{"client", "client/sent", "portal-sets", "portal-receipt"} {
		page := drawPage(t, key, sp[key])
		if regexp.MustCompile(`\swidth="\d{4,}|\swidth="([4-9]\d\d)"`).MatchString(page) {
			t.Errorf("%s: an element with a fixed width over 375px", key)
		}
		if !strings.Contains(page, `name="viewport" content="width=device-width, initial-scale=1"`) {
			t.Errorf("%s: no phone viewport", key)
		}
	}
}

// Objections reach the client in plain words, never in the firm's legal text.
func TestObjectionReason(t *testing.T) {
	got := objectionReason("This interrogatory is overbroad, unduly burdensome, and seeks privileged information.")
	for _, want := range []string{"Your lawyer is objecting", "more than the case needs", "more work", "keeps private"} {
		if !strings.Contains(got, want) {
			t.Errorf("reason %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "interrogatory") {
		t.Errorf("reason repeats the legal text: %q", got)
	}
	if objectionReason("Custom firm objection.") != "Your lawyer is objecting to this question." {
		t.Error("an unknown objection should read as the plain sentence alone")
	}
	if portalObjected(questionRow{ObjectionText: "  "}, false) ||
		!portalObjected(questionRow{ObjectionText: "Vague."}, false) ||
		portalObjected(questionRow{ObjectionText: "Vague."}, true) {
		t.Error("portalObjected")
	}
	s := &Server{}
	if s.portalClientLock(context.Background(), viewer{Roles: []string{"staff"}}, setRow{}, questionRow{ObjectionText: "Vague."}) != nil {
		t.Error("staff were refused on an objected request")
	}
}

// Autosave reads the kit's whole-form post, the kit's JSON shape and plain JSON fields.
func TestReadPortalAutosave(t *testing.T) {
	form := url.Values{"answer": {"Avery Sample"}, "not_applicable_reason": {""}, "__present": {"not_applicable"}, "csrf": {"x"}, "context": {"y"}}
	r := httptest.NewRequest("POST", "/api/sets/s/questions/q/autosave", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	in, err := readPortalAutosave(r)
	if err != nil || in.Answer == nil || *in.Answer != "Avery Sample" || in.NA == nil || *in.NA {
		t.Fatalf("whole form: %+v %v", in, err)
	}
	form.Set("not_applicable", "true")
	form.Set("not_applicable_reason", "No business")
	r = httptest.NewRequest("POST", "/x", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	in, _ = readPortalAutosave(r)
	if in.NA == nil || !*in.NA || in.Reason != "No business" {
		t.Fatalf("checked: %+v", in)
	}
	r = httptest.NewRequest("POST", "/x", strings.NewReader(`{"answers":{"answer":{"value":"Kit shape"}}}`))
	r.Header.Set("Content-Type", "application/json")
	in, _ = readPortalAutosave(r)
	if in.Answer == nil || *in.Answer != "Kit shape" || in.NA != nil {
		t.Fatalf("kit JSON: %+v", in)
	}
	r = httptest.NewRequest("POST", "/x", strings.NewReader(`{"not_applicable":true,"not_applicable_reason":"Never had one"}`))
	r.Header.Set("Content-Type", "application/json")
	in, _ = readPortalAutosave(r)
	if in.Answer != nil || in.NA == nil || !*in.NA || in.Reason != "Never had one" {
		t.Fatalf("flat JSON: %+v", in)
	}
}

// The kit's offline queue is served beside the page scripts.
func TestOfflineQueueServed(t *testing.T) {
	s := &Server{}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/static/"+offlineQueueScript, nil)
	r.SetPathValue("name", offlineQueueScript)
	s.static(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "TogavsuFormsOffline") || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") {
		t.Fatalf("offline queue: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
}
