package discovery

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// fakeToken is a token for one test, made at run time so no token is ever written in
// the code.
func fakeToken(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// coreCall is one call the fake core took.
type coreCall struct {
	Method, Path, Auth, Context, Body string
}

// coreRefusal is a problem the fake core answers once.
type coreRefusal struct {
	Status int
	Code   string
}

// layoutCore is a fake core for the layout tests: it verifies context tokens as a staff
// user and keeps one arrangement per page, starting from the manifest's order, changing
// it on panel posts the way the core does. refuse makes the next layout call answer a
// problem; ack makes layout calls answer {"acknowledged": true}.
type layoutCore struct {
	mu     sync.Mutex
	pages  map[string]*modulekit.LayoutArrangement
	calls  []coreCall
	refuse *coreRefusal
	ack    bool
}

func (c *layoutCore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	c.calls = append(c.calls, coreCall{r.Method, r.URL.Path, r.Header.Get("Authorization"), r.Header.Get(modulekit.ContextHeader), string(raw)})
	if r.URL.Path == "/api/v1/modules/"+ID+"/context-tokens/verify" {
		writeJSON(w, http.StatusOK, map[string]any{"viewer_user_id": "user-staff", "roles": []string{"staff"}})
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/modules/"+ID+"/layout-pages/")
	if !ok || r.Header.Get(modulekit.ContextHeader) == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"code": "not_found", "message": "not found"})
		return
	}
	if c.refuse != nil {
		writeJSON(w, c.refuse.Status, map[string]any{"code": c.refuse.Code, "message": "Refused for the test."})
		c.refuse = nil
		return
	}
	if c.ack {
		writeJSON(w, http.StatusOK, map[string]any{"acknowledged": true})
		return
	}
	parts := strings.Split(rest, "/")
	a := c.pages[parts[0]]
	if a == nil {
		d := declaredLayout(parts[0])
		a = &d
		c.pages[parts[0]] = a
	}
	if len(parts) == len([]string{"page", "panels", "id", "op"}) && parts[1] == "panels" {
		var body struct {
			Past string `json:"past"`
		}
		_ = json.Unmarshal(raw, &body)
		at := slices.IndexFunc(a.Panels, func(p modulekit.LayoutPanel) bool { return p.ID == parts[2] })
		past := slices.IndexFunc(a.Panels, func(p modulekit.LayoutPanel) bool { return p.ID == body.Past })
		switch parts[3] {
		case modulekit.PanelHide:
			a.Panels[at].Hidden = true
		case modulekit.PanelShow:
			a.Panels[at].Hidden = false
		case modulekit.PanelSide, modulekit.PanelMain:
			a.Panels[at].Side = parts[3] == modulekit.PanelSide
		case modulekit.PanelUp, modulekit.PanelDown:
			if past >= zero {
				a.Panels[at], a.Panels[past] = a.Panels[past], a.Panels[at]
			}
		}
		a.Current = ""
	}
	writeJSON(w, http.StatusOK, a)
}

// last is the last call the fake core took.
func (c *layoutCore) last() coreCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[len(c.calls)-1]
}

func (c *layoutCore) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.calls)
}

// newLayoutCore starts the fake core and a module server that calls it with a module
// token made for the test; it answers the core, the server and that token.
func newLayoutCore(t *testing.T) (*layoutCore, *Server, string) {
	t.Helper()
	c := &layoutCore{pages: map[string]*modulekit.LayoutArrangement{}}
	srv := httptest.NewServer(c)
	t.Cleanup(srv.Close)
	tok := fakeToken(t)
	return c, New(Config{Core: srv.URL, Token: tok}), tok
}

var panelIDs = regexp.MustCompile(`<(?:div|section) class="lay-panel[^"]*" id="panel-([a-z-]+)"`)

// screenPage is one arrangeable screen as its handler draws it: the sample key, the
// address it is served at (with the state its forms must keep), and sample data.
type screenPage struct {
	key, path string
	pd        pageData
}

