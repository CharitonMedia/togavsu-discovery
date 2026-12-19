package discovery

import (
	"context"
	"database/sql"
	"sync"
)

// Columns other build slices add on other branches. The response honors each one
// only when the database has it, so the export is the same as before until it ships:
//   - sets.no_objections: the firm agreed to answer without objections; no objection
//     text goes into the response.
//   - questions.not_applicable and questions.not_applicable_reason: the client said the
//     request doesn't apply; the response prints "Not applicable:" and the reason.
//
// The database is asked once per connection pool, and the answer is kept.

type optionalColumns struct {
	NoObjections  bool
	NotApplicable bool
}

var optionalColumnCache sync.Map // *sql.DB to optionalColumns

func (s *Server) optionalColumns(ctx context.Context) optionalColumns {
	if s.c.DB == nil {
		return optionalColumns{}
	}
	if v, ok := optionalColumnCache.Load(s.c.DB); ok {
		return v.(optionalColumns)
	}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT table_name, column_name FROM information_schema.columns
 WHERE table_schema = ANY(current_schemas(false))
   AND ((table_name = 'sets' AND column_name = 'no_objections')
     OR (table_name = 'questions' AND column_name IN ('not_applicable', 'not_applicable_reason')))`)
	if err != nil {
		return optionalColumns{}
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			return optionalColumns{}
		}
		have[table+"."+column] = true
	}
	if rows.Err() != nil {
		return optionalColumns{}
	}
	out := optionalColumns{
		NoObjections:  have["sets.no_objections"],
		NotApplicable: have["questions.not_applicable"] && have["questions.not_applicable_reason"],
	}
	optionalColumnCache.Store(s.c.DB, out)
	return out
}

// responseNoObjections reads sets.no_objections when the column exists.
func (s *Server) responseNoObjections(ctx context.Context, setID string) bool {
	if setID == "" || !s.optionalColumns(ctx).NoObjections {
		return false
	}
	var on sql.NullBool
	if err := s.c.DB.QueryRowContext(ctx, `SELECT no_objections FROM sets WHERE id = $1`, setID).Scan(&on); err != nil {
		return false
	}
	return on.Valid && on.Bool
}

// notApplicable reads each question's Not applicable mark and reason when the columns
// exist: question id to reason, for the questions marked.
func (s *Server) notApplicable(ctx context.Context, setID string) map[string]string {
	out := map[string]string{}
	if setID == "" || !s.optionalColumns(ctx).NotApplicable {
		return out
	}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT id, COALESCE(not_applicable_reason, '') FROM questions WHERE set_id = $1 AND not_applicable`, setID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, reason string
		if rows.Scan(&id, &reason) == nil {
			out[id] = reason
		}
	}
	return out
}
