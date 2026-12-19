package discovery

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"time"
)

// itemAnswer is what the open-items check reads for one request.
type itemAnswer struct {
	Q             questionRow
	Files         int
	NotApplicable bool
}

// openItem is one request still waiting on the client.
type openItem struct {
	QuestionID string `json:"question_id"`
	Number     string `json:"number"`
	Type       string `json:"item_type"`
	Text       string `json:"text"`
}

// openItems is every request the client hasn't answered: no answer text, no file, and
// not marked not applicable. It keeps the set's order.
func openItems(items []itemAnswer) []openItem {
	out := []openItem{}
	for _, it := range items {
		if it.NotApplicable || strings.TrimSpace(it.Q.ClientAnswer) != "" || it.Files > zero {
			continue
		}
		text := it.Q.PlainText
		if strings.TrimSpace(text) == "" {
			text = it.Q.ExactText
		}
		out = append(out, openItem{QuestionID: it.Q.ID, Number: it.Q.Number, Type: it.Q.ItemType, Text: shortLine(text)})
	}
	return out
}

// shortLine is text on one line, cut at plainTextMax characters.
func shortLine(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > plainTextMax {
		return string(r[:plainTextEllipsis]) + "..."
	}
	return text
}

// openItemsFor reads a set's requests and returns the open ones.
func (s *Server) openItemsFor(ctx context.Context, setID string) ([]openItem, error) {
	// A request the client marked Not applicable (slice D) has its reason set.
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT id, number, item_type, exact_text, plain_text, client_answer,
       jsonb_array_length(COALESCE(client_answer_files, '[]'::jsonb)),
       btrim(COALESCE(not_applicable_reason, '')) <> ''
  FROM questions WHERE set_id = $1 ORDER BY sort_order, number`, setID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []itemAnswer
	for rows.Next() {
		var it itemAnswer
		if err := rows.Scan(&it.Q.ID, &it.Q.Number, &it.Q.ItemType, &it.Q.ExactText, &it.Q.PlainText, &it.Q.ClientAnswer, &it.Files, &it.NotApplicable); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return openItems(items), nil
}

// clientDueDate is the set's client due date (YYYY-MM-DD) from slice A's deadlines: the
// staff override when there is one, else the calculated date. It is "" for a set with no
// client deadline, such as answers received or a checklist set.
func (s *Server) clientDueDate(ctx context.Context, setID string) (string, error) {
	var d sql.NullTime
	err := s.c.DB.QueryRowContext(ctx, `SELECT client_due_date FROM set_deadlines WHERE set_id = $1`, setID).Scan(&d)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !d.Valid {
		return "", nil
	}
	return d.Time.Format(time.DateOnly), nil
}

func (s *Server) listOpenItems(w http.ResponseWriter, r *http.Request, v viewer) {
	set, err := s.requireSet(r.Context(), v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items, err := s.openItemsFor(r.Context(), set.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
}
