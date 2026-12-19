package discovery

import (
	"context"
	"fmt"
)

// The setup checklist's lines for firm checklists and local rules (slice K's
// registerSetupStatus): Done once the firm has saved a checklist, or has a court's
// local rules read.
func init() {
	registerSetupStatus("checklists", (*Server).checklistsSetupStatus)
	registerSetupStatus("local_rules", (*Server).localRulesSetupStatus)
}

func (s *Server) checklistsSetupStatus(ctx context.Context) (bool, string, error) {
	var n int
	if err := s.c.DB.QueryRowContext(ctx, `SELECT count(*) FROM checklists WHERE state = 'saved'`).Scan(&n); err != nil {
		return false, "", err
	}
	switch n {
	case zero:
		return false, "", nil
	case one:
		return true, "1 checklist saved.", nil
	}
	return true, fmt.Sprintf("%d checklists saved.", n), nil
}

func (s *Server) localRulesSetupStatus(ctx context.Context) (bool, string, error) {
	var parsed, waiting int
	if err := s.c.DB.QueryRowContext(ctx, `
SELECT count(*) FILTER (WHERE status = 'parsed'), count(*) FILTER (WHERE status <> 'parsed') FROM local_rule_courts`).Scan(&parsed, &waiting); err != nil {
		return false, "", err
	}
	if parsed == zero {
		if waiting > zero {
			return false, "Rules are uploaded but not read yet.", nil
		}
		return false, "", nil
	}
	courts := "1 court"
	if parsed != one {
		courts = fmt.Sprintf("%d courts", parsed)
	}
	return true, "Rules read for " + courts + ".", nil
}
