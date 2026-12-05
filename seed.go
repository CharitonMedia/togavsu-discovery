package discovery

import (
	"context"
)

func (s *Server) ensureSeed(ctx context.Context) {
	if s.c.DB == nil {
		return
	}
	now := s.now()
	defaults := []struct {
		id, key, label, body string
		ord                  int
	}{
		{"obj_overbroad", "overbroad", "Overbroad", "This {{request_noun}} is overbroad.", one},
		{"obj_vague", "vague", "Vague", "This {{request_noun}} is vague and ambiguous.", one + one},
		{"obj_compound", "compound", "Compound", "This {{request_noun}} is compound.", one + one + one},
		{"obj_privileged", "privileged", "Privileged", "This {{request_noun}} seeks information protected by privilege.", one + one + one + one},
		{"obj_relevance", "relevance", "Relevance", "This {{request_noun}} seeks information that is not relevant.", one + one + one + one + one},
		{"obj_burdensome", "burdensome", "Burdensome", "This {{request_noun}} is unduly burdensome.", one + one + one + one + one + one},
		{"obj_assumes", "assumes_facts", "Assumes facts", "This {{request_noun}} assumes facts not in evidence.", one + one + one + one + one + one + one},
		{"obj_legal", "legal_conclusion", "Legal conclusion", "This {{request_noun}} calls for a legal conclusion.", one + one + one + one + one + one + one + one},
	}
	for _, d := range defaults {
		_, err := s.c.DB.ExecContext(ctx, `
INSERT INTO objections (id, key, label, body, sort_order, active, updated_at)
VALUES ($1,$2,$3,$4,$5,true,$6)
ON CONFLICT (key) DO NOTHING`, d.id, d.key, d.label, d.body, d.ord, now)
		if err != nil {
			s.c.Log.Printf("discovery: seed objection %s: %v", d.key, err)
		}
	}
}
