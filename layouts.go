package discovery

import (
	"bytes"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"sync"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// Screen layouts (PRD 8.6). Each staff screen is split into panels that every firm user
// (staff, paralegal, attorney or admin) can move up and down, move between the main and
// side columns, hide and show, and save as named setups. The manifest's layout_pages
// list the panels in the order the screen draws them before anyone changes it; the core
// keeps each person's arrangement, and this file draws the screen in that order with
// the kit's setup bar and Customize buttons. A layout changes only where panels sit,
// never what data the viewer can read. Client portal pages and the widget have no
// layout.
//
// How a slice adds a layout page:
//
//  1. Declare it in package/togavsu-module.yaml under layout_pages: a page id, a title,
//     optional tabs, and its panels in the order the screen draws them today (side: true
//     starts a panel in the side column, hidden: true starts it hidden).
//  2. Add the page template's name and the page id to layoutScreens below. That list is
//     also the set of pages the agent endpoints under /api/layouts/{page} accept.
//  3. Draw the page from LayoutViewFor, which s.page already does for every template in
//     layoutScreens: the page template calls {{template "screen" .}} between its
//     head and foot, and each panel's body is a template named <template>-<panel id>
//     that gets the page's pageData. A body that draws nothing is left off the screen
//     (outside Customize), so a panel with nothing to show today takes no room. A page
//     with layout tabs names the tab its data shows in screenTab.
//  4. Add the page to the screens table in layouts_test.go, so the tests check that it
//     draws its panels in the declared order, follows a move, and falls back with no
//     core.
//
// A panel the viewer hid is not drawn, and a screen must not do anything a hidden panel
// stands for (mark messages read, claim an intent). Check the layout's Visible(panel)
// first. No Discovery screen does anything when it is opened today.

// layoutAction is the frame address of the layout form handler.
const layoutAction = Prefix + "/layout"

// layoutScreens maps each arrangeable page template to its layout_pages id. The agent
// endpoints accept exactly these page ids; TestLayoutScreensMatchManifest keeps this
// list and the manifest the same.
var layoutScreens = map[string]string{
	"home":   "home",
	"matter": "matter",
	"start":  "start",
	"set":    "set",
	"review": "review",
	"admin":  "library",
}

// isLayoutPage reports whether page is one of the module's layout_pages ids.
func isLayoutPage(page string) bool {
	for _, p := range layoutScreens {
		if p == page {
			return true
		}
	}
	return false
}

// screenTab is the layout tab a page's data shows: the set page's Requests or Client
// tab. Pages without layout tabs answer "".
func screenTab(name string, data any) string {
	if name == "set" {
		if d, ok := data.(setPageData); ok && d.Client != nil {
			return "client"
		}
		return "requests"
	}
	return ""
}

// layoutClient calls the core's module layout API with the module's token.
func (s *Server) layoutClient() modulekit.LayoutClient {
	return modulekit.LayoutClient{Core: s.c.Core, Token: s.c.Token, Module: ID, HTTP: s.c.HTTP}
}

// layoutReady reports whether the module can call the core's layout API at all.
func (s *Server) layoutReady() bool {
	return strings.TrimSpace(s.c.Core) != "" && strings.TrimSpace(s.c.Token) != ""
}

// layoutForms takes the setup bar's and Customize buttons' posts. The viewer must be a
// firm user the module serves, as on every screen; the core then changes that viewer's
// layout only.
func (s *Server) layoutForms() http.HandlerFunc {
	h := modulekit.LayoutFormHandler(s.layoutClient())
	return s.guard(false, func(w http.ResponseWriter, r *http.Request, _ viewer) { h.ServeHTTP(w, r) })
}

// screenLayout is one screen's layout: the viewer's arrangement when the core answers
// (live), else the manifest's order with no setup bar, so the screen always draws.
type screenLayout struct {
	modulekit.LayoutView
	live bool
}

// Bar, Buttons and HiddenPanels draw nothing on the fallback layout.
func (l screenLayout) Bar() template.HTML {
	if !l.live {
		return ""
	}
	return l.LayoutView.Bar()
}

func (l screenLayout) Buttons(panel string) template.HTML {
	if !l.live {
		return ""
	}
	return l.LayoutView.Buttons(panel)
}

func (l screenLayout) HiddenPanels(tab string) template.HTML {
	if !l.live {
		return ""
	}
	return l.LayoutView.HiddenPanels(tab)
}

// editing reports whether the viewer is in Customize on a live layout.
func (l screenLayout) editing() bool { return l.live && l.Editing }

// fallbackLayout is page in the manifest's order with no controls.
func fallbackLayout(page string) screenLayout {
	return screenLayout{LayoutView: modulekit.LayoutView{Page: page, Arrangement: declaredLayout(page)}}
}

// layout reads the viewer's arrangement of page, or the manifest's order when the core
// can't answer.
func (s *Server) layout(r *http.Request, page string) screenLayout {
	if !s.layoutReady() {
		return fallbackLayout(page)
	}
	if r.URL.Query().Get(modulekit.ContextParam) == "" {
		// A request that carries the context token in a header or form field: the
		// kit reads it, and the forms' way back, from the address.
		if tok := contextToken(r); tok != "" {
			u := *r.URL
			q := u.Query()
			q.Set(modulekit.ContextParam, tok)
			u.RawQuery = q.Encode()
			r = r.Clone(r.Context())
			r.URL = &u
		}
	}
	v, err := modulekit.LayoutViewFor(r, s.layoutClient(), page, layoutAction)
	if err != nil {
		s.logf("discovery: layout of %s: %v", page, err)
		return fallbackLayout(page)
	}
	return screenLayout{LayoutView: v, live: true}
}

var (
	declaredOnce  sync.Once
	declaredPages map[string]modulekit.LayoutPage
)

// installedManifest is the manifest as the core installs it: the package with the
// parts package/pending.yaml holds back taken out, so a part the pinned core doesn't
// know yet (file_items) doesn't hide the layout pages.
func installedManifest() (modulekit.Manifest, error) {
	files, err := Files()
	if err != nil {
		return modulekit.Manifest{}, err
	}
	ip, err := modulekit.Installable(files)
	if err != nil {
		return modulekit.Manifest{}, err
	}
	return modulekit.ParseManifest(ip.Files[modulekit.ManifestFile])
}

// declaredLayout is page as the manifest declares it: the standard layout.
func declaredLayout(page string) modulekit.LayoutArrangement {
	declaredOnce.Do(func() {
		declaredPages = map[string]modulekit.LayoutPage{}
		m, err := installedManifest()
		if err != nil {
			return
		}
		for _, p := range m.LayoutPages {
			declaredPages[p.ID] = p
		}
	})
	p := declaredPages[page]
	a := modulekit.LayoutArrangement{Page: modulekit.LayoutPageID(ID, page), Title: p.Title}
	firstTab := ""
	if len(p.Tabs) > zero {
		firstTab = p.Tabs[zero].ID
	}
	for _, side := range []bool{false, true} {
		order := zero
		for _, pn := range p.Panels {
			if pn.Side != side {
				continue
			}
			col := "main"
			if side {
				col = "side"
			}
			tab := pn.Tab
			if tab == "" {
				tab = firstTab
			}
			a.Panels = append(a.Panels, modulekit.LayoutPanel{ID: pn.ID, Title: pn.Title, Tab: tab, Column: col, Side: side, Hidden: pn.Hidden, Order: order})
			order++
		}
	}
	return a
}

// drawnPanel is one shown panel with its body drawn.
type drawnPanel struct {
	ID, Title string
	Editing   bool
	Buttons   template.HTML
	Body      template.HTML
}

// drawnScreen is a screen's panels in the viewer's order, for the "screen" template.
// Page is the layout page id, so a page's stylesheet can scope rules to its screen.
type drawnScreen struct {
	Page       string
	Bar        template.HTML
	Main, Side []drawnPanel
	Hidden     template.HTML
	// Rail is true when the first shown main panel is the review page's request list,
	// which then draws as the rail beside the other main panels, as it did before.
	Rail bool
}

// emptyPanel is what Customize shows in a panel with nothing to show right now, so the
// person can still move or hide it.
const emptyPanel = `<p class="muted lay-empty">Nothing to show here right now.</p>`

// drawScreen draws each shown panel of l on tab from the template named
// <name>-<panel id>, with pd as the panel's data. Hidden panels are not drawn.
func drawScreen(l screenLayout, name, tab string, pd pageData) (*drawnScreen, error) {
	out := &drawnScreen{Page: l.Page, Bar: l.Bar(), Hidden: l.HiddenPanels(tab)}
	for _, side := range []bool{false, true} {
		for _, p := range l.Column(tab, side) {
			var buf bytes.Buffer
			if err := pages.ExecuteTemplate(&buf, name+"-"+p.ID, pd); err != nil {
				return nil, fmt.Errorf("panel %s: %w", p.ID, err)
			}
			body := buf.String()
			if strings.TrimSpace(body) == "" {
				if !l.editing() {
					continue
				}
				body = emptyPanel
			}
			d := drawnPanel{ID: p.ID, Title: p.Title, Editing: l.editing(), Buttons: l.Buttons(p.ID), Body: template.HTML(body)}
			if side {
				out.Side = append(out.Side, d)
			} else {
				out.Main = append(out.Main, d)
			}
		}
	}
	out.Rail = name == "review" && len(out.Main) > one && out.Main[zero].ID == "requests"
	return out, nil
}

// screenFor draws the screen of a page template in layoutScreens for the request, or
// answers nil for a page without a layout.
func (s *Server) screenFor(r *http.Request, name string, pd pageData) (*drawnScreen, error) {
	page, ok := layoutScreens[name]
	if !ok {
		return nil, nil
	}
	return drawScreen(s.layout(r, page), name, screenTab(name, pd.Data), pd)
}

// fallbackScreen draws a page template in the manifest's order with no controls, for
// drawing a page without a request.
func fallbackScreen(name string, pd pageData) (*drawnScreen, error) {
	page, ok := layoutScreens[name]
	if !ok {
		return nil, nil
	}
	return drawScreen(fallbackLayout(page), name, screenTab(name, pd.Data), pd)
}
