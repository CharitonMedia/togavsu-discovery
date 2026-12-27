package discovery

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The set page (slice B owns this file). One page per set: a sticky header with the
// set's facts, its request strip and the one next step, then tabs across the set. The
// Requests tab lists every request as a card, exactly as served; the Client tab is the
// send panel (sharing status and open requests).

// Pages other slices add to a set. A tab shows once the slice registers its path.
const (
	reviewPagePath     = "/sets/{id}/review"
	responsePagePath   = "/sets/{id}/response"
	receivedPagePath   = "/sets/{id}/received"
	producedPagePath   = "/sets/{id}/produced"
	deadlinesPagePath  = "/sets/{id}/deadlines"
	localRulesPagePath = "/sets/{id}/local-rules"
)

// Filters on the Requests tab.
const (
	filterAll       = "all"
	filterAttention = "attention"
	filterOpen      = "open"
	filterDone      = "done"
)

// setFlow is what the next step depends on: the set and which pages other slices have
// registered.
type setFlow struct {
	Set          setRow
	ReviewPage   bool
	ResponsePage bool
	CanApprove   bool
	// ResponseMade is true once slice G's response working copy exists; Serve is then
	// the next step after approval.
	ResponseMade bool
}

// nextSetAction is the one next step for a set: Send to client, Review answers, Make
// the response or Serve. Each posts to its endpoint or opens the page that does it.
func nextSetAction(f setFlow, ctxTok string) (action, bool) {
	set := f.Set
	ret := "/sets/" + set.ID
	page := func(p string, kv ...string) string { return pageLink(ctxTok, p, kv...) }
	if set.Direction != "requests_received" {
		return action{}, false
	}
	switch set.Status {
	case "ready":
		// C01: a set whose requests did not parse completely offers the correction
		// step instead of Send to client.
		switch set.parseBlocked() {
		case "empty":
			return action{Label: "Fix the requests", Kind: "primary", Href: page(ret, "tab", "requests")}, true
		case "partial":
			return action{Label: "Mark requests reviewed", Kind: "primary", API: "sets/" + set.ID + "/requests-reviewed", Return: ret + "?tab=requests"}, true
		}
		return action{Label: "Send to client", Kind: "primary", API: "sets/" + set.ID + "/share", Return: ret + "?tab=client"}, true
	case "shared", "in_progress":
		return action{Label: "Send to client", Kind: "primary", Href: page(ret, "tab", "client")}, true
	case "submitted", "firm_reviewed":
		if f.ReviewPage {
			return action{Label: "Review answers", Kind: "primary", Href: page(ret + "/review")}, true
		}
		return action{Label: "Review answers", Kind: "primary", Href: page(ret, "filter", filterAttention)}, true
	case "attorney_approved":
		if f.ResponseMade {
			return action{Label: "Serve", Kind: "primary", API: "sets/" + set.ID + "/serve", Return: ret}, true
		}
		if f.ResponsePage {
			return action{Label: "Make the response", Kind: "primary", Href: page(ret + "/response")}, true
		}
		return action{Label: "Make the response", Kind: "primary", API: "sets/" + set.ID + "/export", Return: ret}, true
	}
	return action{}, false
}

// setSteps are the quiet steps beside the next one, kept from build 1's set page so
// nothing is lost before the review and response pages land.
func setSteps(f setFlow) []action {
	set := f.Set
	ret := "/sets/" + set.ID
	var out []action
	switch set.Status {
	case "submitted":
		if !f.ReviewPage {
			out = append(out, action{Label: "Mark firm review done", API: "sets/" + set.ID + "/review-done", Return: ret})
		}
	case "firm_reviewed":
		if !f.ReviewPage && f.CanApprove {
			out = append(out, action{Label: "Approve as attorney", API: "sets/" + set.ID + "/attorney-approve", Return: ret})
		}
	case "attorney_approved":
		if !f.ResponseMade {
			out = append(out, action{Label: "Serve", API: "sets/" + set.ID + "/serve", Return: ret})
		}
	}
	return out
}

