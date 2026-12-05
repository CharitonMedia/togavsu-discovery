package discovery

import (
	"context"
	"fmt"
	"net/http"
)

func (s *Server) roleLabels(ctx context.Context) (client, firm, attorney string) {
	client, firm, attorney = "Client", "Firm", "attorney"
	st, err := s.settings(ctx)
	if err != nil {
		return client, firm, attorney
	}
	if v := st["client_role_label"]; v != "" {
		client = v
	}
	if v := st["firm_role_label"]; v != "" {
		firm = v
	}
	if v := st["attorney_role_label"]; v != "" {
		attorney = v
	}
	return client, firm, attorney
}

func (s *Server) flagsForMatter(ctx context.Context, matterID string) ([]string, error) {
	client, firm, attorney := s.roleLabels(ctx)
	f1 := client + " completed: review"
	f2 := firm + " reviewed: " + attorney + " review"
	f3 := client + " supplement: review"
	var flags []string
	err := s.c.DB.QueryRowContext(ctx, `
SELECT ARRAY_REMOVE(ARRAY[
  CASE WHEN EXISTS (
    SELECT 1 FROM sets ds WHERE ds.matter_id = $1 AND ds.direction = 'requests_received'
      AND ds.status = 'submitted' AND ds.firm_review_done_at IS NULL
  ) THEN $2 END,
  CASE WHEN EXISTS (
    SELECT 1 FROM sets ds WHERE ds.matter_id = $1 AND ds.direction = 'requests_received'
      AND ds.firm_review_done_at IS NOT NULL AND ds.attorney_approved_at IS NULL
  ) THEN $3 END,
  CASE WHEN EXISTS (
    SELECT 1 FROM supplements s JOIN sets ds ON ds.id = s.set_id
     WHERE ds.matter_id = $1 AND s.reviewed_at IS NULL
  ) THEN $4 END
], NULL) AS flags`, matterID, f1, f2, f3).Scan(textArray(&flags))
	if err != nil {
		return nil, err
	}
	return flags, nil
}

func (s *Server) matterFlags(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if _, err := s.requireMatter(r.Context(), v.Token, matterID); err != nil {
		s.fail(w, r, err)
		return
	}
	flags, err := s.flagsForMatter(r.Context(), matterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"flags": flags})
}

func (s *Server) setFlags(w http.ResponseWriter, r *http.Request, v viewer) {
	set, err := s.requireSet(r.Context(), v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	flags, err := s.flagsForMatter(r.Context(), set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"flags": flags, "matter_id": set.MatterID})
}

func flagLabel(client, firm, attorney, kind string) string {
	switch kind {
	case "client_completed":
		return fmt.Sprintf("%s completed: review", client)
	case "firm_reviewed":
		return fmt.Sprintf("%s reviewed: %s review", firm, attorney)
	case "client_supplement":
		return fmt.Sprintf("%s supplement: review", client)
	default:
		return kind
	}
}
