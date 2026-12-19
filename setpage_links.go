package discovery

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"time"
)

// The client link for a set (slice B, PRD-2 section 5).
//
// The core's portal link API (PRD-2 core change C2) doesn't serve a discovery link kind
// in the pinned core, so the module keeps a link record per set: set_shares. A
// set has at most one active link. Regenerate retires it and makes a new one; Revoke
// turns it off. The link is the client portal tab for the set with the link's id, so
// a client who opens an old link is refused, and once every link on a set is revoked or
// past its expiry the client is refused the set everywhere. A set shared before links
// existed (no rows) keeps working until staff make its first link.

// Client portal tab the link opens. The client side (slice D) declares this tab with
// the two params; the address works through the core's portal frame once it does.
const (
	clientLinkTab      = "answers"
	clientLinkSetParam = "set_id"
	clientLinkParam    = "share"
)

// fallbackClientLinkDays is client_link_days when the setting is missing: 30.
var fallbackClientLinkDays = fallbackResponseDays

// Link states as the panel and the JSON endpoint name them.
const (
	linkNone    = "none"
	linkActive  = "active"
	linkExpired = "expired"
	linkRevoked = "revoked"
)

// clientLinkPath is the client portal address of a set's link: a path on the firm's
// web address, which the core's mail turns into a full address.
func clientLinkPath(setID, shareID string) string {
	q := url.Values{clientLinkSetParam: {setID}, clientLinkParam: {shareID}}
	return "/portal/" + ID + "/" + clientLinkTab + "?" + q.Encode()
}

// shareRow is one link record.
type shareRow struct {
	ID           string
	Active       bool
	ExpiresAt    time.Time
	CreatedBy    string
	CreatedAt    time.Time
	SupersededAt sql.NullTime
	RevokedAt    sql.NullTime
	LastOpenedAt sql.NullTime
}

// state is the link's state at now.
func (sh shareRow) state(now time.Time) string {
	switch {
	case sh.RevokedAt.Valid:
		return linkRevoked
	case !sh.Active:
		return linkExpired
	case !now.Before(sh.ExpiresAt):
		return linkExpired
	}
	return linkActive
}

// shares is every link made for a set, newest first.
func (s *Server) shares(ctx context.Context, setID string) ([]shareRow, error) {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT id, active, expires_at, created_by, created_at, superseded_at, revoked_at, last_opened_at
  FROM set_shares WHERE set_id = $1 ORDER BY created_at DESC, id DESC`, setID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []shareRow
	for rows.Next() {
		var sh shareRow
		if err := rows.Scan(&sh.ID, &sh.Active, &sh.ExpiresAt, &sh.CreatedBy, &sh.CreatedAt, &sh.SupersededAt, &sh.RevokedAt, &sh.LastOpenedAt); err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	return out, rows.Err()
}

// Refusals a client sees when a link no longer opens the set.
var (
	errLinkExpired  = &inputError{Status: http.StatusGone, Code: "link_expired", Msg: "This link has expired. Ask the firm to send you a new one."}
	errLinkReplaced = &inputError{Status: http.StatusGone, Code: "link_replaced", Msg: "The firm sent you a newer link for these questions. Open the newest link they sent."}
	errLinkRevoked  = &inputError{Status: http.StatusForbidden, Code: "link_revoked", Msg: "The firm turned this link off. Call the firm if you still need to answer these questions."}
)

// linkVerdict decides whether a client may open a set given its links, newest first,
// and the link id the client came with ("" when they came another way). It returns
// the link to mark as opened.
func linkVerdict(shares []shareRow, shareID string, now time.Time) (string, error) {
	if len(shares) == zero {
		return "", nil // shared before links existed
	}
	if shareID != "" {
		for _, sh := range shares {
			if sh.ID != shareID {
				continue
			}
			switch {
			case sh.RevokedAt.Valid:
				return "", errLinkRevoked
			case sh.SupersededAt.Valid:
				return "", errLinkReplaced
			case sh.state(now) == linkExpired:
				return "", errLinkExpired
			}
			return sh.ID, nil
		}
		return "", notFound()
	}
	for _, sh := range shares {
		if sh.Active {
			if sh.state(now) == linkExpired {
				return "", errLinkExpired
			}
			return sh.ID, nil
		}
	}
	return "", errLinkRevoked
}

// clientShareKey carries the link id a client request came with.
type clientShareKey struct{}

// withClientShare keeps the request's link id (?share=) for clientMayOpen. The client
// guard calls it on every client route.
func withClientShare(r *http.Request) *http.Request {
	id := r.URL.Query().Get(clientLinkParam)
	if id == "" {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), clientShareKey{}, id))
}

func clientShareFrom(ctx context.Context) string {
	id, _ := ctx.Value(clientShareKey{}).(string)
	return id
}

// clientMayOpen is clientMay plus the set's client link: a client is refused a set
// whose link they came with is old, revoked or expired, and a set with no usable link.
// Firm viewers are never limited by links.
func (s *Server) clientMayOpen(ctx context.Context, v viewer, set setRow) error {
	if err := clientMay(v, set); err != nil {
		return err
	}
	if v.firm() {
		return nil
	}
	shares, err := s.shares(ctx, set.ID)
	if err != nil {
		return err
	}
	opened, err := linkVerdict(shares, clientShareFrom(ctx), s.now())
	if err != nil || opened == "" {
		return err
	}
	if _, err := s.c.DB.ExecContext(ctx, `UPDATE set_shares SET last_opened_at = $2 WHERE id = $1`, opened, s.now()); err != nil {
		s.logf("discovery: mark link opened: %v", err)
	}
	return nil
}

// clientLinkDays is the client_link_days setting.
func (s *Server) clientLinkDays(ctx context.Context) (int, error) {
	days, err := s.intSetting(ctx, "client_link_days")
	if err != nil {
		if errors.Is(err, errNoCore) {
			return fallbackClientLinkDays, nil
		}
		return zero, err
	}
	if days < one {
		return zero, unprocessable("client_link_days must be at least 1", nil)
	}
	return days, nil
}

// newShare retires the set's active link, if any, and makes a new one. With onlyIfNone
// it keeps an active link that hasn't expired and makes nothing.
func (s *Server) newShare(ctx context.Context, setID, userID string, onlyIfNone bool) error {
	days, err := s.clientLinkDays(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// One writer per set at a time, so two presses can't both make a link.
	if _, err := tx.ExecContext(ctx, `SELECT id FROM sets WHERE id = $1 FOR UPDATE`, setID); err != nil {
		return err
	}
	if onlyIfNone {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM set_shares WHERE set_id = $1 AND active AND expires_at > $2`, setID, now).Scan(&n); err != nil {
			return err
		}
		if n > zero {
			return tx.Commit()
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE set_shares SET active = false, superseded_at = $2 WHERE set_id = $1 AND active`, setID, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO set_shares (id, set_id, active, expires_at, created_by, created_at) VALUES ($1, $2, true, $3, $4, $5)`,
		s.id(), setID, now.AddDate(zero, zero, days), userID, now); err != nil {
		return err
	}
	return tx.Commit()
}

