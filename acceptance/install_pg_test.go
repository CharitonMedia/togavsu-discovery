package acceptance

import (
	"html"
	"net/http"
	"strings"
	"testing"

	discovery "github.com/CharitonMedia/togavsu-discovery"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

var moduleTables = []string{
	"sets", "set_texts", "questions", "answer_history", "firm_answers", "supplements",
	"privilege_entries", "objections", "people_found", "analyses", "file_producibility",
	"exhibit_counters", "exhibit_assignments", "recommendations", "productions",
	"production_items", "templates", "received_events", "exhibits", "privilege_log",
}

type permission struct {
	Scope    string `json:"scope"`
	Required bool   `json:"required"`
	Approved bool   `json:"approved"`
}

func (k *kit) permissions() []permission {
	k.t.Helper()
	var v struct {
		Permissions []permission `json:"permissions"`
	}
	k.decode(k.Admin.Must(http.StatusOK, "GET", "/api/v1/modules/"+discovery.ID, nil), &v)
	return v.Permissions
}

func (k *kit) decide(decline ...string) coretest.Resp {
	k.t.Helper()
	var ds []map[string]string
	for _, p := range k.permissions() {
		d := "approve"
		for _, s := range decline {
			if s == p.Scope {
				d = "decline"
			}
		}
		ds = append(ds, map[string]string{"scope": p.Scope, "decision": d})
	}
	return k.Admin.Do("POST", "/api/v1/modules/"+discovery.ID+"/permissions", map[string]any{"decisions": ds})
}

// MOD-DSC-01 The package installs with its scopes and creates mod_discovery with every table and view.
func TestMODDSC01Install(t *testing.T) {
	k := newKit(t)
	k.Install(k.signed)
	if len(k.Runtime.Deployments()) != 0 || k.SchemaExists(discovery.ID) {
		t.Fatal("the module ran before approval")
	}
	f, _ := installable(t)
	m, err := modulekit.ParseManifest(f[modulekit.ManifestFile])
	if err != nil {
		t.Fatal(err)
	}
	perms := map[string]permission{}
	for _, p := range k.permissions() {
		perms[p.Scope] = p
	}
	if len(perms) != len(m.Permissions) {
		t.Fatalf("%d permissions listed, the manifest asks %d", len(perms), len(m.Permissions))
	}
	tab := html.UnescapeString(k.Admin.Must(http.StatusOK, "GET", "/admin?tab=modules", nil).Body)
	for _, p := range m.Permissions {
		got, ok := perms[p.Scope]
		if !ok || got.Required != p.IsRequired() || got.Approved {
			t.Errorf("permission %s: %+v", p.Scope, got)
		}
		if !strings.Contains(tab, `name="scope:`+p.Scope+`"`) {
			t.Errorf("the Modules tab offers no decision on %s", p.Scope)
		}
	}
	k.ApproveAll(discovery.ID)
	if dep := k.Last(discovery.ID); dep.Version != discovery.Version || dep.Secrets["togavsu_db_schema"] != "mod_discovery" {
		t.Fatalf("deployment %+v", dep)
	}
	for _, name := range moduleTables {
		var reg *string
		if err := k.ModuleDB(discovery.ID).QueryRow(`SELECT to_regclass($1)::text`, name).Scan(&reg); err != nil || reg == nil || *reg == "" {
			t.Errorf("mod_discovery.%s is missing", name)
		}
	}
	k.want(k.do(coretest.Staff, "GET", "/home", "", nil), http.StatusOK)

	t.Run("declining a required scope cancels", func(t *testing.T) {
		k := newKit(t)
		k.Install(k.signed)
		if r := k.decide("matters:read"); r.Code != http.StatusConflict && r.Code != http.StatusUnprocessableEntity {
			t.Fatalf("decline: %d %s", r.Code, r.Body)
		}
		var v struct {
			Status string `json:"status"`
		}
		r := k.Admin.Do("GET", "/api/v1/modules/"+discovery.ID, nil)
		if r.Code == http.StatusOK {
			k.decode(r, &v)
		}
		if (r.Code != http.StatusNotFound && v.Status != "cancelled") || len(k.Runtime.Deployments()) != 0 || k.SchemaExists(discovery.ID) {
			t.Fatalf("after declining matters:read: %d %s, %d deployments", r.Code, r.Body, len(k.Runtime.Deployments()))
		}
	})
}