// screens is every arrangeable screen, drawn with the shared sample data. A slice that
// adds a layout page adds it here.
func screens(t *testing.T) []screenPage {
	t.Helper()
	sp := samplePages(t)
	client := sp["set"]
	d := client.Data.(setPageData)
	// The client tab's strip links to the Requests tab, as setPage builds it.
	d.Cards, d.Jump, d.Filters = nil, nil, nil
	d.Strip = questionStrip("Client answers", nil, nil, false, true)
	d.Client = &clientPanel{Send: action{Label: "Send to client", API: "sets/s1/share", Return: "/sets/s1?tab=client"},
		Open: []openItem{{QuestionID: "q3", Number: "5a", Text: "Admit the contract was signed."}}}
	client.Data = d
	return []screenPage{
		{"home", "/home", sp["home"]},
		{"matter", "/matter?matter_id=m1", sp["matter"]},
		{"start", "/matter/start?matter_id=m1", sp["start"]},
		{"set", "/sets/s1?filter=attention", sp["set"]},
		{"set/client", "/sets/s1?tab=client", client},
		{"review", "/sets/s1/review?q=q2&filter=attention", sampleReviewPages()["review"]},
		{"admin", "/admin/library", sp["admin"]},
		{"matterbar-deadlines", "/sets/s1/deadlines", matterbarPages(t)["matterbar-deadlines"]},
	}
}

// drawn serves a screen through s.page, the way every handler draws it, and answers the
// panel ids in drawn order and the page.
func drawn(t *testing.T, s *Server, sc screenPage, ctxTok string, edit bool) ([]string, string) {
	t.Helper()
	name, _, _ := strings.Cut(sc.key, "/")
	target := sc.path
	sep := "?"
	if strings.Contains(target, "?") {
		sep = "&"
	}
	target += sep + "context=" + url.QueryEscape(ctxTok)
	if edit {
		target += "&edit=1"
	}
	r := httptest.NewRequest(http.MethodGet, target, nil)
	w := httptest.NewRecorder()
	s.page(w, r, sc.pd.Viewer, name, sc.pd.Head, sc.pd.Matter, sc.pd.Data)
	if w.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", sc.key, w.Code, bodyCode(w.Body.String()))
	}
	body := w.Body.String()
	var ids []string
	for _, m := range panelIDs.FindAllStringSubmatch(body, -1) {
		ids = append(ids, m[one])
	}
	return ids, body
}

// declaredIDs is the shown panels of a screen's tab as the manifest declares them: the
// main column, then the side column.
func declaredIDs(key string) []string {
	name, _, _ := strings.Cut(key, "/")
	tab := screenTab(name, nil)
	if key == "set/client" {
		tab = "client"
	}
	var ids []string
	for _, side := range []bool{false, true} {
		for _, p := range declaredLayout(layoutScreens[name]).Panels {
			if p.Side == side && !p.Hidden && p.Tab == tab {
				ids = append(ids, p.ID)
			}
		}
	}
	return ids
}

// The layout pages the module serves are exactly the manifest's, each declared panel
// has a body template, and the manifest declares both layout scopes.
func TestLayoutScreensMatchManifest(t *testing.T) {
	m, err := installedManifest()
	if err != nil {
		t.Fatal(err)
	}
	var declared, served []string
	for _, p := range m.LayoutPages {
		declared = append(declared, p.ID)
	}
	for name, page := range layoutScreens {
		served = append(served, page)
		if pages.Lookup(name) == nil {
			t.Errorf("layoutScreens names template %s, which isn't defined", name)
		}
		for _, p := range declaredLayout(page).Panels {
			if pages.Lookup(name+"-"+p.ID) == nil {
				t.Errorf("%s: panel %s has no template %s-%s", page, p.ID, name, p.ID)
			}
		}
	}
	slices.Sort(declared)
	slices.Sort(served)
	if !slices.Equal(declared, served) {
		t.Fatalf("manifest layout_pages %v, layoutScreens %v", declared, served)
	}
	for _, scope := range []string{"layouts:read", "layouts:write"} {
		found := false
		for _, p := range m.Permissions {
			found = found || p.Scope == scope
		}
		if !found {
			t.Errorf("the manifest doesn't declare %s", scope)
		}
	}
}

