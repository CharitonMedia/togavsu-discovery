package discovery

import (
	"net/http"
	"regexp"
	"strings"
)

// The objection library screen: every objection with its wording and a preview, plus
// add, edit and remove. The wording can use {{party}} (the client's caption role) and
// {{request_noun}} (the request's kind), filled by fillObjection.

// objectionView is one objection with its wording filled for a sample request.
type objectionView struct {
	objectionRow
	Preview string
}

// objectionPreview fills wording the way a response does, for a petitioner's
// interrogatory.
func objectionPreview(body string) string {
	return fillObjection(body, "Petitioner", "interrogatory")
}

var objectionKeyRE = regexp.MustCompile(`[^a-z0-9]+`)

// objectionKey is a library key made from a label: "Assumes facts" is assumes_facts.
func objectionKey(label string) string {
	return strings.Trim(objectionKeyRE.ReplaceAllString(strings.ToLower(label), "_"), "_")
}

// saveObjectionInput is the body saveObjection reads.
type saveObjectionInput struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Body  string `json:"body"`
}

// saveObjection adds an objection, or saves one already in the library when key names
// it. A removed objection added again comes back with the new wording.
func (s *Server) saveObjection(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	var in saveObjectionInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	in.Label, in.Body = strings.TrimSpace(in.Label), strings.TrimSpace(in.Body)
	if in.Label == "" || in.Body == "" {
		s.fail(w, r, unprocessable("Give the objection a name and its wording.", map[string]any{"fields": []string{"label", "body"}}))
		return
	}
	key, editing := objectionKey(in.Key), strings.TrimSpace(in.Key) != ""
	if key == "" {
		key = objectionKey(in.Label)
	}
	if key == "" {
		s.fail(w, r, unprocessable("Give the objection a name with letters or numbers.", map[string]any{"field": "label"}))
		return
	}
	if !editing {
		var active bool
		err := s.c.DB.QueryRowContext(ctx, `SELECT active FROM objections WHERE key = $1`, key).Scan(&active)
		if err == nil && active {
			s.fail(w, r, conflict("An objection with this name is already in the library. Edit it there."))
			return
		}
	}
	_, err := s.c.DB.ExecContext(ctx, `
INSERT INTO objections (id, key, label, body, sort_order, active, updated_at)
VALUES ($1,$2,$3,$4,(SELECT COALESCE(MAX(sort_order),0)+1 FROM objections),true,$5)
ON CONFLICT (key) DO UPDATE SET label = EXCLUDED.label, body = EXCLUDED.body, active = true, updated_at = EXCLUDED.updated_at`,
		"obj_"+s.id(), key, in.Label, in.Body, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	status := http.StatusCreated
	if editing {
		status = http.StatusOK
	}
	s.done(w, r, status, map[string]any{"key": key, "label": in.Label, "body": in.Body, "preview": objectionPreview(in.Body), "message": in.Label + " saved"})
}

// removeObjection takes an objection out of the library. Responses already made keep
// their text; the objection is no longer offered.
func (s *Server) removeObjection(w http.ResponseWriter, r *http.Request, v viewer) {
	res, err := s.c.DB.ExecContext(r.Context(), `UPDATE objections SET active = false, updated_at = $2 WHERE key = $1 AND active`, r.PathValue("key"), s.now())
	if err == nil {
		err = setupOneRow(res)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"key": r.PathValue("key"), "message": "Objection removed"})
}

// previewObjection fills wording with a party role and request kind.
func (s *Server) previewObjection(w http.ResponseWriter, r *http.Request, v viewer) {
	q := r.URL.Query()
	party, kind := q.Get("party"), q.Get("item_type")
	if party == "" {
		party = "Petitioner"
	}
	if kind == "" {
		kind = "interrogatory"
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": fillObjection(q.Get("body"), party, kind), "party": party, "item_type": kind})
}

func (s *Server) objectionViews(r *http.Request) ([]objectionView, error) {
	s.ensureSeed(r.Context())
	objs, err := s.loadObjections(r.Context())
	if err != nil {
		return nil, err
	}
	out := make([]objectionView, zero, len(objs))
	for _, o := range objs {
		out = append(out, objectionView{objectionRow: o, Preview: objectionPreview(o.Body)})
	}
	return out, nil
}