// revokeShare turns the set's link off. A set with no active link gets a revoked
// record, so a set shared before links existed is closed too.
func (s *Server) revokeShare(ctx context.Context, setID, userID string) error {
	now := s.now()
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT id FROM sets WHERE id = $1 FOR UPDATE`, setID); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE set_shares SET active = false, revoked_at = $2, revoked_by = $3 WHERE set_id = $1 AND active`, setID, now, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == int64(zero) {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO set_shares (id, set_id, active, expires_at, created_by, created_at, revoked_at, revoked_by)
VALUES ($1, $2, false, $3, $4, $3, $3, $4)`, s.id(), setID, now, userID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// clientLink is the send panel's link, as the page and getClientLink show it.
type clientLink struct {
	State        string     `json:"state"`
	ShareID      string     `json:"share_id,omitempty"`
	LinkPath     string     `json:"link_path,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	CreatedAt    *time.Time `json:"created_at,omitempty"`
	CreatedBy    string     `json:"created_by,omitempty"`
	RevokedAt    *time.Time `json:"revoked_at,omitempty"`
	LastOpenedAt *time.Time `json:"last_opened_at,omitempty"`
	Shared       bool       `json:"shared"`
	Legacy       bool       `json:"shared_before_links"`
}

// Times as the panel reads them, in the firm's time zone.
type linkTimes struct {
	Expires, Created, Revoked, Opened string
}

func (l clientLink) times(loc *time.Location) linkTimes {
	f := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.In(loc).Format("Jan 2, 2006 at 3:04 PM")
	}
	return linkTimes{Expires: f(l.ExpiresAt), Created: f(l.CreatedAt), Revoked: f(l.RevokedAt), Opened: f(l.LastOpenedAt)}
}

