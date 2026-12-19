package discovery

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
)

// Columns other slices add. Discovery reads each only once it exists, so this slice
// builds before them: slice D marks a request not applicable, slice A gives a set the
// client's due date.
const (
	notApplicableColumn = "not_applicable_reason"
	clientDueColumn     = "client_due_date"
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

// hasColumn reports whether a column exists in the module's schema.
func (s *Server) hasColumn(ctx context.Context, table, column string) (bool, error) {
	var ok bool
	err := s.c.DB.QueryRowContext(ctx, `
SELECT EXISTS (SELECT 1 FROM information_schema.columns
                WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2)`, table, column).Scan(&ok)
	return ok, err
}

// openItemsFor reads a set's requests and returns the open ones.
func (s *Server) openItemsFor(ctx context.Context, setID string) ([]openItem, error) {
	na, err := s.hasColumn(ctx, "questions", notApplicableColumn)
	if err != nil {
		return nil, err
	}
	naExpr := "false"
	if na {
		naExpr = "btrim(COALESCE(" + notApplicableColumn + ", '')) <> ''"
	}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT id, number, item_type, exact_text, plain_text, client_answer,
       jsonb_array_length(COALESCE(client_answer_files, '[]'::jsonb)), `+naExpr+`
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

// clientDueDate is the set's client due date (YYYY-MM-DD) once slice A stores it, and
// "" until then or when the set has none.
func (s *Server) clientDueDate(ctx context.Context, setID string) (string, error) {
	ok, err := s.hasColumn(ctx, "set_deadlines", clientDueColumn)
	if err != nil || !ok {
		return "", err
	}
	var d sql.NullTime
	if err := s.c.DB.QueryRowContext(ctx, `SELECT `+clientDueColumn+` FROM set_deadlines WHERE set_id = $1`, setID).Scan(&d); err != nil && !errors.Is(err, sql.ErrNoRows) {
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
