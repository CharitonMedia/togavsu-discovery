package acceptance

import (
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	discovery "github.com/CharitonMedia/togavsu-discovery"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

var panelIDs = regexp.MustCompile(`<(?:div|section) class="lay-panel[^"]*" id="panel-([a-z-]+)"`)

// panels answers the panel ids a screen drew, in order.
func panels(body string) []string {
	var ids []string
	for _, m := range panelIDs.FindAllStringSubmatch(body, -1) {
		ids = append(ids, m[1])
	}
	return ids
}

// A staff user arranges the matter Discovery tab through the frame on the real core: the
// core lists the page for agents, the move shows on the next draw for that user only,
// and the attorney's tab keeps the standard order. In Customize the flags panel draws
// even with no flags, so it can be moved.
func TestStaffArrangesMatterTab(t *testing.T) {
	k := installed(t)
	w := k.world()
	page := modulekit.LayoutPageID(discovery.ID, "matter")
	staff := k.As(coretest.Staff)

	list := k.want(staff.Do("GET", "/api/v1/layout-pages", nil), http.StatusOK)
	if !strings.Contains(list.Body, `"`+page+`"`) {
		t.Fatalf("layout-pages lacks %s: %d", page, list.Code)
	}

	tok := k.ctx(coretest.Staff, w.Matter)
	r := k.want(staff.Do("GET", at("/matter?edit=1", tok), nil), http.StatusOK)
	if got := panels(r.Body); !slices.Equal(got, []string{"flags", "sets"}) {
		t.Fatalf("standard order: %v", got)
	}
	if !strings.Contains(r.Body, `id="page-setups"`) || !strings.Contains(r.Body, `id="customize-hint"`) {
		t.Fatal("the tab has no setup bar in Customize")
	}
	csrf := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(r.Body)
	if csrf == nil {
		t.Fatal("the layout forms carry no frame CSRF")
	}
	back := "/m/" + discovery.ID + "/matter?context=" + url.QueryEscape(tok)
	form := url.Values{"context": {tok}, "page": {"matter"}, "back": {back}, "csrf": {html.UnescapeString(csrf[1])},
		"panel": {"sets"}, "op": {"up"}, "past": {"flags"}, "edit": {"1"}}
	res := k.want(staff.Do("POST", "/m/"+discovery.ID+"/layout/panel", form, "X-CSRF-Token", ""), http.StatusSeeOther)
	if loc := res.Loc; !strings.Contains(loc, "/m/discovery/matter?") || !strings.Contains(loc, "layout_notice=") {
		t.Fatalf("back to %s", pathOnly(loc))
	}

	r = k.want(staff.Do("GET", at("/matter?edit=1", tok), nil), http.StatusOK)
	if got := panels(r.Body); !slices.Equal(got, []string{"sets", "flags"}) {
		t.Fatalf("after the move: %v", got)
	}
	var me struct {
		Widgets []struct {
			ID string `json:"widget_id"`
			Y  int    `json:"y"`
		} `json:"widgets"`
	}
	k.decode(k.want(staff.Do("GET", "/api/v1/me/layout?page="+url.QueryEscape(page), nil), http.StatusOK), &me)
	y := map[string]int{}
	for _, wd := range me.Widgets {
		y[wd.ID] = wd.Y
	}
	if len(y) != 2 || y["sets"] >= y["flags"] {
		t.Fatalf("the agent read of the layout doesn't show the move: %+v", me)
	}

	atok := k.ctx(coretest.Attorney, w.Matter)
	r = k.want(k.Attorney.Do("GET", at("/matter?edit=1", atok), nil), http.StatusOK)
	if got := panels(r.Body); !slices.Equal(got, []string{"flags", "sets"}) {
		t.Fatalf("the attorney's tab changed: %v", got)
	}
}

// An agent arranges a screen through the module's JSON endpoints on the real core: the
// read shows the standard layout, a hide and a saved setup come back in the core's
// arrangement, the screen then leaves the panel off, and a page the module doesn't
// declare is not found.
func TestAgentArrangesScreen(t *testing.T) {
	k := installed(t)
	w := k.world()
	staff := k.As(coretest.Staff)
	tok := k.ctx(coretest.Staff, w.Matter)

	type arrangement struct {
		Page   string `json:"page"`
		Panels []struct {
			ID     string `json:"id"`
			Hidden bool   `json:"hidden"`
		} `json:"panels"`
		Setups []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"setups"`
	}
	var a arrangement
	k.decode(k.want(k.doTok(staff, tok, "GET", "/api/layouts/matter", nil), http.StatusOK), &a)
	if a.Page != modulekit.LayoutPageID(discovery.ID, "matter") || len(a.Panels) != 2 {
		t.Fatalf("read: %+v", a)
	}
	k.decode(k.want(k.doTok(staff, tok, "POST", "/api/layouts/matter/panels/flags/hide", map[string]any{}), http.StatusOK), &a)
	hidden := false
	for _, p := range a.Panels {
		hidden = hidden || (p.ID == "flags" && p.Hidden)
	}
	if !hidden {
		t.Fatalf("the hide didn't come back: %+v", a)
	}
	k.decode(k.want(k.doTok(staff, tok, "POST", "/api/layouts/matter/setups", map[string]any{"name": "No flags"}), http.StatusOK), &a)
	if len(a.Setups) != 1 || a.Setups[0].Name != "No flags" {
		t.Fatalf("after save: %+v", a)
	}
	r := k.want(staff.Do("GET", at("/matter?edit=1", tok), nil), http.StatusOK)
	if got := panels(r.Body); !slices.Equal(got, []string{"sets"}) {
		t.Fatalf("the screen after the agent's hide: %v", got)
	}
	k.want(k.doTok(staff, tok, "GET", "/api/layouts/client", nil), http.StatusNotFound)
	k.decode(k.want(k.doTok(staff, tok, "POST", "/api/layouts/matter/reset", map[string]any{"setup_id": "00000000-0000-0000-0000-000000000000"}), http.StatusOK), &a)
	for _, p := range a.Panels {
		if p.Hidden {
			t.Fatalf("the reset to the standard layout left %s hidden", p.ID)
		}
	}
}

// Through the module's endpoints on the real core: a saved default comes back on a reset
// with no setup named, a second setup with the same name is refused with 409 conflict,
// and once the person has saved as many setups as the core allows, one more is refused
// with 409 layout_limit.
func TestAgentSetupDefaultAndLimit(t *testing.T) {
	k := installed(t)
	w := k.world()
	staff := k.As(coretest.Staff)
	tok := k.ctx(coretest.Staff, w.Matter)

	type arrangement struct {
		Panels []struct {
			ID     string `json:"id"`
			Hidden bool   `json:"hidden"`
		} `json:"panels"`
		Setups []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"setups"`
		SetupLimit int `json:"setup_limit"`
	}
	hidden := func(a arrangement, id string) bool {
		for _, p := range a.Panels {
			if p.ID == id {
				return p.Hidden
			}
		}
		return false
	}
	var a arrangement
	k.decode(k.want(k.doTok(staff, tok, "POST", "/api/layouts/home/panels/sets/hide", map[string]any{}), http.StatusOK), &a)
	k.decode(k.want(k.doTok(staff, tok, "POST", "/api/layouts/home/setups", map[string]any{"name": "No list", "default": true}), http.StatusOK), &a)
	k.decode(k.want(k.doTok(staff, tok, "POST", "/api/layouts/home/panels/sets/show", map[string]any{}), http.StatusOK), &a)
	if hidden(a, "sets") {
		t.Fatalf("show: %+v", a)
	}
	k.decode(k.want(k.doTok(staff, tok, "POST", "/api/layouts/home/reset", map[string]any{}), http.StatusOK), &a)
	if !hidden(a, "sets") {
		t.Fatalf("a reset with no setup named didn't open the saved default: %+v", a)
	}
	r := k.doTok(staff, tok, "POST", "/api/layouts/home/setups", map[string]any{"name": "No list"})
	if r.Code != http.StatusConflict || !strings.Contains(r.Body, `"conflict"`) {
		t.Fatalf("a second setup named No list: %d %s", r.Code, bodyCode(r.Body))
	}
	if a.SetupLimit < 1 {
		t.Fatalf("no setup limit: %+v", a)
	}
	for i := len(a.Setups); i < a.SetupLimit; i++ {
		k.want(k.doTok(staff, tok, "POST", "/api/layouts/home/setups", map[string]any{"name": "Setup " + strconv.Itoa(i)}), http.StatusOK)
	}
	r = k.doTok(staff, tok, "POST", "/api/layouts/home/setups", map[string]any{"name": "One too many"})
	if r.Code != http.StatusConflict || !strings.Contains(r.Body, `"layout_limit"`) {
		t.Fatalf("past the setup limit: %d %s", r.Code, bodyCode(r.Body))
	}
}

// bodyCode is the error code a JSON answer names, for failure messages, which must not
// print whole answers or pages.
func bodyCode(body string) string {
	var p struct {
		Code string `json:"code"`
	}
	if json.Unmarshal([]byte(body), &p) != nil || p.Code == "" {
		return "(no code)"
	}
	return p.Code
}

// pathOnly is an address without its query, which can carry a context token.
func pathOnly(loc string) string {
	path, _, _ := strings.Cut(loc, "?")
	return path
}
