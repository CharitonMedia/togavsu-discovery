package acceptance

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// clientLinkState reads the set's client link as who.
func (k *kit) clientLinkState(who, matter, setID string) (link map[string]any, portal map[string]any) {
	k.t.Helper()
	var out struct {
		Link   map[string]any `json:"link"`
		Portal map[string]any `json:"client_portal"`
	}
	k.decode(k.want(k.do(who, "GET", "/api/sets/"+setID+"/client-link", matter, nil), http.StatusOK), &out)
	return out.Link, out.Portal
}

// shareOf is the link id in a client link path.
func shareOf(t *testing.T, path string) string {
	t.Helper()
	u, err := url.Parse(path)
	if err != nil || u.Query().Get("share") == "" {
		t.Fatalf("not a client link: %q", path)
	}
	return u.Query().Get("share")
}

// clientOpens is the client opening the set's page with a link id.
func (k *kit) clientOpens(matter, setID, share string) coretest.Resp {
	k.t.Helper()
	return k.do(coretest.ClientRole, "GET", "/client/sets/"+setID+"?share="+url.QueryEscape(share), matter, nil)
}

// MOD-DSC-23 The client link can be copied, regenerated (old link refused) and revoked.
func TestMODDSC23ClientLink(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()

	// Before the set goes to the client there is no link, and Regenerate refuses.
	link, _ := k.clientLinkState(coretest.Staff, matter, setID)
	if link["state"] != "none" {
		t.Fatalf("an unsent set has a link: %v", link)
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/client-link/regenerate", matter, nil), http.StatusConflict)

	// Send to client makes the first link; staff press it, as anyone on staff may.
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/share", matter, nil), http.StatusOK)
	link, portal := k.clientLinkState(coretest.Staff, matter, setID)
	first := shareOf(t, str(link["link_path"]))
	if link["state"] != "active" || str(link["expires_at"]) == "" || link["last_opened_at"] != nil {
		t.Fatalf("the first link: %v", link)
	}
	if !strings.HasPrefix(str(link["link_path"]), "/portal/discovery/") {
		t.Fatalf("the link isn't a client portal address: %v", link["link_path"])
	}
	if _, ok := portal["message"]; !ok {
		t.Fatalf("the panel doesn't say whether the client has a portal sign-in: %v", portal)
	}
	// Sending again keeps the same link.
	k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/share", matter, nil), http.StatusOK)
	if again, _ := k.clientLinkState(coretest.Staff, matter, setID); shareOf(t, str(again["link_path"])) != first {
		t.Fatal("sending the set again replaced its link")
	}

	// Copy: the Client tab shows the link in a field with a Copy button.
	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"?tab=client", matter, nil), http.StatusOK).Body
	for _, want := range []string{`id="client-link"`, "data-setpage-copy", "Copy link", html.EscapeString(str(link["link_path"])), "Regenerate link", "Revoke link", "Not opened yet"} {
		if !strings.Contains(page, want) {
			t.Errorf("the Client tab lacks %q", want)
		}
	}
	if strings.Contains(page, "<no value>") {
		t.Error("the Client tab printed <no value>")
	}

	// The client opens the link; the panel shows when.
	k.want(k.clientOpens(matter, setID, first), http.StatusOK)
	if link, _ = k.clientLinkState(coretest.Staff, matter, setID); link["last_opened_at"] == nil {
		t.Fatal("opening the link wasn't recorded")
	}
	if page := k.do(coretest.Staff, "GET", "/sets/"+setID+"?tab=client", matter, nil).Body; strings.Contains(page, "Not opened yet") {
		t.Error("the panel doesn't show when the client opened the link")
	}

	// Regenerate: a new link opens the set, the old one is refused.
	r := k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/client-link/regenerate", matter, nil), http.StatusOK)
	var regen struct {
		Link map[string]any `json:"link"`
	}
	k.decode(r, &regen)
	second := shareOf(t, str(regen.Link["link_path"]))
	if second == first || regen.Link["state"] != "active" {
		t.Fatalf("regenerate didn't make a new link: %v", regen.Link)
	}
	old := k.want(k.clientOpens(matter, setID, first), http.StatusGone)
	if !strings.Contains(old.Body, "newer link") {
		t.Errorf("the old link's refusal doesn't say why: %s", old.Body)
	}
	k.want(k.clientOpens(matter, setID, second), http.StatusOK)
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{"answer": "Cleo Client, 1 Test Lane, Testcounty"}), http.StatusOK)
	k.want(k.clientOpens(matter, setID, "no-such-link"), http.StatusNotFound)

	// Revoke: the client can't open the set by any link or save an answer.
	r = k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/client-link/revoke", matter, nil), http.StatusOK)
	var rev struct {
		Link map[string]any `json:"link"`
	}
	k.decode(r, &rev)
	if rev.Link["state"] != "revoked" || rev.Link["link_path"] != nil {
		t.Fatalf("a revoked link still shows: %v", rev.Link)
	}
	k.want(k.clientOpens(matter, setID, second), http.StatusForbidden)
	k.want(k.do(coretest.ClientRole, "GET", "/api/sets/"+setID+"/client", matter, nil), http.StatusForbidden)
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{"answer": "Changed"}), http.StatusForbidden)
	// Firm staff still read the set.
	k.want(k.do(coretest.Staff, "GET", "/sets/"+setID, matter, nil), http.StatusOK)
	if page := k.do(coretest.Staff, "GET", "/sets/"+setID+"?tab=client", matter, nil).Body; !strings.Contains(page, "The link is off") || !strings.Contains(page, "Make a new link") {
		t.Error("the Client tab doesn't say the link is off")
	}

	// A new link lets the client back in; the revoked one stays refused.
	r = k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/client-link/regenerate", matter, nil), http.StatusOK)
	k.decode(r, &regen)
	third := shareOf(t, str(regen.Link["link_path"]))
	k.want(k.clientOpens(matter, setID, third), http.StatusOK)
	k.want(k.clientOpens(matter, setID, second), http.StatusForbidden)

	// An expired link is refused until staff make a new one.
	db := k.ModuleDB("discovery")
	if _, err := db.Exec(`UPDATE set_shares SET expires_at = now() - interval '1 minute' WHERE id = $1`, third); err != nil {
		t.Fatal(err)
	}
	k.want(k.clientOpens(matter, setID, third), http.StatusGone)
	k.want(k.do(coretest.ClientRole, "GET", "/api/sets/"+setID+"/client", matter, nil), http.StatusGone)
	if link, _ = k.clientLinkState(coretest.Staff, matter, setID); link["state"] != "expired" {
		t.Fatalf("an expired link reads %v", link["state"])
	}
	if k.moduleCount(`SELECT count(*) FROM set_shares WHERE set_id = $1 AND active`, setID) != 1 {
		t.Fatal("a set holds more than one active link")
	}
}

