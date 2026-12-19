package discovery

import (
	"net/http"
	"time"
)

// The set page (slice B owns this file).

func (s *Server) setPage(w http.ResponseWriter, r *http.Request, v viewer) {
	set, err := s.requireSet(r.Context(), v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m, err := s.requireMatter(r.Context(), v.Token, set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	flags, err := s.flagsForMatter(r.Context(), set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	due := deadline{}
	if set.ResponseDeadline.Valid {
		due = newDeadline(set.ResponseDeadline.Time.Format(time.DateOnly), s.firmNow(r.Context(), v.Token))
	}
	key, word := setTone(set.Status, due.Overdue)
	st := questionStrip("Client answers", set.Questions, func(q questionRow) string { return "#" + questionAnchor(q.Number) },
		due.Overdue && set.Status != "served", true)
	received := ""
	if set.DateServed.Valid {
		received = set.DateServed.Time.Format("Jan 2, 2006")
	}
	var actions []action
	if set.Status == "submitted" || set.Status == "firm_reviewed" {
		actions = append(actions, action{Label: "Review answers", Kind: "primary", Href: pageLink(contextToken(r), "/sets/"+set.ID+"/review")})
	} else if a, ok := nextSetAction(set); ok {
		actions = append(actions, a)
	}
	s.page(w, r, v, "set", pageHead{Title: set.Title, Subtitle: matterLine(m), Nav: "sets", Actions: actions}, &m, map[string]any{
		"ID": set.ID, "Title": set.Title, "Status": key, "Word": word, "Type": typeWord(set.EffectiveType()),
		"ServingParty": set.ServingParty, "Received": received, "Due": due, "Strip": st,
		"Panel":     []panelSection{{Heading: "Instructions", Text: set.Instructions}, {Heading: "Definitions", Text: set.Definitions}},
		"Questions": set.Questions, "Flags": flags,
		"Back": pageLink(contextToken(r), "/matter", "matter_id", set.MatterID),
	})
}

// nextSetAction is the one next step for a set, posting to its existing endpoint.
func nextSetAction(set setRow) (action, bool) {
	ret := "/sets/" + set.ID
	a := action{Kind: "primary", Return: ret}
	switch set.Status {
	case "ready":
		a.Label, a.API = "Send to client", "sets/"+set.ID+"/share"
	case "submitted":
		a.Label, a.API = "Mark firm review done", "sets/"+set.ID+"/review-done"
	case "firm_reviewed":
		a.Label, a.API = "Approve as attorney", "sets/"+set.ID+"/attorney-approve"
	case "attorney_approved":
		a.Label, a.API = "Mark served", "sets/"+set.ID+"/serve"
	default:
		return action{}, false
	}
	return a, true
}
