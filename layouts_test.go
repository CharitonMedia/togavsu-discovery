package discovery

import (
	"bytes"
	"encoding/json"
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

// layoutCore is a fake core for the layout tests: it verifies context tokens as a staff
// user and keeps one arrangement per page, starting from the manifest's order, changing
// it on panel posts the way the core does.
type layoutCore struct {
	mu    sync.Mutex
	pages map[string]*modulekit.LayoutArrangement
	calls []string
}

func (c *layoutCore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization")+" "+r.Header.Get(modulekit.ContextHeader))
	if r.URL.Path == "/api/v1/modules/"+ID+"/context-tokens/verify" {
		writeJSON(w, http.StatusOK, map[string]any{"viewer_user_id": "user-staff", "roles": []string{"staff"}})
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/modules/"+ID+"/layout-pages/")
	if !ok || r.Header.Get(modulekit.ContextHeader) == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"code": "not_found", "message": "not found"})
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
		_ = json.NewDecoder(r.Body).Decode(&body)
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
			a.Panels[at], a.Panels[past] = a.Panels[past], a.Panels[at]
		}
		a.Current = ""
	}
	writeJSON(w, http.StatusOK, a)
}

func newLayoutCore(t *testing.T) (*layoutCore, *Server) {
	t.Helper()
	c := &layoutCore{pages: map[string]*modulekit.LayoutArrangement{}}
	srv := httptest.NewServer(c)
	t.Cleanup(srv.Close)
	return c, New(Config{Core: srv.URL, Token: "module-token"})
}

var panelIDs = regexp.MustCompile(`<section class="card panel" id="panel-([a-z-]+)">`)

// drawn draws page's screen for the request and answers the panel ids in drawn order
// and the page's HTML.
func drawn(t *testing.T, s *Server, r *http.Request, name, page string, data any) ([]string, string) {
	t.Helper()
	pd := pageData{Title: "Synthetic", Context: r.URL.Query().Get("context"), Data: data}
	sc, err := drawScreen(s.layout(r, page), name, pd)
	if err != nil {
		t.Fatal(err)
	}
	pd.Screen = sc
	var buf bytes.Buffer
	if err := pages.ExecuteTemplate(&buf, name, pd); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range panelIDs.FindAllStringSubmatch(buf.String(), -1) {
		ids = append(ids, m[one])
	}
	return ids, buf.String()
}

// screens is each arrangeable screen: its template, layout page and synthetic data.
var screens = []struct {
	name, page string
	data       any
}{
	{"home", "home", map[string]any{"Sets": nil}},
	{"matter", "matter", map[string]any{"MatterID": "m-1", "Sets": nil, "Flags": []string{"Synthetic flag"}}},
	{"start", "start", map[string]any{"MatterID": "m-1"}},
	{"set", "set", map[string]any{"Title": "First Interrogatories", "Status": "draft", "Type": "interrogatories", "Instructions": "Answer each.", "Definitions": "You means Avery Sample."}},
	{"admin", "library", map[string]any{"Objections": nil}},
}

func declaredIDs(page string) []string {
	var ids []string
	for _, side := range []bool{false, true} {
		for _, p := range declaredLayout(page).Panels {
			if p.Side == side && !p.Hidden {
				ids = append(ids, p.ID)
			}
		}
	}
	return ids
}

// Every staff screen is declared in the manifest and draws its panels in the declared
// order, with the setup bar, when no one has changed it.
func TestScreensDrawDeclaredOrder(t *testing.T) {
	_, s := newLayoutCore(t)
	for _, sc := range screens {
		if len(declaredLayout(sc.page).Panels) < one+one {
			t.Fatalf("%s: the manifest declares %d panels", sc.page, len(declaredLayout(sc.page).Panels))
		}
		ids, html := drawn(t, s, httptest.NewRequest(http.MethodGet, "/"+sc.name+"?context=ctx-staff", nil), sc.name, sc.page, sc.data)
		if !slices.Equal(ids, declaredIDs(sc.page)) {
			t.Fatalf("%s drew %v, want %v", sc.page, ids, declaredIDs(sc.page))
		}
		if !strings.Contains(html, `id="page-setups"`) || !strings.Contains(html, `href="/ui/static/app.css"`) || !strings.Contains(html, `action="/m/discovery/layout/reset"`) {
			t.Fatalf("%s: no setup bar or core stylesheet", sc.page)
		}
	}
}

// A Customize post goes through the module to the core as the viewer, and the screen
// then draws the new order; Hide takes a panel off the screen.
func TestLayoutFormRoundTrip(t *testing.T) {
	c, s := newLayoutCore(t)
	h := s.Handler()
	post := func(action string, f url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/layout/"+action, strings.NewReader(f.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	screen := func() []string {
		ids, _ := drawn(t, s, httptest.NewRequest(http.MethodGet, "/sets/s-1?context=ctx-staff", nil), "set", "set", screens[len(screens)-2].data)
		return ids
	}
	if got := screen(); !slices.Equal(got, []string{"summary", "instructions", "definitions", "questions"}) {
		t.Fatalf("before: %v", got)
	}
	back := "/m/discovery/sets/s-1?context=ctx-staff"
	w := post("panel", url.Values{"context": {"ctx-staff"}, "page": {"set"}, "back": {back}, "panel": {"questions"}, "op": {"up"}, "past": {"definitions"}, "edit": {"1"}})
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/m/discovery/sets/s-1?") || !strings.Contains(loc, "edit=1") {
		t.Fatalf("panel post: %d %s", w.Code, loc)
	}
	if last := c.calls[len(c.calls)-1]; last != "POST /api/v1/modules/discovery/layout-pages/set/panels/questions/up Bearer module-token ctx-staff" {
		t.Fatalf("core call: %s", last)
	}
	if got := screen(); !slices.Equal(got, []string{"summary", "instructions", "questions", "definitions"}) {
		t.Fatalf("after move: %v", got)
	}
	post("panel", url.Values{"context": {"ctx-staff"}, "page": {"set"}, "back": {back}, "panel": {"instructions"}, "op": {"hide"}})
	if got := screen(); !slices.Equal(got, []string{"summary", "questions", "definitions"}) {
		t.Fatalf("after hide: %v", got)
	}
	// A post with no context token never reaches the core.
	n := len(c.calls)
	if w := post("panel", url.Values{"page": {"set"}, "panel": {"summary"}, "op": {"hide"}}); w.Code != http.StatusUnauthorized || len(c.calls) != n {
		t.Fatalf("no context: %d, %d core calls", w.Code, len(c.calls)-n)
	}
}

// With no core to answer, each screen still draws in the declared order, without the
// setup bar or Customize buttons.
func TestScreensFallBackWithNoCore(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	s := New(Config{Core: srv.URL, Token: "module-token"})
	for _, sc := range screens {
		ids, html := drawn(t, s, httptest.NewRequest(http.MethodGet, "/"+sc.name+"?context=ctx-staff&edit=1", nil), sc.name, sc.page, sc.data)
		if !slices.Equal(ids, declaredIDs(sc.page)) || strings.Contains(html, "page-setups") || strings.Contains(html, "panel-ops") {
			t.Fatalf("%s fallback drew %v", sc.page, ids)
		}
	}
}
