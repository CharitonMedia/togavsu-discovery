package discovery

import (
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"strings"
	"testing"
)

// C03: the three production screens reached from the global navigation, where the
// frame's context token names no matter. The pick-a-matter page they draw, and the
// address the resolved screen redirects to.

func runtimeFakeToken(t *testing.T) string {
	t.Helper()
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		t.Fatalf("generate fake token: %v", err)
	}
	return "fake-" + hex.EncodeToString(buf[:])
}

// drawProductionContext draws the pick-a-matter page with the given rows and checks
// the markup and the words the way every page test does.
func drawProductionContext(t *testing.T, tok string, rows []matterPromptRow) string {
	t.Helper()
	csrf := runtimeFakeToken(t)
	admin := viewer{UserID: "u1", Roles: []string{"admin"}, Token: tok}
	s := &Server{}
	pd := pageData{Title: "Productions", Context: tok, CSRF: csrf, Viewer: admin,
		Head: pageHead{Title: "Productions", Subtitle: "Pick the matter to work on", Nav: "productions"},
		Nav:  s.nav(admin, tok, "", "productions"),
		Data: map[string]any{"Matters": rows}}
	page := drawPage(t, "production-context", pd)
	checkMarkup(t, "production-context", page)
	for _, m := range textRE.FindAllStringSubmatch(page, -1) {
		checkCopy(t, "production-context", m[1])
	}
	if strings.Contains(page, "<no value>") {
		t.Error("the pick-a-matter page printed <no value>")
	}
	if strings.Contains(page, " style=") || strings.Contains(page, "<script>") {
		t.Error("an inline style or script on the pick-a-matter page; the page CSP refuses them")
	}
	return page
}

// With no matter visible the page explains instead of answering not found; with
// several it lists them, each link carrying the context token, the matter and the
// query the screen was asked with.
func TestProductionContextPage(t *testing.T) {
	tok := runtimeFakeToken(t)
	none := drawProductionContext(t, tok, nil)
	for _, want := range []string{"Pick a matter", "No matters to work on yet", "aria-current=\"page\">Productions<"} {
		if !strings.Contains(none, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	if strings.Contains(none, "production-matters") {
		t.Error("the prompt with no matters lists matters")
	}
	many := drawProductionContext(t, tok, []matterPromptRow{
		{Label: "2026-0001 Sample v. Placeholder", Href: pageLink(tok, "/productions", "matter_id", "m1", "show", "all")},
		{Label: "2026-0002 Other Matter", Href: pageLink(tok, "/productions", "matter_id", "m2", "show", "all")},
	})
	for _, want := range []string{
		"2026-0001 Sample v. Placeholder", "2026-0002 Other Matter",
		`href="/m/discovery/productions?context=` + tok + `&amp;matter_id=m1&amp;show=all"`,
		`href="/m/discovery/productions?context=` + tok + `&amp;matter_id=m2&amp;show=all"`,
	} {
		if !strings.Contains(many, want) {
			t.Errorf("the picker lacks %q", want)
		}
	}
	if strings.Contains(many, "No matters to work on yet") {
		t.Error("the picker says there are no matters")
	}
}

// The resolved address keeps the query the screen was asked with and the context
// token, and the picker's query pairs draw in key order so the links are stable.
func TestProductionMatterRedirect(t *testing.T) {
	tok := runtimeFakeToken(t)
	keep := url.Values{"show": {"all"}, "q": {"lease"}, "message": {"Saved."}}
	if got, want := matterRedirect("/exhibits", tok, "m1", keep),
		"/m/discovery/exhibits?context="+tok+"&matter_id=m1&message=Saved.&q=lease&show=all"; got != want {
		t.Errorf("matterRedirect = %q, want %q", got, want)
	}
	if got := matterRedirect("/exhibits", "", "m1", nil); got != "/m/discovery/exhibits?matter_id=m1" {
		t.Errorf("matterRedirect without a token = %q", got)
	}
	pairs := queryPairs(url.Values{"q": {"lease"}, "show": {"all"}})
	if len(pairs) != 4 || pairs[0] != "q" || pairs[1] != "lease" || pairs[2] != "show" || pairs[3] != "all" {
		t.Errorf("queryPairs = %v, want the pairs in key order", pairs)
	}
}
