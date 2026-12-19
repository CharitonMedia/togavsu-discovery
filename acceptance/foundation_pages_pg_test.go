package acceptance

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// Every build 1 page draws in the new shell through the real core: firm pages with the
// left navigation and the request strip, the client page in the client shell, the start
// page with the matter's documents to pick from instead of a typed id.
func TestFoundationPagesThroughCore(t *testing.T) {
	k := installed(t)
	matter, setID, _ := k.readyRogSet()

	start := k.want(k.do(coretest.Attorney, "GET", "/matter/start?matter_id="+matter, matter, nil), http.StatusOK).Body
	if !regexp.MustCompile(`type="radio" name="file_id" value="[^"]+"`).MatchString(start) || !strings.Contains(start, "rogs.pdf") {
		t.Fatal("the start page doesn't offer the matter's documents to pick from")
	}
	if strings.Contains(start, `id="file-id"`) {
		t.Fatal("the start page still asks for a typed document id")
	}

	pages := map[string]struct {
		who, path string
		want      []string
	}{
		"home":   {coretest.Staff, "/home", []string{`class="side-nav"`, `aria-current="page">Sets<`, `class="strip`, "set-row"}},
		"matter": {coretest.Staff, "/matter?matter_id=" + matter, []string{`class="side-nav"`, "set-row", "Start a set from a document"}},
		"set":    {coretest.Staff, "/sets/" + setID, []string{`class="page-head"`, "strip strip-large", `class="request"`, "Instructions and definitions"}},
		"widget": {coretest.Staff, "/widget/due", []string{"Discovery due"}},
		"admin":  {coretest.Admin, "/admin/library", []string{"Objection library", `aria-current="page">Setup<`}},
	}
	for name, p := range pages {
		body := k.want(k.do(p.who, "GET", p.path, matter, nil), http.StatusOK).Body
		for _, w := range p.want {
			if !strings.Contains(body, w) {
				t.Errorf("%s: the page lacks %q", name, w)
			}
		}
		if strings.Contains(body, "<no value>") {
			t.Errorf("%s: a template printed <no value>", name)
		}
	}
	staffHome := k.want(k.do(coretest.Staff, "GET", "/home", "", nil), http.StatusOK).Body
	// Staff see the setup checklist read-only (PRD-2 MOD-DSC-34: only settings refuse
	// staff); the admin-only objection library page still refuses them.
	if !strings.Contains(staffHome, ">Setup<") || !strings.Contains(staffHome, "/admin/setup?") {
		t.Error("staff don't see the read-only setup checklist in the navigation")
	}
	k.want(k.do(coretest.Staff, "GET", "/admin/library", "", nil), http.StatusNotFound)

	k.shareWithClient(matter, setID)
	client := k.want(k.do(coretest.ClientRole, "GET", "/client/sets/"+setID, matter, nil), http.StatusOK).Body
	if strings.Contains(client, "side-nav") || !strings.Contains(client, "data-text-size-control") || !strings.Contains(client, `class="client-root"`) {
		t.Error("the client page isn't in the client shell")
	}
	if !strings.Contains(client, "Question ") {
		t.Error("the client strip doesn't name questions")
	}

	css := k.want(k.do(coretest.Staff, "GET", "/static/style.css", "", nil), http.StatusOK)
	if !strings.Contains(css.Body, "--st-overdue-fill") {
		t.Error("style.css isn't served")
	}
	k.want(k.do(coretest.Staff, "GET", "/static/layout.html", "", nil), http.StatusNotFound)
}
