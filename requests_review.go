package discovery

import (
	"context"
	"net/http"
	"strings"
)

// C01 guards: a set whose requests did not parse completely is flagged for correction
// before it is shared with the client or finalized, and a final PDF requires at least
// one populated response (answer, objection or privilege claim) rather than only
// placeholders. The guards run in the JSON handlers (share, client-form, export, final
// PDF, serve); the pages offer the correction step instead of the blocked one.

// requestsGuard refuses to share, build a client form, export, finalize or serve a
// requests-received set whose split did not read the document completely: an empty parse
// is always refused (there is nothing to assign to the client), and a partial parse is
// refused until the firm marks the requests reviewed.
func requestsGuard(set setRow) error {
	switch set.parseBlocked() {
	case "empty":
		return &inputError{Status: http.StatusConflict, Code: "empty_requests",
			Msg: "Discovery read no numbered requests from this document, so there are no requests to assign to the client. Correct the Markdown copy on the matter (or re-upload the document) and Discovery reads the set again."}
	case "partial":
		return &inputError{Status: http.StatusConflict, Code: "requests_need_review",
			Msg: "The split missed numbered request" + plural(len(set.ParseMissed)) + ": " + strings.Join(set.ParseMissed, ", ") +
				". Review the requests and mark them reviewed to send the set as it stands, or correct the document and reprocess the set.",
			Extra: map[string]any{"parse_flag": set.ParseFlag, "parse_missed": set.ParseMissed}}
	}
	return nil
}

// hasPopulatedResponse reports whether at least one request carries a real response
// (client or firm answer, not-applicable reason, produced files, valid objection, or
// privilege claim) rather than only the no-answer placeholder.
func hasPopulatedResponse(items []responseItem) bool {
	for _, it := range items {
		if (it.Source != "none" && strings.TrimSpace(it.Answer) != "") ||
			strings.TrimSpace(it.Objection) != "" ||
			strings.TrimSpace(it.Withheld) != "" {
			return true
		}
	}
	return false
}

// finalizationGuard refuses to make a final PDF for a requests-received set when every
// request still carries only a placeholder with no answer, objection or privilege claim.
func (s *Server) finalizationGuard(ctx context.Context, set setRow) error {
	if set.Direction != "requests_received" {
		return nil
	}
	_, claims, err := s.previewClaims(ctx, set)
	if err != nil {
		return err
	}
	noObjections, err := s.noObjections(ctx, set.ID)
	if err != nil {
		return err
	}
	items, err := s.responseItems(ctx, set, set.PartyRole, "", claims, noObjections)
	if err != nil {
		return err
	}
	if !hasPopulatedResponse(items) {
		return &inputError{Status: http.StatusConflict, Code: "empty_responses",
			Msg: "Every request still carries a placeholder answer. Add answers or objections before making the final PDF."}
	}
	return nil
}

func plural(n int) string {
	if n == one {
		return ""
	}
	return "s"
}

// markRequestsReviewed stamps the firm's review of a flagged parse: the staff saw the
// requests the split read (and the numbered ones it missed) and agrees the set may go
// on. An empty parse is never unblocked by review: there is nothing to review, so the
// document must be corrected and the set reprocessed.
func (s *Server) markRequestsReviewed(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if set.Direction != "requests_received" {
		s.fail(w, r, conflict("request review is for requests received"))
		return
	}
	if set.ParseFlag == "empty" || set.QuestionCount == zero {
		s.fail(w, r, conflict("the set reads no requests: correct the source document and reprocess the set"))
		return
	}
	now := s.now()
	if _, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET parse_reviewed_by = $2, parse_reviewed_at = $3, updated_at = $3 WHERE id = $1`,
		set.ID, v.UserID, now); err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"set_id": set.ID, "requests_reviewed": true,
		"parse_flag": set.ParseFlag, "parse_missed": set.ParseMissed, "reviewed_at": now})
}
