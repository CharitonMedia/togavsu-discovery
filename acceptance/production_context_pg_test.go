package acceptance

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// C03: the three production screens from the global navigation, where the frame's
// context token names no matter. They explain, resolve or offer a picker instead of
// answering not found, and the query and the context carry over. The empty production
// queue and the unset client position explain themselves in the answer, in the screen
// and in the JSON.

var pageHrefRE = regexp.MustCompile(`href="([^"]+)"`)

// pickerLink is the href on a picker page that opens path on matterID, or "".
func pickerLink(t *testing.T, body, path, matterID string) string {
	t.Helper()
	for _, m := range pageHrefRE.FindAllStringSubmatch(body, -1) {
		h := html.UnescapeString(m[1])
		u, err := url.Parse(h)
		if err != nil {
			continue
		}
		if u.Path == "/m/discovery"+path && u.Query().Get("matter_id") == matterID {
			return h
		}
	}
	return ""
}

// The three screens with 0, 1 and several matters visible: the prompt, the redirect
// to the one matter and the picker, each keeping the query and the context, and the
// picked matter's actions landing on that matter.
func TestProductionScreensWithoutMatter(t *testing.T) {
	k := installed(t)

	// The core seeds one matter the firm's staff can see, so at the start each screen
	// redirects to it, keeping the query and the context token.
	r := k.want(k.do(coretest.Staff, "GET", "/productions?show=all&q=lease", "", nil), http.StatusSeeOther)
	u, err := url.Parse(r.Loc)
	if err != nil {
		t.Fatalf("redirect %q: %v", r.Loc, err)
	}
	if u.Query().Get("matter_id") != k.Open || u.Query().Get("show") != "all" || u.Query().Get("q") != "lease" || u.Query().Get("context") == "" {
		t.Fatalf("redirect %#v", r.Loc)
	}
	body := k.want(k.As(coretest.Staff).Do("GET", r.Loc, nil), http.StatusOK).Body
	if !strings.Contains(body, "Estate of Harlow") || !strings.Contains(body, `aria-current="page">Productions<`) {
		t.Fatal("the resolved productions page is not the seeded matter's")
	}
	for _, p := range []string{"/exhibits", "/privilege-log"} {
		r := k.want(k.do(coretest.Staff, "GET", p, "", nil), http.StatusSeeOther)
		u, err := url.Parse(r.Loc)
		if err != nil || u.Query().Get("matter_id") != k.Open || u.Query().Get("context") == "" {
			t.Fatalf("%s redirect %#v", p, r.Loc)
		}
	}

	// Archive the only matter the viewer can see: each screen now explains instead of
	// answering not found, and marks its navigation item.
	k.Admin.Must(http.StatusOK, "POST", "/api/v1/matters/"+k.Open+"/archive", nil)
	for _, p := range []struct{ path, nav string }{
		{"/productions", "Productions"}, {"/exhibits", "Exhibits"}, {"/privilege-log", "Privilege log"},
	} {
		body := k.want(k.do(coretest.Staff, "GET", p.path, "", nil), http.StatusOK).Body
		for _, want := range []string{"Pick a matter", "No matters to work on yet", `aria-current="page">` + p.nav + `<`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s with no matters lacks %q", p.path, want)
			}
		}
		if strings.Contains(body, "production-matters") {
			t.Errorf("%s with no matters lists matters", p.path)
		}
	}

	// world()'s matter plus one more: each screen offers a picker with the query
	// carried, and a picked link opens the screen on that matter.
	k.world()
	other := k.id(k.Admin.Must(http.StatusCreated, "POST", "/api/v1/matters", map[string]any{
		"name": "Other Matter", "practice_area_id": k.PracticeArea, "billing_type": "hourly",
		"opened_on": "2026-01-15", "client_position": "Petitioner", "responsible_attorney_user_id": k.Attorney.ID,
	}))
	for _, p := range []struct{ path, nav string }{
		{"/productions", "Productions"}, {"/exhibits", "Exhibits"}, {"/privilege-log", "Privilege log"},
	} {
		body = k.want(k.do(coretest.Staff, "GET", p.path+"?show=all", "", nil), http.StatusOK).Body
		if !strings.Contains(body, "Sample v. Placeholder") || !strings.Contains(body, "Other Matter") {
			t.Fatalf("%s with several matters lacks the picker:\n%s", p.path, body)
		}
		href := pickerLink(t, body, p.path, other)
		if href == "" {
			t.Fatalf("%s's picker has no link to the other matter:\n%s", p.path, body)
		}
		hu, err := url.Parse(href)
		if err != nil || hu.Query().Get("show") != "all" || hu.Query().Get("context") == "" {
			t.Fatalf("%s picker link %#v", p.path, href)
		}
		got := k.want(k.As(coretest.Staff).Do("GET", href, nil), http.StatusOK).Body
		if !strings.Contains(got, "Other Matter") || !strings.Contains(got, `aria-current="page">`+p.nav+`<`) {
			t.Fatalf("%s's picked link did not open the screen on that matter", p.path)
		}
	}

	// The picked matter's actions land on it: the exhibit and the privilege log entry
	// go to Other Matter, from the same matterless context the picker ran on.
	of := k.file(coretest.Attorney, other, "other-ex.pdf", minimalPDF(), nil)
	var asg map[string]any
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/matters/"+other+"/exhibits", "", map[string]any{"file_id": of}), http.StatusCreated), &asg)
	if str(asg["exhibit_number"]) != "1" {
		t.Fatalf("exhibit on the picked matter: %#v", asg)
	}
	var log map[string]any
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/matters/"+other+"/privilege-log", "", map[string]any{
		"description": "Counsel email", "basis": "attorney-client",
	}), http.StatusCreated), &log)
	if str(log["exhibit_number"]) == "" {
		t.Fatalf("privilege log on the picked matter: %#v", log)
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM exhibit_assignments WHERE matter_id = $1`, other); n != 1 {
		t.Fatalf("%d exhibit assignments on the picked matter, want 1", n)
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM privilege_entries WHERE matter_id = $1`, other); n != 1 {
		t.Fatalf("%d privilege entries on the picked matter, want 1", n)
	}
}

