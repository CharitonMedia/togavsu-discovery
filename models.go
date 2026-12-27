package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"time"
)

type setRow struct {
	ID                  string
	MatterID            string
	SourceFileID        string
	Direction           string
	SetType             string
	TypeOverride        sql.NullString
	Status              string
	Title               string
	ServingParty        string
	DateServed          sql.NullTime
	ResponseDeadline    sql.NullTime
	DeadlineID          sql.NullString
	SharedAt            sql.NullTime
	SubmittedAt         sql.NullTime
	FirmReviewDoneAt    sql.NullTime
	AttorneyApprovedAt  sql.NullTime
	ServedAt            sql.NullTime
	ClientPositionAsked bool
	PartyRole           string
	Definitions         string
	Instructions        string
	// ParseFlag is the split's quality read with the requests: "" when the split read
	// the document completely, "empty" when it read no requests, "partial" when numbered
	// request lines went untaken. ParseMissed are their numbers; ParseReviewedAt stamps
	// the firm's review of a flagged parse.
	ParseFlag       string
	ParseMissed     []string
	ParseReviewedAt sql.NullTime
	// QuestionsRead says the questions (or their count) were read with the row: a row
	// built without them (a list row, a test fixture) is not judged on its count.
	QuestionsRead bool
	QuestionCount int
	Questions     []questionRow
}

// parseBlocked reports why a requests-received set's requests still need correction
// before the set goes to the client or is finalized: "empty" when the split read no
// requests (or the questions were read and the set holds none), "partial" when numbered
// requests went untaken and the firm hasn't reviewed the split, or "" when the set is
// clear to go on.
func (s setRow) parseBlocked() string {
	if s.Direction != "requests_received" || !s.QuestionsRead {
		return ""
	}
	if s.ParseFlag == "empty" || s.QuestionCount == zero {
		return "empty"
	}
	if s.ParseFlag == "partial" && !s.ParseReviewedAt.Valid {
		return "partial"
	}
	return ""
}

func (s setRow) EffectiveType() string {
	if s.TypeOverride.Valid && s.TypeOverride.String != "" {
		return s.TypeOverride.String
	}
	return s.SetType
}

type questionRow struct {
	ID                  string   `json:"id"`
	Number              string   `json:"number"`
	SortOrder           int      `json:"sort_order"`
	ItemType            string   `json:"item_type"`
	ExactText           string   `json:"exact_text"`
	PlainText           string   `json:"plain_text"`
	SubParts            []string `json:"sub_parts"`
	ObjectionFlags      []string `json:"objection_flags"`
	AnswerType          string   `json:"answer_type"`
	ValidationHint      string   `json:"validation_hint"`
	Hint                string   `json:"hint"`
	ClientAnswer        string   `json:"client_answer"`
	NotApplicableReason string   `json:"not_applicable_reason,omitempty"`
	AnswerState         string   `json:"answer_state"`
	ValidationStatus    string   `json:"validation_status"`
	ValidationMessage   string   `json:"validation_message"`
	ValidationMissing   string   `json:"validation_missing"`
	ReviewNotes         string   `json:"review_notes"`
	ComeBack            bool     `json:"come_back"`
	ObjectionText       string   `json:"objection_text"`
}

type setListItem struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	Deadline   string `json:"deadline"`
	MatterID   string `json:"matter_id"`
	MatterName string `json:"matter_name"`
}

type objectionRow struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Body  string `json:"body"`
}

type listPage struct {
	Limit  int
	Offset int
}

func parseListPage(limitStr, offsetStr string) listPage {
	p := listPage{Limit: listPageSize, Offset: zero}
	if n, err := strconv.Atoi(limitStr); err == nil && n > zero {
		p.Limit = n
		if p.Limit > listPageSize*(one+one) {
			p.Limit = listPageSize * (one + one)
		}
	}
	if n, err := strconv.Atoi(offsetStr); err == nil && n > zero {
		p.Offset = n
	}
	return p
}

