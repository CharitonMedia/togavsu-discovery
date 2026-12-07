package acceptance

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

func TestStartFormFrameCSRF(t *testing.T) {
	k := installed(t)
	w := k.world()
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "frame-requests.pdf", k.fixture("served-1-rogs-only.md"))
	tok := k.ctx(coretest.Attorney, w.Matter)
	page := k.want(k.Attorney.Do("GET", at("/matter/start", tok), nil), http.StatusOK)
	fields := url.Values{}
	for _, match := range regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`).FindAllStringSubmatch(page.Body, -1) {
		fields.Set(match[1], html.UnescapeString(match[2]))
	}
	if fields.Get("csrf") == "" || fields.Get("csrf") == k.Attorney.CSRF || fields.Get("context") != tok {
		t.Fatal("start form must render its module-bound session CSRF and context")
	}
	// A browser form has no test client CSRF header; submit only its fields.
	fields.Set("file_id", fid)
	fields.Set("direction", "requests_received")
	csrf := fields.Get("csrf")
	fields.Del("csrf")
	k.want(k.Attorney.Do("POST", at("/api/sets", tok), fields, "X-CSRF-Token", ""), http.StatusForbidden)
	fields.Set("csrf", k.Attorney.CSRF)
	k.want(k.Attorney.Do("POST", at("/api/sets", tok), fields, "X-CSRF-Token", ""), http.StatusForbidden)
	if n := k.moduleCount(`SELECT count(*) FROM sets`); n != 0 {
		t.Fatalf("refused requests created %d sets", n)
	}
	fields.Set("csrf", csrf)
	k.want(k.Attorney.Do("POST", at("/api/sets", tok), fields, "X-CSRF-Token", ""), http.StatusSeeOther)
	if n := k.moduleCount(`SELECT count(*) FROM sets`); n != 1 {
		t.Fatalf("rendered form created %d sets, want 1", n)
	}
}