// The empty production queue and the unset client position explain themselves: the
// screen asks in words and the JSON endpoint refuses with the reason, never a generic
// error.
func TestProductionPrerequisitesExplain(t *testing.T) {
	k := installed(t)
	w := k.world()

	// An empty production queue is refused with the reason, and nothing is stored.
	r := k.want(k.do(coretest.Staff, "POST", "/api/matters/"+w.Matter+"/productions", w.Matter,
		map[string]any{"file_ids": []string{}}), http.StatusUnprocessableEntity)
	if str(r.JSON["code"]) != "validation_failed" || !strings.Contains(str(r.JSON["message"]), "at least one file") {
		t.Fatalf("empty queue: %d %s", r.Code, r.Body)
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM productions WHERE matter_id = $1`, w.Matter); n != 0 {
		t.Fatal("an empty production was stored")
	}
	// The screen's form posts to the same endpoint, so the refusal comes back as a page.
	page := k.want(k.do(coretest.Staff, "GET", "/productions?matter_id="+w.Matter, w.Matter, nil), http.StatusOK).Body
	action, fields := k.pageForm(page, "/api/matters/"+w.Matter+"/productions")
	resp := k.want(k.submit(k.As(coretest.Staff), fields.Get("context"), action, fields), http.StatusUnprocessableEntity)
	if !strings.Contains(resp.Body, "pick at least one file to produce") {
		t.Fatalf("the form refusal lacks the reason: %d %s", resp.Code, resp.Body)
	}

	// A matter whose client position is not set: the exhibits screen asks for it, and
	// the assign endpoint refuses with the reason.
	unk := k.id(k.Admin.Must(http.StatusCreated, "POST", "/api/v1/matters", map[string]any{
		"name": "Unknown Side", "practice_area_id": k.PracticeArea, "billing_type": "hourly",
		"opened_on": "2026-01-15", "responsible_attorney_user_id": k.Attorney.ID,
	}))
	uf := k.file(coretest.Attorney, unk, "u.pdf", minimalPDF(), nil)
	r = k.do(coretest.Staff, "POST", "/api/matters/"+unk+"/exhibits", unk, map[string]any{"file_id": uf})
	k.want(r, http.StatusUnprocessableEntity)
	if str(r.JSON["code"]) != "needs_client_position" {
		t.Fatalf("unknown side: %d %s", r.Code, r.Body)
	}
	body := k.want(k.do(coretest.Staff, "GET", "/exhibits?matter_id="+unk, unk, nil), http.StatusOK).Body
	if !strings.Contains(body, "Set the client&#39;s position first") {
		t.Error("the exhibits screen doesn't ask for the client position")
	}
}
