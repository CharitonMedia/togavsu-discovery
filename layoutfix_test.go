package discovery

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// A core that takes the layout read and never answers doesn't hold the screen: after
// the layout wait each screen draws in the declared order with no setup bar.
func TestScreensFallBackWhenCoreStalls(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/layout-pages/") {
			// The page's other reads answer; only the layout read stalls.
			writeJSON(w, http.StatusNotFound, map[string]any{"code": "not_found"})
			return
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	s := New(Config{Core: srv.URL, Token: fakeToken(t)})
	sc := screens(t)[1] // the matter tab
	start := time.Now()
	ids, page := drawn(t, s, sc, fakeToken(t), true)
	if took := time.Since(start); took > layoutWait()+2*time.Second {
		t.Fatalf("the screen waited %s for a stalled core", took)
	}
	if !slices.Equal(ids, declaredIDs(sc.key)) || strings.Contains(page, "page-setups") || strings.Contains(page, "panel-ops") {
		t.Fatalf("stalled core drew %v", ids)
	}
}

// The layout form makes the change with the token the guard verified: a form whose
// context field differs from the address's token is refused before the core is asked
// to change anything, and a form sent with the header alone uses the header's token.
func TestLayoutFormOneToken(t *testing.T) {
	c, s, _ := newLayoutCore(t)
	h := s.Handler()
	addr, other := fakeToken(t), fakeToken(t)
	send := func(target string, f url.Values, header string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, target, strings.NewReader(f.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if header != "" {
			r.Header.Set(modulekit.ContextHeader, header)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	f := url.Values{"page": {"home"}, "panel": {"about"}, "op": {"show"}, "back": {"/m/discovery/home"}}
	mixed := url.Values{"context": {other}}
	for k, v := range f {
		mixed[k] = v
	}
	if w := send("/layout/panel?context="+addr, mixed, ""); w.Code != http.StatusForbidden {
		t.Fatalf("mixed tokens: %d %s", w.Code, w.Body.String())
	}
	c.mu.Lock()
	for _, call := range c.calls {
		if strings.Contains(call.Path, "/layout-pages/") {
			t.Errorf("a refused form reached the core: %+v", call)
		}
	}
	c.mu.Unlock()
	if w := send("/layout/panel", f, addr); w.Code != http.StatusSeeOther {
		t.Fatalf("header only: %d %s", w.Code, w.Body.String())
	}
	if last := c.last(); last.Path != "/api/v1/modules/discovery/layout-pages/home/panels/about/show" || last.Context != addr {
		t.Fatalf("header only reached the core as %+v", last)
	}
}

// A screen opened with the header alone gives the kit the header's token, so the
// layout forms and their way back carry it.
func TestScreenHeaderOnlyToken(t *testing.T) {
	c, s, _ := newLayoutCore(t)
	tok := fakeToken(t)
	sc := screens(t)[0]
	r := httptest.NewRequest(http.MethodGet, sc.path+"?edit=1", nil)
	r.Header.Set(modulekit.ContextHeader, tok)
	w := httptest.NewRecorder()
	s.page(w, r, sc.pd.Viewer, "home", sc.pd.Head, sc.pd.Matter, sc.pd.Data)
	if last := c.last(); last.Context != tok {
		t.Fatalf("the layout read used %+v", last)
	}
	if body := w.Body.String(); !strings.Contains(body, `name="context" value="`+tok+`"`) || !strings.Contains(body, "context="+tok) {
		t.Fatal("the layout forms don't carry the header's token")
	}
}

// A core that can't check the context token (an outage) is the core being
// unavailable, not a refused token: the module answers 502, never 401.
func TestVerifyOutageIsNotUnauthenticated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"code": "unavailable"})
	}))
	t.Cleanup(srv.Close)
	w := agentCall(t, New(Config{Core: srv.URL, Token: fakeToken(t)}).Handler(), http.MethodGet, "/api/layouts/home", fakeToken(t), "")
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "core_unavailable") {
		t.Fatalf("verify outage: %d %s", w.Code, w.Body.String())
	}
	refused := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"code": "unauthenticated"})
	}))
	t.Cleanup(refused.Close)
	if w := agentCall(t, New(Config{Core: refused.URL, Token: fakeToken(t)}).Handler(), http.MethodGet, "/api/layouts/home", fakeToken(t), ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("refused token: %d %s", w.Code, w.Body.String())
	}
}