// Every staff screen draws its panels in the declared order, with the setup bar, when no
// one has changed it, and links the layout stylesheet.
func TestScreensDrawDeclaredOrder(t *testing.T) {
	_, s, _ := newLayoutCore(t)
	ctxTok := fakeToken(t)
	for _, sc := range screens(t) {
		ids, page := drawn(t, s, sc, ctxTok, false)
		if !slices.Equal(ids, declaredIDs(sc.key)) {
			t.Errorf("%s drew %v, want %v", sc.key, ids, declaredIDs(sc.key))
		}
		if !strings.Contains(page, `id="page-setups"`) || !strings.Contains(page, `action="/m/discovery/layout/reset"`) || !strings.Contains(page, `/static/layouts.css"`) {
			t.Errorf("%s: no setup bar or layout stylesheet", sc.key)
		}
		if strings.Contains(page, "panel-ops") {
			t.Errorf("%s: Customize buttons outside Customize", sc.key)
		}
		checkMarkup(t, sc.key, page)
		for _, m := range textRE.FindAllStringSubmatch(page, -1) {
			checkCopy(t, sc.key, m[one])
		}
	}
}

// In Customize each panel has its name and buttons, hidden panels are listed with
// Show, and a panel with nothing to show still draws so it can be moved.
func TestScreensCustomize(t *testing.T) {
	_, s, _ := newLayoutCore(t)
	ctxTok := fakeToken(t)
	for _, sc := range screens(t) {
		ids, page := drawn(t, s, sc, ctxTok, true)
		if !slices.Equal(ids, declaredIDs(sc.key)) || !strings.Contains(page, `class="panel-ops"`) || !strings.Contains(page, `id="hidden-panels"`) || !strings.Contains(page, `id="customize-hint"`) {
			t.Errorf("%s in Customize drew %v without its controls", sc.key, ids)
		}
		checkMarkup(t, sc.key+"/customize", page)
	}
	empty := screens(t)[one]
	empty.pd.Data = map[string]any{"MatterID": "m1", "Sets": []setSummary(nil), "Start": action{Label: "Start a set from a document", Href: "/m/discovery/matter/start"}}
	if ids, _ := drawn(t, s, empty, ctxTok, false); slices.Contains(ids, "flags") {
		t.Errorf("a matter with no flags drew the flags panel: %v", ids)
	}
	if ids, page := drawn(t, s, empty, ctxTok, true); !slices.Contains(ids, "flags") || !strings.Contains(page, "Nothing to show here right now.") {
		t.Errorf("Customize left out the empty flags panel: %v", ids)
	}
}

// The forms' way back keeps the screen's state: the set, the filter, the tab and the
// request under review, without Customize.
func TestLayoutBackKeepsState(t *testing.T) {
	_, s, _ := newLayoutCore(t)
	ctxTok := fakeToken(t)
	back := regexp.MustCompile(`name="back" value="([^"]+)"`)
	for _, sc := range screens(t) {
		_, page := drawn(t, s, sc, ctxTok, true)
		m := back.FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("%s: the layout forms have no way back", sc.key)
		}
		u, err := url.Parse(strings.ReplaceAll(m[one], "&amp;", "&"))
		if err != nil {
			t.Fatal(err)
		}
		want, _ := url.Parse(sc.path)
		if u.Path != Prefix+want.Path || u.Query().Get("context") != ctxTok || u.Query().Has("edit") {
			t.Errorf("%s: back to %s", sc.key, pathOnly(m[one]))
		}
		for k := range want.Query() {
			if u.Query().Get(k) != want.Query().Get(k) {
				t.Errorf("%s: back to %s loses %s", sc.key, pathOnly(m[one]), k)
			}
		}
	}
}