// requestCard is one request on the Requests tab.
type requestCard struct {
	questionRow
	Status string // status key
	Open   bool   // still waiting on the client
	Split  action
	Merge  *action // merge with the next request; nil on the last one
}

// Word is the card's status word.
func (c requestCard) Word() string { return statusWord(c.Status) }

// cardMatches reports whether a card belongs under a filter.
func cardMatches(c requestCard, filter string) bool {
	switch filter {
	case filterAttention:
		return questionNeedsAttention(c.questionRow)
	case filterOpen:
		return c.Open
	case filterDone:
		return c.Status == stDone
	}
	return true
}

// filterChip is one filter on the Requests tab.
type filterChip struct {
	Label   string
	Href    string
	Current bool
	Count   int
}

// typeCount is how many requests of one type a set holds: "4 interrogatories".
type typeCount struct {
	Text string
}

func countTypes(qs []questionRow) []typeCount {
	order := []string{"interrogatory", "request_for_production", "request_for_admission", "checklist_item"}
	words := map[string][]string{
		"interrogatory":          {"interrogatory", "interrogatories"},
		"request_for_production": {"request for production", "requests for production"},
		"request_for_admission":  {"request for admission", "requests for admission"},
		"checklist_item":         {"checklist item", "checklist items"},
	}
	n := map[string]int{}
	for _, q := range qs {
		n[q.ItemType]++
	}
	var out []typeCount
	for _, t := range order {
		if n[t] == zero {
			continue
		}
		w := words[t][one]
		if n[t] == one {
			w = words[t][zero]
		}
		out = append(out, typeCount{Text: fmt.Sprintf("%d %s", n[t], w)})
	}
	return out
}

// setPageData is the set page's data.
type setPageData struct {
	ID, Title, Status, Word, Type, ServingParty, Received string
	Due, ClientDue                                        deadline
	Counts                                                []typeCount
	Strip                                                 strip
	Panel                                                 []panelSection
	Cards                                                 []requestCard
	Total                                                 int
	Filters                                               []filterChip
	Jump                                                  []chip
	Flags                                                 []string
	Back, DatesHref, PickHref                             string
	Tabs                                                  []tab
	NoObjections                                          bool
	NoObjectionsToggle                                    action
	Client                                                *clientPanel
	AutoStart                                             *autoStartPanel // slice L: a set started from a filed document
	// ParseNotice flags a set whose requests did not parse completely (C01).
	ParseNotice *parseNotice
}

// parseNotice is the set page's notice for a flagged parse: what the split missed and
// the correction step. Review is the "mark requests reviewed" action; an empty parse
// has none, because review cannot unblock it.
type parseNotice struct {
	Title  string
	Text   string
	Missed []string
	Review action
}

// clientPanel is the sharing status, portal access and open requests.
type clientPanel struct {
	Shared bool
	// ClientHref opens the set as the client sees it (slice D's client page), from the
	// client portal's Discovery questions tab.
	ClientHref string
	Send       action
	// Blocked is true when the set's requests parsed empty: there is nothing to send,
	// so the Share card offers no button until the document is corrected.
	Blocked bool
	Access  portalAccess
	Open    []openItem
	// Reminders is slice L's reminder panel.
	Reminders *reminderPanel
}