// An agent's Idempotency-Key goes to the core with the change, and the OpenAPI
// document lists the header on every layout change.
func TestLayoutIdempotencyKey(t *testing.T) {
	var mu sync.Mutex
	var got []string
	c, _, modTok := newLayoutCore(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if strings.Contains(r.URL.Path, "/layout-pages/") {
			got = append(got, r.Header.Get(idempotencyHeader))
		}
		mu.Unlock()
		c.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	h := New(Config{Core: srv.URL, Token: modTok}).Handler()
	key := fakeToken(t)
	r := httptest.NewRequest(http.MethodPost, "/api/layouts/home/panels/about/show", nil)
	r.Header.Set(modulekit.ContextHeader, fakeToken(t))
	r.Header.Set(idempotencyHeader, key)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("change: %d %s", w.Code, w.Body.String())
	}
	agentCall(t, h, http.MethodGet, "/api/layouts/home", fakeToken(t), "")
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0] != key || got[1] != "" {
		t.Fatalf("Idempotency-Key at the core: %q", got)
	}

	paths := openapiDoc(t, &Server{})
	for path, ops := range paths {
		if !strings.Contains(path, "/api/layouts/") {
			continue
		}
		for method, op := range ops {
			has := false
			params, _ := op["parameters"].([]any)
			for _, p := range params {
				pm := p.(map[string]any)
				has = has || (pm["in"] == "header" && pm["name"] == idempotencyHeader)
			}
			if has != (method != "get") {
				t.Errorf("%s %s lists Idempotency-Key: %v", method, path, has)
			}
		}
	}
}

// With the Requests panel hidden, the set page's request strip (both tabs) and its
// Jump to a request chips no longer link to requests the page doesn't draw.
func TestSetRequestLinksFollowRequestsPanel(t *testing.T) {
	c, s, _ := newLayoutCore(t)
	tok := fakeToken(t)
	for _, key := range []string{"set", "set/client"} {
		var sc screenPage
		for _, p := range screens(t) {
			if p.key == key {
				sc = p
			}
		}
		d := sc.pd.Data.(setPageData)
		d.Strip = questionStrip("Client answers", []questionRow{{ID: "q1", Number: "1"}}, func(q questionRow) string {
			return "/m/discovery/sets/s1#" + questionAnchor(q.Number)
		}, false, true)
		sc.pd.Data = d
		if _, page := drawn(t, s, sc, tok, false); !strings.Contains(page, `class="cell-face" href=`) {
			t.Fatalf("%s: the strip has no request links while Requests shows", key)
		}
		c.mu.Lock()
		c.pages = map[string]*modulekit.LayoutArrangement{}
		a := declaredLayout("set")
		for i := range a.Panels {
			if a.Panels[i].ID == "requests" {
				a.Panels[i].Hidden = true
			}
		}
		c.pages["set"] = &a
		c.mu.Unlock()
		_, page := drawn(t, s, sc, tok, false)
		if strings.Contains(page, `class="cell-face" href=`) || strings.Contains(page, "setpage-jump") {
			t.Fatalf("%s: request links stay with Requests hidden", key)
		}
		c.mu.Lock()
		c.pages = map[string]*modulekit.LayoutArrangement{}
		c.mu.Unlock()
	}
}

// Printing the review screen leaves out the review forms in whichever column a person
// put them, as the old review panel did.
func TestReviewFormsNeverPrint(t *testing.T) {
	raw, err := os.ReadFile("pages/layouts.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	print := css[strings.Index(css, "@media print"):]
	if strings.Contains(print, ".lay-side form") {
		t.Fatal("the print rule still hides review forms only in the side column")
	}
	for _, panel := range []string{"notes", "objection", "privilege", "firm-answer"} {
		if !strings.Contains(print, ".lay-screen-review #panel-"+panel+" form") {
			t.Errorf("printing can show the %s form", panel)
		}
	}
	// The rule names the review page's panels by the ids the manifest declares.
	var ids []string
	for _, p := range declaredLayout("review").Panels {
		ids = append(ids, p.ID)
	}
	for _, want := range []string{"notes", "objection", "privilege", "firm-answer"} {
		if !slices.Contains(ids, want) {
			t.Errorf("the review page has no %s panel", want)
		}
	}
}