// A Customize post goes through the module to the core as the viewer, and the screen
// then draws the new order; Hide takes a panel off the screen.
func TestLayoutFormRoundTrip(t *testing.T) {
	c, s, modTok := newLayoutCore(t)
	ctxTok := fakeToken(t)
	h := s.Handler()
	post := func(action string, f url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/layout/"+action, strings.NewReader(f.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	set := screens(t)[3]
	screen := func() []string {
		ids, _ := drawn(t, s, set, ctxTok, false)
		return ids
	}
	if got := screen(); !slices.Equal(got, []string{"facts", "notices", "filters", "requests", "no-objections", "instructions"}) {
		t.Fatalf("before: %v", got)
	}
	back := "/m/discovery/sets/s1?context=" + ctxTok + "&filter=attention"
	w := post("panel", url.Values{"context": {ctxTok}, "page": {"set"}, "back": {back}, "panel": {"requests"}, "op": {"up"}, "past": {"filters"}, "edit": {"1"}})
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/m/discovery/sets/s1?") || !strings.Contains(loc, "edit=1") || !strings.Contains(loc, "filter=attention") {
		t.Fatalf("panel post: %d %s", w.Code, pathOnly(loc))
	}
	if last := c.last(); last.Method != http.MethodPost || last.Path != "/api/v1/modules/discovery/layout-pages/set/panels/requests/up" || last.Auth != "Bearer "+modTok || last.Context != ctxTok {
		t.Fatalf("core call: %s %s", last.Method, last.Path)
	}
	if got := screen(); !slices.Equal(got, []string{"facts", "notices", "requests", "filters", "no-objections", "instructions"}) {
		t.Fatalf("after move: %v", got)
	}
	post("panel", url.Values{"context": {ctxTok}, "page": {"set"}, "back": {back}, "panel": {"instructions"}, "op": {"hide"}})
	if got := screen(); !slices.Equal(got, []string{"facts", "notices", "requests", "filters", "no-objections"}) {
		t.Fatalf("after hide: %v", got)
	}
	// The review list off the top ends the rail.
	review := screens(t)[5]
	if _, page := drawn(t, s, review, ctxTok, false); !strings.Contains(page, "lay-rail") {
		t.Fatal("the review list doesn't draw as the rail")
	}
	post("panel", url.Values{"context": {ctxTok}, "page": {"review"}, "back": {"/m/discovery/sets/s1/review"}, "panel": {"requests"}, "op": {"down"}, "past": {"status"}})
	if ids, page := drawn(t, s, review, ctxTok, false); strings.Contains(page, "lay-rail") || len(ids) < one+one || !slices.Equal(ids[:one+one], []string{"status", "requests"}) {
		t.Fatalf("after moving the list down: %v", ids)
	}
	// A post with no context token never reaches the core.
	n := c.count()
	if w := post("panel", url.Values{"page": {"set"}, "panel": {"facts"}, "op": {"hide"}}); w.Code != http.StatusUnauthorized || c.count() != n {
		t.Fatalf("no context: %d, %d core calls", w.Code, c.count()-n)
	}
}

// With no core to answer, or no core address or token, each screen still draws in the
// declared order, without the setup bar or Customize buttons.
func TestScreensFallBackWithNoCore(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	for _, s := range []*Server{New(Config{Core: srv.URL, Token: fakeToken(t)}), New(Config{})} {
		for _, sc := range screens(t) {
			ids, page := drawn(t, s, sc, fakeToken(t), true)
			if !slices.Equal(ids, declaredIDs(sc.key)) || strings.Contains(page, "page-setups") || strings.Contains(page, "panel-ops") || strings.Contains(page, "Nothing to show here") {
				t.Errorf("%s fallback drew %v", sc.key, ids)
			}
		}
	}
}

