package discovery

import (
	"context"
	"database/sql"
)

// requireMatter confirms the viewer may see the matter; core not_found/forbidden become
// the module's not_found (matter wall).
func (s *Server) requireMatter(ctx context.Context, tok, matterID string) (coreMatter, error) {
	if matterID == "" {
		return coreMatter{}, notFound()
	}
	m, err := s.getMatter(ctx, tok, matterID)
	if err != nil {
		return coreMatter{}, notFound()
	}
	return m, nil
}

// requireSet loads the set and confirms the viewer may see its matter.
func (s *Server) requireSet(ctx context.Context, tok, setID string) (setRow, error) {
	set, err := s.loadSet(ctx, setID)
	if err != nil {
		return setRow{}, err
	}
	if _, err := s.requireMatter(ctx, tok, set.MatterID); err != nil {
		return setRow{}, err
	}
	return set, nil
}

// requireQuestion verifies the question belongs to the set, then requireSet.
func (s *Server) requireQuestion(ctx context.Context, tok, setID, qid string) (setRow, questionRow, error) {
	set, err := s.requireSet(ctx, tok, setID)
	if err != nil {
		return setRow{}, questionRow{}, err
	}
	var q questionRow
	var found bool
	for _, row := range set.Questions {
		if row.ID == qid {
			q = row
			found = true
			break
		}
	}
	if !found {
		// loadQuestions may have been empty; check DB membership directly
		var n int
		err := s.c.DB.QueryRowContext(ctx, `SELECT 1 FROM questions WHERE id = $1 AND set_id = $2`, qid, setID).Scan(&n)
		if err == sql.ErrNoRows {
			return setRow{}, questionRow{}, notFound()
		}
		if err != nil {
			return setRow{}, questionRow{}, err
		}
		qs, err := s.loadQuestions(ctx, setID)
		if err != nil {
			return setRow{}, questionRow{}, err
		}
		for _, row := range qs {
			if row.ID == qid {
				return set, row, nil
			}
		}
		return setRow{}, questionRow{}, notFound()
	}
	return set, q, nil
}

// visibleMatterIDs lists every matter the viewer may see (paginated core list).
func (s *Server) visibleMatterIDs(ctx context.Context, tok string) (map[string]bool, error) {
	matters, err := s.visibleMatters(ctx, tok)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(matters))
	for id := range matters {
		out[id] = true
	}
	return out, nil
}

// visibleMatters is every matter the viewer can see, by id.
func (s *Server) visibleMatters(ctx context.Context, tok string) (map[string]coreMatter, error) {
	matters, err := listAll[coreMatter](ctx, s, "/api/v1/matters", nil, tok)
	if err != nil {
		return nil, err
	}
	out := make(map[string]coreMatter, len(matters))
	for _, m := range matters {
		out[m.ID] = m
	}
	return out, nil
}

// requireFileOnMatter loads the file and confirms it belongs to matterID and the wall.
func (s *Server) requireFileOnMatter(ctx context.Context, tok, matterID, fileID string) (coreFile, error) {
	if _, err := s.requireMatter(ctx, tok, matterID); err != nil {
		return coreFile{}, err
	}
	f, err := s.getFile(ctx, tok, fileID)
	if err != nil {
		return coreFile{}, notFound()
	}
	if f.matter() != matterID {
		return coreFile{}, notFound()
	}
	return f, nil
}

func filterSetsByVisible(sets []setListItem, visible map[string]bool) []setListItem {
	if visible == nil {
		return sets
	}
	out := make([]setListItem, 0, len(sets))
	for _, it := range sets {
		if visible[it.MatterID] {
			out = append(out, it)
		}
	}
	return out
}
