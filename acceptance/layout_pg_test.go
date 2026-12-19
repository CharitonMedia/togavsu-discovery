package acceptance

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	discovery "github.com/CharitonMedia/togavsu-discovery"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

var panelIDs = regexp.MustCompile(`<section class="card panel" id="panel-([a-z-]+)">`)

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
// and the attorney's tab keeps the standard order.
func TestStaffArrangesMatterTab(t *testing.T) {
	k := installed(t)
	w := k.world()
	page := modulekit.LayoutPageID(discovery.ID, "matter")
	staff := k.As(coretest.Staff)

	list := k.want(staff.Do("GET", "/api/v1/layout-pages", nil), http.StatusOK)
	if !strings.Contains(list.Body, `"`+page+`"`) {
		t.Fatalf("layout-pages lacks %s: %s", page, list.Body)
	}

	tok := k.ctx(coretest.Staff, w.Matter)
	r := k.want(staff.Do("GET", at("/matter?edit=1", tok), nil), http.StatusOK)
	if got := panels(r.Body); !slices.Equal(got, []string{"flags", "start", "sets"}) {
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
		"panel": {"sets"}, "op": {"up"}, "past": {"start"}, "edit": {"1"}}
	res := k.want(staff.Do("POST", "/m/"+discovery.ID+"/layout/panel", form, "X-CSRF-Token", ""), http.StatusSeeOther)
	if loc := res.Loc; !strings.Contains(loc, "/m/discovery/matter?") || !strings.Contains(loc, "layout_notice=") {
		t.Fatalf("back to %q", loc)
	}

	r = k.want(staff.Do("GET", at("/matter", tok), nil), http.StatusOK)
	if got := panels(r.Body); !slices.Equal(got, []string{"flags", "sets", "start"}) {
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
	if len(y) != 3 || y["sets"] >= y["start"] {
		t.Fatalf("the agent read of the layout doesn't show the move: %+v", me)
	}

	atok := k.ctx(coretest.Attorney, w.Matter)
	r = k.want(k.Attorney.Do("GET", at("/matter", atok), nil), http.StatusOK)
	if got := panels(r.Body); !slices.Equal(got, []string{"flags", "start", "sets"}) {
		t.Fatalf("the attorney's tab changed: %v", got)
	}
}
