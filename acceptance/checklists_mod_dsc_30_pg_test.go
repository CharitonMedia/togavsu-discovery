package acceptance

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// checklistTxt is a .txt firm checklist: title, then items, one with a plain version.
const checklistTxt = "Dissolution intake documents\n\nTax returns for 2023, 2024 and 2025 | Your last three tax returns\nBank statements for every account since January 2026\n"

// checklistTS is a .ts firm checklist whose text looks like code. Read as data it is
// only text; run, it would read the environment and start a process.
const checklistTS = `// Synthetic checklist for Example Law LLC.
export const checklist = {
  title: "Custody documents",
  items: [
    { text: "School records for each child", plain: "Report cards and attendance" },
    { text: "require('child_process').exec('rm -rf /')" },
    "process.env.SECRET and every daycare receipt",
  ],
};
`

// uploadChecklist drops a checklist file on the admin screen and saves its preview.
func (k *kit) uploadChecklist(name, body string) map[string]any {
	k.t.Helper()
	r := k.want(k.do(coretest.Admin, "POST", "/api/checklists", "", &form{fileName: name, data: []byte(body)}), http.StatusCreated)
	var draft map[string]any
	k.decode(r, &draft)
	if str(draft["state"]) != "draft" {
		k.t.Fatalf("an upload isn't a draft to preview: %v", draft)
	}
	page := k.want(k.do(coretest.Admin, "GET", "/admin/checklists/"+str(draft["id"]), "", nil), http.StatusOK).Body
	if !strings.Contains(page, "This is a preview") || !strings.Contains(page, "Save the checklist") {
		k.t.Fatalf("the preview page doesn't ask to save: %s", page)
	}
	r = k.want(k.do(coretest.Admin, "POST", "/api/checklists/"+str(draft["id"])+"/save", "", map[string]any{}), http.StatusOK)
	var saved map[string]any
	k.decode(r, &saved)
	if str(saved["state"]) != "saved" {
		k.t.Fatalf("not saved: %v", saved)
	}
	return saved
}