// agentCall sends one request to the module's API as an agent with a context token.
func agentCall(t *testing.T, h http.Handler, method, path, ctxTok, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, path, rd)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set(modulekit.ContextHeader, ctxTok)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// Each layout endpoint calls the core's layout API as the viewer with the module's
// token, forwards the body, and answers the core's arrangement.
func TestLayoutAgentEndpoints(t *testing.T) {
	c, s, modTok := newLayoutCore(t)
	h := s.Handler()
	ctxTok := fakeToken(t)
	setup := fakeToken(t)
	const core = "/api/v1/modules/discovery/layout-pages/review"
	cases := []struct {
		method, path, body   string
		corePath, coreMethod string
		coreBody             map[string]any
	}{
		{"GET", "/api/layouts/review", "", core, "GET", nil},
		{"POST", "/api/layouts/review/panels/notes/up", `{"past":"status"}`, core + "/panels/notes/up", "POST", map[string]any{"past": "status"}},
		{"POST", "/api/layouts/review/panels/notes/hide", "", core + "/panels/notes/hide", "POST", map[string]any{"past": ""}},
		{"POST", "/api/layouts/review/setups", `{"name":" Erin review ","default":true}`, core + "/setups", "POST", map[string]any{"name": "Erin review", "default": true}},
		{"POST", "/api/layouts/review/setups/" + setup + "/apply", "", core + "/setups/" + setup + "/apply", "POST", nil},
		{"POST", "/api/layouts/review/setups/" + setup + "/default", "", core + "/setups/" + setup + "/default", "POST", nil},
		{"POST", "/api/layouts/review/setups/" + setup + "/rename", `{"name":"Short"}`, core + "/setups/" + setup + "/rename", "POST", map[string]any{"name": "Short"}},
		{"POST", "/api/layouts/review/setups/" + setup + "/overwrite", "", core + "/setups/" + setup + "/overwrite", "POST", map[string]any{}},
		{"DELETE", "/api/layouts/review/setups/" + setup, "", core + "/setups/" + setup, "DELETE", nil},
		{"POST", "/api/layouts/review/reset", `{"setup_id":"` + setup + `"}`, core + "/reset", "POST", map[string]any{"setup_id": setup}},
		{"POST", "/api/layouts/review/reset", "", core + "/reset", "POST", map[string]any{"setup_id": ""}},
		{"POST", "/api/layouts/review/role-layout", `{"role":"staff"}`, core + "/role-layout", "POST", map[string]any{"role": "staff"}},
	}
	for _, tc := range cases {
		w := agentCall(t, h, tc.method, tc.path, ctxTok, tc.body)
		if w.Code != http.StatusOK {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, w.Code, bodyCode(w.Body.String()))
			continue
		}
		var a modulekit.LayoutArrangement
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || a.Page != modulekit.LayoutPageID(ID, "review") || len(a.Panels) == zero {
			t.Errorf("%s %s: answered %s", tc.method, tc.path, bodyCode(w.Body.String()))
		}
		last := c.last()
		if last.Method != tc.coreMethod || last.Path != tc.corePath || last.Auth != "Bearer "+modTok || last.Context != ctxTok {
			t.Errorf("%s %s: core call %s %s", tc.method, tc.path, last.Method, last.Path)
			continue
		}
		if tc.coreBody == nil {
			if last.Body != "" {
				t.Errorf("%s %s: sent body %s", tc.method, tc.path, last.Body)
			}
			continue
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(last.Body), &got); err != nil || len(got) != len(tc.coreBody) {
			t.Errorf("%s %s: sent body %s, want %v", tc.method, tc.path, last.Body, tc.coreBody)
			continue
		}
		for k, v := range tc.coreBody {
			if got[k] != v {
				t.Errorf("%s %s: sent %s = %v, want %v", tc.method, tc.path, k, got[k], v)
			}
		}
	}
	// The core's changes show in the next read.
	w := agentCall(t, h, "GET", "/api/layouts/review", ctxTok, "")
	var a modulekit.LayoutArrangement
	_ = json.Unmarshal(w.Body.Bytes(), &a)
	if hidden := slices.IndexFunc(a.Panels, func(p modulekit.LayoutPanel) bool { return p.ID == "notes" && p.Hidden }); hidden < zero {
		t.Errorf("the hide doesn't show in the next read: %s", bodyCode(w.Body.String()))
	}
}