func (s *Server) setPage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	ctxTok := contextToken(r)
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
	flags, err := s.flagsForMatter(ctx, set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	now := s.firmNow(ctx, v.Token)
	due := deadline{}
	if set.ResponseDeadline.Valid {
		due = newDeadline(set.ResponseDeadline.Time.Format(time.DateOnly), now)
	}
	clientDue := deadline{}
	if d, err := s.clientDueDate(ctx, set.ID); err != nil {
		s.fail(w, r, err)
		return
	} else if d != "" {
		clientDue = newDeadline(d, now)
	}
	key, word := setTone(set.Status, due.Overdue)
	received := ""
	if set.DateServed.Valid {
		received = set.DateServed.Time.Format("Jan 2, 2006")
	}
	noObj, err := s.noObjections(ctx, set.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	flow, err := s.setFlowFor(ctx, set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var actions []action
	if a, ok := nextSetAction(flow, ctxTok); ok {
		actions = append(actions, a)
	}
	flow.CanApprove = v.canApproveSet()
	actions = append(actions, setSteps(flow)...)

	tabName := r.URL.Query().Get("tab")
	if tabName != "client" || set.Direction != "requests_received" {
		tabName = "requests"
	}
	ret := "/sets/" + set.ID
	d := setPageData{
		ID: set.ID, Title: set.Title, Status: key, Word: word, Type: typeWord(set.EffectiveType()),
		ServingParty: set.ServingParty, Received: received, Due: due, ClientDue: clientDue,
		Counts: countTypes(set.Questions),
		Strip: questionStrip("Client answers", set.Questions, func(q questionRow) string {
			return pageLink(ctxTok, ret) + "#" + questionAnchor(q.Number)
		}, due.Overdue && set.Status != "served", true),
		Panel: []panelSection{{Heading: "Instructions", Text: set.Instructions}, {Heading: "Definitions", Text: set.Definitions}},
		Flags: flags, Back: pageLink(ctxTok, "/matter", "matter_id", set.MatterID),
		Tabs: s.setTabs(set, ctxTok, tabName), NoObjections: noObj, Total: len(set.Questions),
		NoObjectionsToggle: action{Label: "Turn on No objections needed", API: "sets/" + set.ID + "/no-objections", Return: ret,
			Fields: map[string]string{"no_objections": fmt.Sprint(!noObj)}},
	}
	if set.Direction == "requests_received" {
		d.DatesHref = pageLink(ctxTok, ret+"/deadlines")
	}
	if noObj {
		d.NoObjectionsToggle.Label = "Turn off No objections needed"
	}
	d.AutoStart = s.autoStartPanelFor(ctx, set)
	if blocked := set.parseBlocked(); blocked != "" {
		n := parseNotice{}
		switch blocked {
		case "empty":
			n.Title = "No requests read"
			n.Text = "Discovery read no numbered requests from this document, so the set can't be shared with the client or finalized. Correct the Markdown copy on the matter (or re-upload the document) and Discovery reads the set again."
		case "partial":
			n.Title = "Some requests were missed"
			n.Text = "The split read this set's requests but left numbered requests untaken. Check the document, then mark the requests reviewed to send the set as it stands, or correct the Markdown copy and reprocess the set."
			n.Missed = set.ParseMissed
			n.Review = action{Label: "Mark requests reviewed", API: "sets/" + set.ID + "/requests-reviewed", Return: ret}
		}
		d.ParseNotice = &n
	}
	if set.Direction == "requests_received" && s.hasPage(deadlinesPagePath) {
		d.DatesHref = pageLink(ctxTok, "/sets/"+set.ID+"/deadlines")
		pick, err := s.needsServiceDatePick(ctx, set.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if pick {
			d.PickHref = d.DatesHref
		}
	}
	if tabName == "client" {
		cp, err := s.clientPanelFor(ctx, v, set, ctxTok)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		d.Client = &cp
	} else if err := s.fillRequests(ctx, &d, set, ctxTok, r.URL.Query().Get("filter")); err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, v, "set", pageHead{Title: set.Title, Subtitle: setSubtitle(m, d), Nav: "sets", Actions: actions}, &m, d)
}

// setSubtitle is the sticky header's second line: the matter, the set's type and its
// due dates, so they stay in view while the requests scroll.
func setSubtitle(m coreMatter, d setPageData) string {
	parts := []string{matterLine(m), d.Type}
	for _, due := range []struct {
		label string
		d     deadline
	}{{"Firm response due", d.Due}, {"Client answers due", d.ClientDue}} {
		if !due.d.Set() {
			continue
		}
		line := due.label + " " + due.d.Text
		if due.d.Overdue {
			line += " (Overdue)"
		}
		parts = append(parts, line)
	}
	return strings.Join(parts, " · ")
}

// hasPage reports whether some slice registered the page path.
func (s *Server) hasPage(p string) bool {
	_, ok := s.pageRoute(p)
	return ok
}

// setFlowFor reads what the set's next step depends on.
func (s *Server) setFlowFor(ctx context.Context, set setRow) (setFlow, error) {
	f := setFlow{Set: set, ReviewPage: s.hasPage(reviewPagePath), ResponsePage: s.hasPage(responsePagePath)}
	_, made, err := s.latestCopy(ctx, set.ID, copyResponse)
	f.ResponseMade = made
	return f, err
}

// needsServiceDatePick reports whether slice A asks staff to pick the date a set's
// deadlines count from: the certificate of service and the received date differ.
func (s *Server) needsServiceDatePick(ctx context.Context, setID string) (bool, error) {
	var pick bool
	err := s.c.DB.QueryRowContext(ctx, `SELECT basis_needs_pick FROM set_deadlines WHERE set_id = $1`, setID).Scan(&pick)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return pick, err
}

// setTabs is the row of tabs across a set: Requests and Client here, then the pages
// other slices add, each only once its route is registered.
func (s *Server) setTabs(set setRow, ctxTok, current string) []tab {
	ret := "/sets/" + set.ID
	tabs := []tab{{Label: "Requests", Href: pageLink(ctxTok, ret), Current: current == "requests", Count: len(set.Questions)}}
	received := set.Direction == "requests_received"
	if received {
		tabs = append(tabs, tab{Label: "Client", Href: pageLink(ctxTok, ret, "tab", "client"), Current: current == "client"})
	}
	more := []struct {
		label, pattern, href string
		show                 bool
	}{
		{"Review", reviewPagePath, pageLink(ctxTok, ret+"/review"), received},
		{"Response", responsePagePath, pageLink(ctxTok, ret+"/response"), received},
		{"Produced", producedPagePath, pageLink(ctxTok, ret+"/produced"), received},
		{"Answers received", receivedPagePath, pageLink(ctxTok, ret+"/received"), set.Direction == "answers_received"},
		{"Deadlines", deadlinesPagePath, pageLink(ctxTok, ret+"/deadlines"), received},
		{"Local rules", localRulesPagePath, pageLink(ctxTok, ret+"/local-rules"), true},
	}
	for _, m := range more {
		if m.show && s.hasPage(m.pattern) {
			tabs = append(tabs, tab{Label: m.label, Href: m.href})
		}
	}
	return tabs
}

// fillRequests builds the Requests tab: cards, filters and jump links.
func (s *Server) fillRequests(ctx context.Context, d *setPageData, set setRow, ctxTok, filter string) error {
	open, err := s.openItemsFor(ctx, set.ID)
	if err != nil {
		return err
	}
	isOpen := map[string]bool{}
	for _, it := range open {
		isOpen[it.QuestionID] = true
	}
	switch filter {
	case filterAttention, filterOpen, filterDone:
	default:
		filter = filterAll
	}
	ret := "/sets/" + set.ID
	locked := setLockedForEdit(set.Status)
	cards := make([]requestCard, zero, len(set.Questions))
	for i, q := range set.Questions {
		c := requestCard{questionRow: q, Status: questionStatus(q), Open: isOpen[q.ID]}
		if !locked {
			c.Split = action{Label: "Split", API: "sets/" + set.ID + "/questions/split", Return: ret,
				Fields: map[string]string{"question_id": q.ID}}
			if i+one < len(set.Questions) {
				next := set.Questions[i+one]
				c.Merge = &action{Label: "Merge with " + next.Number, API: "sets/" + set.ID + "/questions/merge", Return: ret,
					Fields: map[string]string{"question_ids": q.ID + "," + next.ID}}
			}
		}
		cards = append(cards, c)
	}
	labels := []struct{ key, label string }{
		{filterAll, "All"}, {filterAttention, "Needs attention"}, {filterOpen, "Not answered"}, {filterDone, "Done"},
	}
	for _, l := range labels {
		href := pageLink(ctxTok, ret)
		if l.key != filterAll {
			href = pageLink(ctxTok, ret, "filter", l.key)
		}
		n := zero
		for _, c := range cards {
			if cardMatches(c, l.key) {
				n++
			}
		}
		d.Filters = append(d.Filters, filterChip{Label: l.label, Href: href, Current: l.key == filter, Count: n})
	}
	for _, c := range cards {
		if !cardMatches(c, filter) {
			continue
		}
		d.Cards = append(d.Cards, c)
		d.Jump = append(d.Jump, chip{Label: c.Number, Href: "#" + questionAnchor(c.Number), Status: c.Status})
	}
	return nil
}

// clientPanelFor builds the Client tab.
func (s *Server) clientPanelFor(ctx context.Context, v viewer, set setRow, ctxTok string) (clientPanel, error) {
	open, err := s.openItemsFor(ctx, set.ID)
	if err != nil {
		return clientPanel{}, err
	}
	// C01: a flagged parse offers the correction step instead of Send to client.
	send := action{Label: "Send to client", Kind: "primary", API: "sets/" + set.ID + "/share", Return: "/sets/" + set.ID + "?tab=client"}
	blocked := set.parseBlocked()
	panel := clientPanel{
		Shared:     set.SharedAt.Valid,
		ClientHref: pageLink(ctxTok, "/client/sets/"+set.ID),
		Access:     s.portalAccess(ctx, v.Token, set.MatterID),
		Open:       open,
		Reminders:  s.reminderPanelFor(ctx, set, v.Token),
		Send:       send,
		Blocked:    blocked == "empty",
	}
	if blocked == "partial" {
		panel.Send = action{Label: "Mark requests reviewed", Kind: "primary", API: "sets/" + set.ID + "/requests-reviewed", Return: "/sets/" + set.ID + "?tab=client"}
	}
	return panel, nil
}

// noObjections reads the set's No objections needed switch.
func (s *Server) noObjections(ctx context.Context, setID string) (bool, error) {
	var on bool
	err := s.c.DB.QueryRowContext(ctx, `SELECT no_objections FROM sets WHERE id = $1`, setID).Scan(&on)
	return on, err
}

type noObjectionsInput struct {
	NoObjections bool `json:"no_objections"`
}

// setNoObjections turns the No objections needed switch on or off. Firm review and the
// response export honor it (slices E and G).
func (s *Server) setNoObjections(w http.ResponseWriter, r *http.Request, v viewer) {
	var in noObjectionsInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	now := s.now()
	var by, at any
	if in.NoObjections {
		by, at = v.UserID, now
	}
	if _, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET no_objections = $2, no_objections_by = $3, no_objections_at = $4, updated_at = $5 WHERE id = $1`,
		set.ID, in.NoObjections, by, at, now); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"set_id": set.ID, "no_objections": in.NoObjections})
}

// getSetNextAction answers the set page's next step for agents: its label and the
// endpoint or page that does it.
func (s *Server) getSetNextAction(w http.ResponseWriter, r *http.Request, v viewer) {
	set, err := s.requireSet(r.Context(), v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	flow, err := s.setFlowFor(r.Context(), set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := map[string]any{"set_id": set.ID, "status": set.Status, "next": nil}
	if a, ok := nextSetAction(flow, ""); ok {
		next := map[string]any{"label": a.Label}
		if a.API != "" {
			next["method"], next["path"] = http.MethodPost, Prefix+"/api/"+a.API
		} else {
			target, err := url.Parse(a.Href)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			query := target.Query()
			query.Del("context")
			target.RawQuery = query.Encode()
			next["method"], next["page"] = http.MethodGet, target.String()
		}
		out["next"] = next
	}
	writeJSON(w, http.StatusOK, out)
}