// The set page: header facts, the one next step, tabs, filters and request cards, and
// the No objections needed switch with its endpoint.
func TestSetPageRequestsTab(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID, matter, nil), http.StatusOK).Body
	for _, want := range []string{`class="page-head"`, ">Send to client<", `aria-label="Parts of this set"`, ">Requests", ">Client<",
		"strip strip-large", `<article class="request"`, "As served", "Instructions and definitions", ">Not answered", ">Split<", "Merge with", "No objections needed"} {
		if !strings.Contains(page, want) {
			t.Errorf("the set page lacks %q", want)
		}
	}
	if n := strings.Count(page, "btn btn-primary"); n < 1 {
		t.Error("the set page has no next step")
	}
	if strings.Contains(page, "<no value>") {
		t.Error("the set page printed <no value>")
	}
	// The next step for an agent.
	var next struct {
		Next map[string]any `json:"next"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID+"/next-action", matter, nil), http.StatusOK), &next)
	if next.Next["label"] != "Send to client" || !strings.HasSuffix(str(next.Next["path"]), "/api/sets/"+setID+"/share") {
		t.Fatalf("next action %v", next.Next)
	}

	// Filters: Done is empty before any answer; after the client answers, Not answered drops it.
	k.shareWithClient(matter, setID)
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{"answer": "Cleo Client, 1 Test Lane, Testcounty"}), http.StatusOK)
	openPage := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"?filter=open", matter, nil), http.StatusOK).Body
	all := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID, matter, nil), http.StatusOK).Body
	if strings.Count(openPage, `<article class="request"`) != strings.Count(all, `<article class="request"`)-1 {
		t.Error("Not answered still lists the answered request")
	}

	// No objections needed: staff turn it on; the page says so; off again.
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/no-objections", matter, map[string]any{"no_objections": true}), http.StatusOK)
	if k.moduleCount(`SELECT count(*) FROM sets WHERE id = $1 AND no_objections AND no_objections_by IS NOT NULL`, setID) != 1 {
		t.Fatal("the switch didn't turn on")
	}
	if page := k.do(coretest.Staff, "GET", "/sets/"+setID, matter, nil).Body; !strings.Contains(page, "The firm agreed to answer this set without objections") {
		t.Error("the set page doesn't say No objections needed is on")
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/no-objections", matter, map[string]any{"no_objections": false}), http.StatusOK)
	if k.moduleCount(`SELECT count(*) FROM sets WHERE id = $1 AND NOT no_objections AND no_objections_by IS NULL`, setID) != 1 {
		t.Fatal("the switch didn't turn off")
	}
}
