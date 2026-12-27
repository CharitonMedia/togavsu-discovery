package discovery

import (
	"net/http"
	"strings"
	"testing"
)

// Every operationId is unique across all route groups, so each one names a single
// agent tool no matter which slice registered it.
func TestRouteGroupsOperationIDsUnique(t *testing.T) {
	s := &Server{}
	seen := map[string]string{}
	for _, g := range sortedGroups() {
		for _, rt := range g.Routes(s) {
			if rt.Op == "" {
				continue
			}
			where := g.Name + ": " + rt.Method + " " + rt.Path
			if other, dup := seen[rt.Op]; dup {
				t.Errorf("operationId %q is on %s and %s", rt.Op, other, where)
			}
			seen[rt.Op] = where
		}
	}
	if len(seen) == zero {
		t.Fatal("no operationIds found")
	}
}

// A method and path pair belongs to one group; the mux would refuse the second at start.
func TestRouteGroupsPathsUnique(t *testing.T) {
	s := &Server{}
	seen := map[string]string{}
	for _, g := range sortedGroups() {
		for _, rt := range g.Routes(s) {
			key := rt.Method + " " + rt.Path
			if other, dup := seen[key]; dup {
				t.Errorf("%s is in groups %s and %s", key, other, g.Name)
			}
			seen[key] = g.Name
		}
	}
	// Handler builds the mux from every group; a clash panics here.
	_ = s.Handler()
}

// Groups come out in name order, each name once, and the core table is one of them.
func TestRouteGroupsOrdered(t *testing.T) {
	gs := sortedGroups()
	names := map[string]bool{}
	for i, g := range gs {
		if names[g.Name] {
			t.Errorf("group %s registered twice", g.Name)
		}
		names[g.Name] = true
		if i > zero && gs[i-one].Name > g.Name {
			t.Errorf("group %s comes after %s", g.Name, gs[i-one].Name)
		}
	}
	for _, want := range []string{"core", "foundation"} {
		if !names[want] {
			t.Errorf("group %s is not registered", want)
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("registering a group name twice did not panic")
		}
	}()
	registerRoutes("core", (*Server).coreRoutes)
}

// A group a slice registers lands in routes(), in its guard, and in the OpenAPI
// document, with nothing else to edit.
func TestRouteGroupAddsToOpenAPI(t *testing.T) {
	saved := routeGroups
	t.Cleanup(func() { routeGroups = saved })
	routeGroups = append(append([]routeGroup(nil), saved...), routeGroup{Name: "zz-probe", Routes: func(s *Server) []route {
		return []route{
			{Method: "GET", Path: "/api/zz-probe/{id}", Op: "getZzProbe", Summary: "Probe", h: func(http.ResponseWriter, *http.Request, viewer) {}},
			{Method: "GET", Path: "/zz-probe", Summary: "Probe page", Page: true, h: func(http.ResponseWriter, *http.Request, viewer) {}},
		}
	}})
	s := &Server{}
	found := false
	for _, rt := range s.routes() {
		if strings.HasPrefix(rt.Path, "/api/zz-probe") || rt.Path == "/zz-probe" {
			if rt.handler == nil {
				t.Errorf("%s has no guarded handler", rt.Path)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("the probe group's routes are not in routes()")
	}
	// The document lists the probe group's API endpoint at its module-relative
	// path -- the core calls "/m/" + module id + the listed path -- and no page.
	op, ok := openapiDoc(t, s)["/api/zz-probe/{id}"]["get"]
	if !ok || op["operationId"] != "getZzProbe" {
		t.Fatalf("OpenAPI lacks the probe group's endpoint: %v", op)
	}
	if _, ok := openapiDoc(t, s)["/zz-probe"]; ok {
		t.Fatal("a page route is in the OpenAPI document")
	}
}