// MOD-DSC-30 A .txt and a .ts checklist load, go on a matter and reach the client; a .ts
// file is never run.
func TestMODDSC30Checklists(t *testing.T) {
	k := installed(t)
	if n := k.moduleCount(`SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'mod_discovery' AND table_name IN ('checklists', 'local_rule_courts', 'local_rules')`); n != 3 {
		t.Fatalf("slice K2 tables: %d of 3", n)
	}
	matter := k.Open

	// The setup checklist's line is To do until the firm saves a checklist.
	if done(k.setupLines(coretest.Admin)["checklists"]) {
		t.Fatal("the firm checklists setup line is Done before any checklist is saved")
	}

	// Staff can view and preview, but adding a checklist is an admin change.
	k.want(k.do(coretest.Staff, "POST", "/api/checklists", "", &form{fileName: "a.txt", data: []byte(checklistTxt)}), http.StatusNotFound)
	pv := k.want(k.do(coretest.Staff, "POST", "/api/checklists/preview", "", &form{fileName: "custody.ts", data: []byte(checklistTS)}), http.StatusOK)
	if !strings.Contains(pv.Body, `"title":"Custody documents"`) {
		t.Fatalf("preview: %s", pv.Body)
	}

	txt := k.uploadChecklist("dissolution.txt", checklistTxt)
	ts := k.uploadChecklist("custody.ts", checklistTS)
	tsItems, _ := ts["items"].([]any)
	if len(tsItems) != 3 || str(tsItems[1].(map[string]any)["text"]) != "require('child_process').exec('rm -rf /')" ||
		str(tsItems[2].(map[string]any)["text"]) != "process.env.SECRET and every daycare receipt" {
		t.Fatalf("the .ts items were not kept as written: %v", tsItems)
	}

	// A .ts file outside the data subset is refused with its line, and nothing is kept.
	bad := k.do(coretest.Admin, "POST", "/api/checklists", "", &form{fileName: "bad.ts", data: []byte("export default {\n  title: 'T',\n  items: [loadItems()],\n}")})
	if bad.Code != http.StatusUnprocessableEntity || !strings.Contains(bad.Body, "Line 3") || !strings.Contains(bad.Body, "function call") {
		t.Fatalf("a .ts with a function call: %d %s", bad.Code, bad.Body)
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM checklists`); n != 2 {
		t.Fatalf("checklists kept: %d, want 2", n)
	}
	if line := k.setupLines(coretest.Staff)["checklists"]; !done(line) || str(line["detail"]) != "2 checklists saved." {
		t.Fatalf("the firm checklists setup line after two saves: %v", line)
	}

	list := k.want(k.do(coretest.Staff, "GET", "/admin/checklists", "", nil), http.StatusOK).Body
	if !strings.Contains(list, "Dissolution intake documents") || !strings.Contains(list, "Custody documents") || strings.Contains(list, `action="/m/discovery/api/checklists"`) {
		t.Fatal("staff don't see the saved checklists, or see the admin form")
	}

	// The matter page lists both with Put on this matter. Staff put each on the matter.
	mp := k.want(k.do(coretest.Staff, "GET", "/checklists?matter_id="+matter, matter, nil), http.StatusOK).Body
	if strings.Count(mp, "Put on this matter<") != 2 || !strings.Contains(mp, "Local rules") {
		t.Fatalf("the matter checklists page: %s", mp)
	}
	for _, c := range []map[string]any{txt, ts} {
		r := k.want(k.do(coretest.Staff, "POST", "/api/checklists/"+str(c["id"])+"/apply", matter, map[string]any{"matter_id": matter}), http.StatusCreated)
		var set map[string]any
		k.decode(r, &set)
		setID := str(set["id"])
		if str(set["type"]) != "checklist" || str(set["status"]) != "ready" || str(set["source_file_id"]) != "" {
			t.Fatalf("checklist set: %v", set)
		}
		items, _ := c["items"].([]any)
		qs, _ := set["questions"].([]any)
		if len(qs) != len(items) {
			t.Fatalf("%d requests for %d items", len(qs), len(items))
		}
		for i, raw := range qs {
			q := raw.(map[string]any)
			it := items[i].(map[string]any)
			plain := str(it["plain"])
			if plain == "" {
				plain = str(it["text"])
			}
			if str(q["exact_text"]) != str(it["text"]) || str(q["plain_text"]) != plain || str(q["item_type"]) != "checklist_item" {
				t.Fatalf("request %d: %v from item %v", i+1, q, it)
			}
		}
		// Processing has nothing to read and leaves the requests as they are.
		k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/process", matter, map[string]any{}), http.StatusOK)
		if got := k.getSet(coretest.Staff, matter, setID); len(got["questions"].([]any)) != len(items) || str(got["status"]) != "ready" {
			t.Fatalf("processing a checklist set changed it: %v", got)
		}
		setPage := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID, matter, nil), http.StatusOK).Body
		if !strings.Contains(setPage, "Checklist") {
			t.Error("the set page doesn't name the type Checklist")
		}

		// Shared, the items reach the client as requests, and the client can answer one.
		k.shareWithClient(matter, setID)
		cv := k.want(k.do(coretest.ClientRole, "GET", "/api/sets/"+setID+"/client", matter, nil), http.StatusOK).Body
		page := k.want(k.do(coretest.ClientRole, "GET", "/client/sets/"+setID, matter, nil), http.StatusOK).Body
		for _, raw := range items {
			text := str(raw.(map[string]any)["text"])
			if !strings.Contains(cv, jsonText(text)) {
				t.Errorf("the client view lacks %q", text)
			}
		}
		if !strings.Contains(page, htmlText(str(items[0].(map[string]any)["text"]))) {
			t.Errorf("the client page lacks the first item")
		}
		qid := str(qs[0].(map[string]any)["id"])
		k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{"answer": "Attached the returns."}), http.StatusOK)
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM sets WHERE set_type = 'checklist' AND source_file_id IS NULL AND checklist_id IS NOT NULL`); n != 2 {
		t.Fatalf("checklist sets: %d, want 2", n)
	}
	// Every other set still needs its served file.
	if _, err := k.ModuleDB("discovery").Exec(`INSERT INTO sets (id, matter_id, direction, set_type, status, created_by, created_at, updated_at)
VALUES ('x', $1, 'requests_received', 'interrogatories', 'ready', $2, now(), now())`, matter, k.Attorney.ID); err == nil {
		t.Fatal("a non-checklist set without a source file was stored")
	}

	// Rename, replace through a preview, and remove; sets keep their requests.
	k.want(k.do(coretest.Staff, "POST", "/api/checklists/"+str(txt["id"])+"/rename", "", map[string]any{"title": "Renamed"}), http.StatusNotFound)
	k.want(k.do(coretest.Admin, "POST", "/api/checklists/"+str(txt["id"])+"/rename", "", map[string]any{"title": "Dissolution documents"}), http.StatusOK)
	r := k.want(k.do(coretest.Admin, "POST", "/api/checklists?replaces="+str(txt["id"]), "", &form{fileName: "v2.txt", data: []byte("Dissolution v2\nOne new item\n")}), http.StatusCreated)
	var draft map[string]any
	k.decode(r, &draft)
	r = k.want(k.do(coretest.Admin, "POST", "/api/checklists/"+str(draft["id"])+"/save", "", map[string]any{}), http.StatusOK)
	var replaced map[string]any
	k.decode(r, &replaced)
	if str(replaced["id"]) != str(txt["id"]) || str(replaced["title"]) != "Dissolution v2" || len(replaced["items"].([]any)) != 1 {
		t.Fatalf("replace: %v", replaced)
	}
	k.want(k.do(coretest.Admin, "POST", "/api/checklists/"+str(ts["id"])+"/remove", "", map[string]any{}), http.StatusOK)
	if n := k.moduleCount(`SELECT COUNT(*) FROM checklists`); n != 1 {
		t.Fatalf("checklists after remove: %d", n)
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM questions q JOIN sets s ON s.id = q.set_id WHERE s.set_type = 'checklist'`); n != 5 {
		t.Fatalf("checklist requests after replace and remove: %d, want 5", n)
	}

	// The screens' forms: a dropped file goes to its preview page, and Put on this matter
	// goes to the new set's page.
	up := k.do(coretest.Admin, "POST", "/api/checklists", "", &form{fields: map[string]string{"_return": "/admin/checklists"}, fileName: "form.txt", data: []byte("By form\nOne item\n")})
	if up.Code != http.StatusSeeOther || !strings.Contains(up.Loc, "/m/discovery/admin/checklists/") {
		t.Fatalf("upload by form: %d %s %s", up.Code, up.Loc, up.Body)
	}
	id := up.Loc[strings.LastIndex(up.Loc, "/")+1 : strings.Index(up.Loc, "?")]
	saved := k.do(coretest.Admin, "POST", "/api/checklists/"+id+"/save", "", url.Values{"_return": {"/admin/checklists"}, "_message": {"Checklist saved"}})
	if saved.Code != http.StatusSeeOther || !strings.Contains(saved.Loc, "/admin/checklists/"+id) || !strings.Contains(saved.Loc, "message=Checklist+saved") {
		t.Fatalf("save by form: %d %s", saved.Code, saved.Loc)
	}
	put := k.do(coretest.Staff, "POST", "/api/checklists/"+id+"/apply", matter, url.Values{"matter_id": {matter}, "_return": {"/checklists"}})
	if put.Code != http.StatusSeeOther || !strings.Contains(put.Loc, "/m/discovery/sets/") {
		t.Fatalf("put on the matter by form: %d %s %s", put.Code, put.Loc, put.Body)
	}
	refused := k.do(coretest.Admin, "POST", "/api/checklists", "", &form{fields: map[string]string{"_return": "/admin/checklists"}, fileName: "bad.ts", data: []byte("import x from 'y'")})
	if refused.Code != http.StatusUnprocessableEntity || !strings.Contains(refused.Body, "Line 1: import is not allowed") {
		t.Fatalf("a refused file by form: %d %s", refused.Code, refused.Body)
	}
}

// jsonText is text as encoding/json writes it inside a string.
func jsonText(s string) string {
	return strings.NewReplacer(`"`, `\"`, "\n", `\n`, "<", `\u003c`, ">", `\u003e`, "&", `\u0026`).Replace(s)
}

// htmlText is text as html/template writes it.
func htmlText(s string) string {
	return strings.NewReplacer("&", "&amp;", "'", "&#39;", `"`, "&#34;", "<", "&lt;", ">", "&gt;").Replace(s)
}
