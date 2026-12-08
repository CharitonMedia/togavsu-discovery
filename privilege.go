package discovery

import (
	"context"
	"database/sql"
	"errors"
)

// Privilege: per-question claims, file privilege marks and the served privilege log all
// read and write privilege_entries. The log is one exhibit per matter.

type dbtx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// privilegeLogNumber returns the matter's privilege log exhibit number, taking the next
// number for the matter's side the first time. An unknown side asks and never guesses.
func (s *Server) privilegeLogNumber(ctx context.Context, tx *sql.Tx, tok, matterID string) (string, error) {
	var num sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT privilege_log_number FROM exhibit_counters WHERE matter_id = $1 FOR UPDATE`, matterID).Scan(&num)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if num.Valid && num.String != "" {
		return num.String, nil
	}
	side, err := s.matterSide(ctx, tok, matterID)
	if err != nil {
		return "", err
	}
	ord, err := s.nextOrdinal(ctx, tx, matterID)
	if err != nil {
		return "", err
	}
	n, err := renderExhibitNumber(side, ord)
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE exhibit_counters SET privilege_log_number = $2, privilege_log_ordinal = $3 WHERE matter_id = $1`, matterID, n, ord); err != nil {
		return "", err
	}
	// Entries made before the side was known take the number now.
	if _, err := tx.ExecContext(ctx, `UPDATE privilege_entries SET exhibit_number = $2, exhibit_ordinal = $3 WHERE matter_id = $1 AND exhibit_number = ''`, matterID, n, ord); err != nil {
		return "", err
	}
	return n, nil
}

// tryPrivilegeLogNumber is privilegeLogNumber when the side may not be known yet: the
// entry is kept and numbered later.
func (s *Server) tryPrivilegeLogNumber(ctx context.Context, tx *sql.Tx, tok, matterID string) (string, int, error) {
	n, err := s.privilegeLogNumber(ctx, tx, tok, matterID)
	var ie *inputError
	if errors.As(err, &ie) && ie.Code == "needs_client_position" {
		return "", zero, nil
	}
	if err != nil {
		return "", zero, err
	}
	var ord int
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE(privilege_log_ordinal, 0) FROM exhibit_counters WHERE matter_id = $1`, matterID).Scan(&ord)
	return n, ord, nil
}

// syncFilePrivilege keeps a file's privilege mark and its privilege entry as one fact:
// marking privileged adds the entry, any other mark removes it.
func (s *Server) syncFilePrivilege(ctx context.Context, tx *sql.Tx, tok, matterID, fileID, status, name, basis, userID string) error {
	if status != "privileged" {
		_, err := tx.ExecContext(ctx, `DELETE FROM privilege_entries WHERE matter_id = $1 AND file_id = $2 AND question_id IS NULL`, matterID, fileID)
		return err
	}
	var id string
	err := tx.QueryRowContext(ctx, `SELECT id FROM privilege_entries WHERE matter_id = $1 AND file_id = $2 AND question_id IS NULL`, matterID, fileID).Scan(&id)
	if err == nil {
		if basis != "" {
			_, err = tx.ExecContext(ctx, `UPDATE privilege_entries SET basis = $2, updated_at = $3 WHERE id = $1`, id, basis, s.now())
		}
		return err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	num, ord, err := s.tryPrivilegeLogNumber(ctx, tx, tok, matterID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO privilege_entries (id, matter_id, file_id, description, basis, exhibit_number, exhibit_ordinal, created_by, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,NULLIF($7,0),$8,$9,$9)`, s.id(), matterID, fileID, name, basis, num, ord, userID, s.now())
	return err
}

type setClaim struct {
	QuestionID, Number, Description, Basis string
}

// setPrivilegeLog reads a set's question claims and the matter's privilege log number,
// taking the next exhibit number if the log has none yet.
func (s *Server) setPrivilegeLog(ctx context.Context, tok string, set setRow) (string, []setClaim, error) {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT p.question_id, q.number, p.description, p.basis
  FROM privilege_entries p JOIN questions q ON q.id = p.question_id
 WHERE p.set_id = $1 ORDER BY q.sort_order, p.created_at`, set.ID)
	if err != nil {
		return "", nil, err
	}
	var claims []setClaim
	for rows.Next() {
		var c setClaim
		if err := rows.Scan(&c.QuestionID, &c.Number, &c.Description, &c.Basis); err != nil {
			rows.Close()
			return "", nil, err
		}
		claims = append(claims, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(claims) == zero {
		return "", nil, err
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", nil, err
	}
	defer tx.Rollback()
	num, err := s.privilegeLogNumber(ctx, tx, tok, set.MatterID)
	if err != nil {
		return "", nil, err
	}
	return num, claims, tx.Commit()
}
