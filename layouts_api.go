package discovery

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// The layout agent endpoints (routes_layouts.go). Each calls the core's module layout
// API as the viewer the context token names and answers the core's arrangement after
// the change, or {"acknowledged": true} when the core answers only that.

type layoutPanelInput struct {
	Past string `json:"past"`
}

type layoutSaveInput struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
}

type layoutRenameInput struct {
	Name string `json:"name"`
}

type layoutResetInput struct {
	SetupID string `json:"setup_id"`
}

type layoutRoleInput struct {
	Role string `json:"role"`
}

// layoutOps are the panel changes the core takes.
var layoutOps = map[string]bool{
	modulekit.PanelHide: true, modulekit.PanelShow: true, modulekit.PanelUp: true,
	modulekit.PanelDown: true, modulekit.PanelSide: true, modulekit.PanelMain: true,
}

// layoutCall runs one layout change for the request's {page}: a page the module doesn't
// declare is not found, and a module with no core address or token answers that the
// core can't be reached.
func (s *Server) layoutCall(w http.ResponseWriter, r *http.Request, call func(ctx context.Context, c modulekit.LayoutClient, tok, page string) (modulekit.LayoutArrangement, error)) {
	page := r.PathValue("page")
	if !isLayoutPage(page) {
		s.fail(w, r, notFound())
		return
	}
	if !s.layoutReady() {
		s.fail(w, r, errLayoutUnavailable)
		return
	}
	c := s.layoutClient()
	ctx := r.Context()
	if key := r.Header.Get(idempotencyHeader); key != "" {
		// The caller's Idempotency-Key goes to the core with the change, so a retried
		// change is made once.
		c.HTTP = withIdempotencyKey(c.HTTP)
		ctx = context.WithValue(ctx, idempotencyKeyCtx{}, key)
	}
	a, err := call(ctx, c, contextToken(r), page)
	if err != nil {
		s.fail(w, r, layoutError(err))
		return
	}
	if a.Page == "" {
		// The core answered {"acknowledged": true}: the change is made, and the
		// module's token may not read the arrangement back.
		writeJSON(w, http.StatusOK, map[string]any{"acknowledged": true})
		return
	}
	writeJSON(w, http.StatusOK, a)
}

// idempotencyHeader is the header an agent sends so a retried change runs once.
const idempotencyHeader = "Idempotency-Key"

type idempotencyKeyCtx struct{}

// withIdempotencyKey is client with a transport that sends the request context's
// Idempotency-Key to the core.
func withIdempotencyKey(client *http.Client) *http.Client {
	out := http.Client{}
	if client != nil {
		out = *client
	}
	base := out.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	out.Transport = idempotencyTransport{base: base}
	return &out
}

type idempotencyTransport struct{ base http.RoundTripper }

func (t idempotencyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if key, ok := req.Context().Value(idempotencyKeyCtx{}).(string); ok && key != "" {
		req = req.Clone(req.Context())
		req.Header.Set(idempotencyHeader, key)
	}
	return t.base.RoundTrip(req)
}

// errLayoutUnavailable is the answer when the module has no core address or token.
var errLayoutUnavailable = errors.New("discovery: the core's layout API is not configured")

// layoutError maps the core's refusal to the module's error shape: validation 422,
// forbidden and scope_denied 403, not_found 404, layout_limit, conflict (a setup name
// already used) and idempotency_conflict 409, unauthenticated 401. Anything else is the
// core being unreachable.
func layoutError(err error) error {
	code := modulekit.Code(err)
	msg := layoutMessage(err, code)
	switch code {
	case "validation":
		return unprocessable(msg, nil)
	case "forbidden":
		return forbidden(msg)
	case "not_found":
		return notFound()
	case "layout_limit":
		return &inputError{Status: http.StatusConflict, Code: "layout_limit", Msg: msg}
	case "conflict":
		return conflict(msg)
	case "idempotency_conflict":
		return &inputError{Status: http.StatusConflict, Code: "idempotency_conflict", Msg: msg}
	case "scope_denied":
		return &inputError{Status: http.StatusForbidden, Code: "scope_denied", Msg: msg}
	case "unauthenticated":
		return errNoViewer
	}
	return err
}

// layoutMessage is the core's message for a refusal, which is written for the person.
func layoutMessage(err error, code string) string {
	for e := err; e != nil; e = errors.Unwrap(e) {
		text := e.Error()
		if rest, ok := strings.CutPrefix(text, code+": "); ok && code != "" {
			return rest
		}
	}
	return "the core refused the layout change"
}