// linkStatus is the set's newest link and its state.
func (s *Server) linkStatus(ctx context.Context, set setRow) (clientLink, error) {
	shares, err := s.shares(ctx, set.ID)
	if err != nil {
		return clientLink{}, err
	}
	out := clientLink{State: linkNone, Shared: set.SharedAt.Valid, Legacy: set.SharedAt.Valid && len(shares) == zero}
	if len(shares) == zero {
		return out, nil
	}
	sh := shares[zero]
	t := func(v time.Time) *time.Time { return &v }
	nt := func(v sql.NullTime) *time.Time {
		if !v.Valid {
			return nil
		}
		return t(v.Time)
	}
	out.State = sh.state(s.now())
	out.ShareID, out.CreatedBy = sh.ID, sh.CreatedBy
	out.ExpiresAt, out.CreatedAt = t(sh.ExpiresAt), t(sh.CreatedAt)
	out.RevokedAt, out.LastOpenedAt = nt(sh.RevokedAt), nt(sh.LastOpenedAt)
	// Last opened is the newest open of any of the set's links.
	for _, o := range shares {
		if o.LastOpenedAt.Valid && (out.LastOpenedAt == nil || o.LastOpenedAt.Time.After(*out.LastOpenedAt)) {
			out.LastOpenedAt = t(o.LastOpenedAt.Time)
		}
	}
	if out.State != linkRevoked {
		out.LinkPath = clientLinkPath(set.ID, sh.ID)
	}
	return out, nil
}

// clientSet is requireSet for the send panel: requests received only.
func (s *Server) clientSet(ctx context.Context, tok, id string) (setRow, error) {
	set, err := s.requireSet(ctx, tok, id)
	if err != nil {
		return setRow{}, err
	}
	if set.Direction != "requests_received" {
		return setRow{}, conflict("only requests the firm's client answers go to the client")
	}
	return set, nil
}

func (s *Server) getClientLink(w http.ResponseWriter, r *http.Request, v viewer) {
	set, err := s.clientSet(r.Context(), v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	link, err := s.linkStatus(r.Context(), set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	access := s.portalAccess(r.Context(), v.Token, set.MatterID)
	writeJSON(w, http.StatusOK, map[string]any{"link": link, "client_portal": access})
}

func (s *Server) regenerateClientLink(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.clientSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !set.SharedAt.Valid {
		s.fail(w, r, conflict("send the set to the client first"))
		return
	}
	if err := s.newShare(ctx, set.ID, v.UserID, false); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.writeEvent(ctx, v.Token, "discovery.shared", set.MatterID, "Made a new client link for a discovery set"); err != nil {
		s.logf("discovery: writeEvent link: %v", err)
	}
	link, err := s.linkStatus(ctx, set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"link": link})
}

func (s *Server) revokeClientLink(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.clientSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.revokeShare(ctx, set.ID, v.UserID); err != nil {
		s.fail(w, r, err)
		return
	}
	link, err := s.linkStatus(ctx, set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"link": link})
}

// portalAccess is whether the matter's client has a client portal sign-in, the one
// part of the portal the pinned core lets a module check.
type portalAccess struct {
	Checked   bool   `json:"checked"`
	HasAccess bool   `json:"has_access"`
	Message   string `json:"message"`
}

func (s *Server) portalAccess(ctx context.Context, tok, matterID string) portalAccess {
	contacts, err := s.clientContacts(ctx, tok, matterID)
	if err != nil {
		return portalAccess{Message: portalUnknown}
	}
	if len(contacts) == zero {
		return portalAccess{Checked: true, Message: "This matter has no client party, so no one can open the link. Add the client to the matter first."}
	}
	checked := false
	for _, id := range contacts {
		var acc struct {
			Active bool `json:"active"`
		}
		err := s.call(ctx, http.MethodGet, "/api/v1/client-access?contact_id="+url.QueryEscape(id), tok, nil, &acc)
		switch {
		case err == nil && acc.Active:
			return portalAccess{Checked: true, HasAccess: true, Message: "The client has a client portal sign-in."}
		case err == nil, isStatus(err, http.StatusNotFound):
			checked = true
		}
	}
	if !checked {
		return portalAccess{Message: portalUnknown}
	}
	return portalAccess{Checked: true, Message: "The client has no client portal sign-in yet. Give access from the matter's Portal access panel in the client-portal module; install client-portal first if the firm doesn't have it."}
}

// portalUnknown is what the panel says when the client's portal access can't be read.
const portalUnknown = "Discovery can't check the client's portal sign-in. The client needs the client-portal module and a portal sign-in to open this link."

// clientContacts is the matter's client parties, primary first.
func (s *Server) clientContacts(ctx context.Context, tok, matterID string) ([]string, error) {
	parties, err := listAll[coreParty](ctx, s, "/api/v1/matter-parties", url.Values{"matter_id": {matterID}}, tok)
	if err != nil {
		return nil, err
	}
	var primary, rest []string
	for _, p := range parties {
		if p.Role != "client" {
			continue
		}
		if p.Primary {
			primary = append(primary, p.ContactID)
		} else {
			rest = append(rest, p.ContactID)
		}
	}
	return append(primary, rest...), nil
}