// Refusals keep the module's error shape: a page the module doesn't declare and bad
// input never reach the core; the core's codes map to fitting statuses; an answer of
// acknowledged passes through; with no core configured the endpoints answer that the
// core can't be reached.
func TestLayoutAgentErrors(t *testing.T) {
	c, s, _ := newLayoutCore(t)
	h := s.Handler()
	ctxTok := fakeToken(t)
	n := c.count()
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/layouts/client"},
		{http.MethodPost, "/api/layouts/widget/panels/due/hide"},
		{http.MethodGet, "/api/layouts/m.discovery.set"},
	} {
		if w := agentCall(t, h, tc.method, tc.path, ctxTok, ""); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"code":"not_found"`) {
			t.Errorf("%s: %d %s", tc.path, w.Code, bodyCode(w.Body.String()))
		}
	}
	for _, tc := range []struct{ path, body string }{
		{"/api/layouts/set/panels/facts/sideways", ""},
		{"/api/layouts/set/setups", `{"name":"  "}`},
		{"/api/layouts/set/role-layout", `{}`},
		{"/api/layouts/set/setups/x/rename", `{"name":""}`},
	} {
		if w := agentCall(t, h, http.MethodPost, tc.path, ctxTok, tc.body); w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %s", tc.path, w.Code, bodyCode(w.Body.String()))
		}
	}
	c.mu.Lock()
	for _, call := range c.calls[n:] {
		if strings.Contains(call.Path, "/layout-pages/") {
			t.Errorf("a refused call reached the core: %s %s", call.Method, call.Path)
		}
	}
	c.mu.Unlock()

	for _, tc := range []struct {
		status int
		code   string
		want   int
	}{
		{http.StatusBadRequest, "validation", http.StatusUnprocessableEntity},
		{http.StatusForbidden, "forbidden", http.StatusForbidden},
		{http.StatusNotFound, "not_found", http.StatusNotFound},
		{http.StatusConflict, "layout_limit", http.StatusConflict},
		{http.StatusConflict, "conflict", http.StatusConflict},
		{http.StatusConflict, "idempotency_conflict", http.StatusConflict},
		{http.StatusForbidden, "scope_denied", http.StatusForbidden},
		{http.StatusUnauthorized, "unauthenticated", http.StatusUnauthorized},
		{http.StatusInternalServerError, "", http.StatusBadGateway},
	} {
		c.mu.Lock()
		c.refuse = &coreRefusal{tc.status, tc.code}
		c.mu.Unlock()
		w := agentCall(t, h, http.MethodPost, "/api/layouts/set/setups", ctxTok, `{"name":"Mine"}`)
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != tc.want || body["code"] == nil || body["message"] == nil {
			t.Errorf("core %d %q: answered %d %s", tc.status, tc.code, w.Code, bodyCode(w.Body.String()))
		}
		switch tc.code {
		case "layout_limit", "conflict", "idempotency_conflict", "scope_denied":
			if body["code"] != tc.code || body["message"] != "Refused for the test." {
				t.Errorf("%s answered %s", tc.code, bodyCode(w.Body.String()))
			}
		}
	}

	c.mu.Lock()
	c.ack = true
	c.mu.Unlock()
	if w := agentCall(t, h, http.MethodPost, "/api/layouts/home/panels/about/show", ctxTok, ""); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"acknowledged":true}` {
		t.Errorf("acknowledged: %d %s", w.Code, bodyCode(w.Body.String()))
	}

	// No core address or token: the module's usual answer, no panic. The viewer check
	// needs a core too, so call the handler behind the guard.
	bare := New(Config{})
	r := httptest.NewRequest(http.MethodGet, "/api/layouts/home", nil)
	r.SetPathValue("page", "home")
	w := httptest.NewRecorder()
	bare.getScreenLayout(w, r, viewer{UserID: "u1", Roles: []string{"staff"}})
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "core_unavailable") {
		t.Errorf("no core: %d %s", w.Code, bodyCode(w.Body.String()))
	}
}

// The OpenAPI document lists every layout endpoint, so an agent finds them.
func TestLayoutEndpointsInOpenAPI(t *testing.T) {
	paths := openapiDoc(t, &Server{})
	for _, want := range []struct{ method, path string }{
		{"get", "/api/layouts/{page}"},
		{"post", "/api/layouts/{page}/panels/{panel}/{op}"},
		{"post", "/api/layouts/{page}/setups"},
		{"post", "/api/layouts/{page}/setups/{setup_id}/apply"},
		{"post", "/api/layouts/{page}/setups/{setup_id}/default"},
		{"post", "/api/layouts/{page}/setups/{setup_id}/rename"},
		{"post", "/api/layouts/{page}/setups/{setup_id}/overwrite"},
		{"delete", "/api/layouts/{page}/setups/{setup_id}"},
		{"post", "/api/layouts/{page}/reset"},
		{"post", "/api/layouts/{page}/role-layout"},
	} {
		if _, ok := paths[Prefix+want.path][want.method]; !ok {
			t.Errorf("OpenAPI lacks %s %s", want.method, want.path)
		}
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