func (s *Server) getScreenLayout(w http.ResponseWriter, r *http.Request, _ viewer) {
	s.layoutCall(w, r, func(ctx context.Context, c modulekit.LayoutClient, tok, page string) (modulekit.LayoutArrangement, error) {
		return c.Arrangement(ctx, tok, page)
	})
}

func (s *Server) changeScreenLayoutPanel(w http.ResponseWriter, r *http.Request, _ viewer) {
	var in layoutPanelInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	op := r.PathValue("op")
	if !layoutOps[op] {
		s.fail(w, r, unprocessable("op must be hide, show, up, down, side or main", nil))
		return
	}
	s.layoutCall(w, r, func(ctx context.Context, c modulekit.LayoutClient, tok, page string) (modulekit.LayoutArrangement, error) {
		return c.PanelOp(ctx, tok, page, r.PathValue("panel"), op, in.Past)
	})
}

func (s *Server) saveScreenLayoutSetup(w http.ResponseWriter, r *http.Request, _ viewer) {
	var in layoutSaveInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if strings.TrimSpace(in.Name) == "" {
		s.fail(w, r, unprocessable("name is required", nil))
		return
	}
	s.layoutCall(w, r, func(ctx context.Context, c modulekit.LayoutClient, tok, page string) (modulekit.LayoutArrangement, error) {
		return c.SaveSetup(ctx, tok, page, strings.TrimSpace(in.Name), in.Default)
	})
}

func (s *Server) applyScreenLayoutSetup(w http.ResponseWriter, r *http.Request, _ viewer) {
	s.layoutCall(w, r, func(ctx context.Context, c modulekit.LayoutClient, tok, page string) (modulekit.LayoutArrangement, error) {
		return c.ApplySetup(ctx, tok, page, modulekit.ID(r.PathValue("setup_id")))
	})
}

func (s *Server) defaultScreenLayoutSetup(w http.ResponseWriter, r *http.Request, _ viewer) {
	s.layoutCall(w, r, func(ctx context.Context, c modulekit.LayoutClient, tok, page string) (modulekit.LayoutArrangement, error) {
		return c.DefaultSetup(ctx, tok, page, modulekit.ID(r.PathValue("setup_id")))
	})
}

func (s *Server) renameScreenLayoutSetup(w http.ResponseWriter, r *http.Request, _ viewer) {
	var in layoutRenameInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if strings.TrimSpace(in.Name) == "" {
		s.fail(w, r, unprocessable("name is required", nil))
		return
	}
	s.layoutCall(w, r, func(ctx context.Context, c modulekit.LayoutClient, tok, page string) (modulekit.LayoutArrangement, error) {
		return c.RenameSetup(ctx, tok, page, strings.TrimSpace(in.Name), modulekit.ID(r.PathValue("setup_id")))
	})
}

func (s *Server) overwriteScreenLayoutSetup(w http.ResponseWriter, r *http.Request, _ viewer) {
	s.layoutCall(w, r, func(ctx context.Context, c modulekit.LayoutClient, tok, page string) (modulekit.LayoutArrangement, error) {
		return c.OverwriteSetup(ctx, tok, page, modulekit.ID(r.PathValue("setup_id")))
	})
}

func (s *Server) deleteScreenLayoutSetup(w http.ResponseWriter, r *http.Request, _ viewer) {
	s.layoutCall(w, r, func(ctx context.Context, c modulekit.LayoutClient, tok, page string) (modulekit.LayoutArrangement, error) {
		return c.DeleteSetup(ctx, tok, page, modulekit.ID(r.PathValue("setup_id")))
	})
}

func (s *Server) resetScreenLayout(w http.ResponseWriter, r *http.Request, _ viewer) {
	var in layoutResetInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	s.layoutCall(w, r, func(ctx context.Context, c modulekit.LayoutClient, tok, page string) (modulekit.LayoutArrangement, error) {
		return c.Reset(ctx, tok, page, modulekit.ID(in.SetupID))
	})
}

func (s *Server) setScreenRoleLayout(w http.ResponseWriter, r *http.Request, _ viewer) {
	var in layoutRoleInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if strings.TrimSpace(in.Role) == "" {
		s.fail(w, r, unprocessable("role is required", nil))
		return
	}
	s.layoutCall(w, r, func(ctx context.Context, c modulekit.LayoutClient, tok, page string) (modulekit.LayoutArrangement, error) {
		return c.SetRoleLayout(ctx, tok, page, strings.TrimSpace(in.Role))
	})
}