func (s *Server) openSets(ctx context.Context, tok string, page listPage) ([]setListItem, error) {
	matters, err := s.visibleMatters(ctx, tok)
	if err != nil {
		return nil, err
	}
	ids := make([]string, zero, len(matters))
	for id := range matters {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT id, title, status, COALESCE(to_char(response_deadline, 'YYYY-MM-DD'), ''), matter_id
  FROM sets
 WHERE status NOT IN ('served', 'failed', 'source_trashed')
   AND matter_id = ANY($1::text[])
 ORDER BY response_deadline NULLS LAST, created_at
 LIMIT $2 OFFSET $3`, textArrayValue(ids), page.Limit, page.Offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []setListItem
	for rows.Next() {
		var it setListItem
		if err := rows.Scan(&it.ID, &it.Title, &it.Status, &it.Deadline, &it.MatterID); err != nil {
			return nil, err
		}
		it.MatterName = matterLine(matters[it.MatterID])
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Server) dueSets(ctx context.Context, tok string, days int, page listPage) ([]setListItem, error) {
	matters, err := s.visibleMatters(ctx, tok)
	if err != nil {
		return nil, err
	}
	ids := make([]string, zero, len(matters))
	for id := range matters {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT id, title, status, COALESCE(to_char(response_deadline, 'YYYY-MM-DD'), ''), matter_id
  FROM sets
 WHERE response_deadline IS NOT NULL
   AND response_deadline <= ($5::date + $1::int)
   AND status NOT IN ('served', 'attorney_approved')
   AND matter_id = ANY($2::text[])
 ORDER BY response_deadline
 LIMIT $3 OFFSET $4`, days, textArrayValue(ids), page.Limit, page.Offset, s.firmNow(ctx, tok).Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []setListItem
	for rows.Next() {
		var it setListItem
		if err := rows.Scan(&it.ID, &it.Title, &it.Status, &it.Deadline, &it.MatterID); err != nil {
			return nil, err
		}
		it.MatterName = matterLine(matters[it.MatterID])
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Server) setsForMatter(ctx context.Context, matterID string, page listPage) ([]setListItem, error) {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT id, title, status, COALESCE(to_char(response_deadline, 'YYYY-MM-DD'), ''), matter_id
  FROM sets WHERE matter_id = $1 ORDER BY created_at
 LIMIT $2 OFFSET $3`, matterID, page.Limit, page.Offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []setListItem
	for rows.Next() {
		var it setListItem
		if err := rows.Scan(&it.ID, &it.Title, &it.Status, &it.Deadline, &it.MatterID); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Server) loadSet(ctx context.Context, id string) (setRow, error) {
	var set setRow
	err := s.c.DB.QueryRowContext(ctx, `
SELECT s.id, s.matter_id, COALESCE(s.source_file_id, ''), s.direction, s.set_type, s.type_override, s.status, s.title, s.serving_party,
       s.date_served, s.response_deadline, s.deadline_id, s.shared_at, s.submitted_at, s.firm_review_done_at,
       s.attorney_approved_at, s.served_at, s.client_position_asked, s.party_role,
       COALESCE(t.definitions, ''), COALESCE(t.instructions, ''),
       s.parse_flag, s.parse_missed, s.parse_reviewed_at
  FROM sets s LEFT JOIN set_texts t ON t.set_id = s.id WHERE s.id = $1`, id).Scan(
		&set.ID, &set.MatterID, &set.SourceFileID, &set.Direction, &set.SetType, &set.TypeOverride, &set.Status, &set.Title, &set.ServingParty,
		&set.DateServed, &set.ResponseDeadline, &set.DeadlineID, &set.SharedAt, &set.SubmittedAt, &set.FirmReviewDoneAt,
		&set.AttorneyApprovedAt, &set.ServedAt, &set.ClientPositionAsked, &set.PartyRole,
		&set.Definitions, &set.Instructions,
		&set.ParseFlag, textArray(&set.ParseMissed), &set.ParseReviewedAt)
	if err == sql.ErrNoRows {
		return setRow{}, notFound()
	}
	if err != nil {
		return setRow{}, err
	}
	qs, err := s.loadQuestions(ctx, id)
	if err != nil {
		return setRow{}, err
	}
	set.Questions = qs
	set.QuestionsRead = true
	set.QuestionCount = len(qs)
	return set, nil
}

func (s *Server) loadQuestions(ctx context.Context, setID string) ([]questionRow, error) {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT id, number, sort_order, item_type, exact_text, plain_text, sub_parts, objection_flags, answer_type, validation_hint,
       client_answer, answer_state, COALESCE(validation_status, ''), validation_message, validation_missing,
       review_notes, come_back, objection_text, COALESCE(not_applicable_reason, '')
  FROM questions WHERE set_id = $1 ORDER BY sort_order`, setID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []questionRow
	for rows.Next() {
		var q questionRow
		var sub []byte
		var flagList []string
		if err := rows.Scan(&q.ID, &q.Number, &q.SortOrder, &q.ItemType, &q.ExactText, &q.PlainText, &sub, textArray(&flagList),
			&q.AnswerType, &q.ValidationHint, &q.ClientAnswer, &q.AnswerState, &q.ValidationStatus, &q.ValidationMessage,
			&q.ValidationMissing, &q.ReviewNotes, &q.ComeBack, &q.ObjectionText, &q.NotApplicableReason); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(sub, &q.SubParts)
		q.ObjectionFlags = flagList
		q.Hint = q.ValidationHint
		out = append(out, q)
	}
	return out, rows.Err()
}

func (s *Server) loadObjections(ctx context.Context) ([]objectionRow, error) {
	rows, err := s.c.DB.QueryContext(ctx, `SELECT key, label, body FROM objections WHERE active ORDER BY sort_order`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []objectionRow
	for rows.Next() {
		var o objectionRow
		if err := rows.Scan(&o.Key, &o.Label, &o.Body); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func nullTime(t time.Time) sql.NullTime {
	if t.IsZero() {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: t, Valid: true}
}
