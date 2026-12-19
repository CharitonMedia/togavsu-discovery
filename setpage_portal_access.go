package discovery

import (
	"context"
	"net/http"
	"net/url"
)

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
		return portalAccess{Checked: true, Message: "This matter has no client party, so the set has no client recipient. Add the client to the matter first."}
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
const portalUnknown = "Discovery can't check the client's portal sign-in. The client needs the client-portal module and a portal sign-in to open the set."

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
