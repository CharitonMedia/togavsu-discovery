package acceptance

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// discoveryCategory is Doc Tender's discovery category as a file's category_id holds
// it: its key, once the core lists the category.
func (k *kit) discoveryCategory() string {
	k.t.Helper()
	var cats struct {
		Data []struct {
			Key string `json:"key"`
		} `json:"data"`
	}
	k.want(k.coreJSON(coretest.Admin, "/api/v1/doc-tender/categories", &cats), http.StatusOK)
	for _, c := range cats.Data {
		if c.Key == "discovery" {
			return c.Key
		}
	}
	k.t.Fatal("no discovery category")
	return ""
}

func (k *kit) matterDeadlineCount(matter string) int {
	k.t.Helper()
	var deadlines struct {
		Data []any `json:"data"`
	}
	k.want(k.coreJSON(coretest.Attorney, "/api/v1/deadlines?matter_id="+matter, &deadlines), http.StatusOK)
	return len(deadlines.Data)
}

// MOD-DSC-20 Selecting a document and choosing Interrogatories starts a set without
// typing an id. The picker puts the file Doc Tender filed as discovery first, then the
// newest; a file never starts two sets of the same direction.
func TestMODDSC20StartWithoutTypingAnID(t *testing.T) {
	k := installed(t)
	w := k.world()
	served, _ := k.publishMD(coretest.Attorney, w.Matter, "served-rogs.pdf", k.fixture("served-1-rogs-only.md"))
	newer, _ := k.publishMD(coretest.Attorney, w.Matter, "cover-letter.pdf", "Cover letter for the served requests.")
	k.As(coretest.Attorney).Must(http.StatusOK, "PATCH", "/api/v1/files/"+served, map[string]any{"category_id": k.discoveryCategory()})
	if f := k.coreJSON(coretest.Attorney, "/api/v1/files/"+served, nil); !strings.Contains(f.Body, `"category_id":"discovery"`) {
		t.Fatalf("the file's category: %s", f.Body)
	}

	// The ROGs / RFP menu's Interrogatories opens the picker with the type chosen.
	page := k.want(k.do(coretest.Staff, "GET", "/matter/start?matter_id="+w.Matter+"&type=interrogatories", w.Matter, nil), http.StatusOK).Body
	if strings.Contains(page, `id="file-id"`) {
		t.Fatal("the start page asks for a typed document id")
	}
	if !strings.Contains(page, `name="type" value="interrogatories" checked`) {
		t.Fatal("Interrogatories isn't chosen on the picker")
	}
	ids := regexp.MustCompile(`type="radio" name="file_id" value="([^"]+)"`).FindAllStringSubmatch(page, -1)
	if len(ids) != 2 || ids[0][1] != served || ids[1][1] != newer {
		t.Fatalf("the discovery file should come first, then the newest: %v", ids)
	}
	if !strings.Contains(page, "matterbar-tag") || !strings.Contains(page, "bytes") {
		t.Fatal("the picker doesn't tag the discovery file or show sizes")
	}

	// Agents get the same list.
	var list struct {
		Data []struct {
			ID        string `json:"id"`
			Discovery bool   `json:"discovery"`
			SizeBytes int64  `json:"size_bytes"`
			Added     string `json:"added_on"`
		} `json:"data"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/matters/"+w.Matter+"/start-files", w.Matter, nil), http.StatusOK), &list)
	if len(list.Data) != 2 || list.Data[0].ID != served || !list.Data[0].Discovery || list.Data[0].SizeBytes == 0 || list.Data[0].Added == "" {
		t.Fatalf("start files: %+v", list.Data)
	}

	// Staff pick the document and Interrogatories, and the set starts: no id typed.
	form := url.Values{"matter_id": {w.Matter}, "file_id": {served}, "type": {"interrogatories"},
		"_return": {"/matter?matter_id=" + w.Matter}}
	db := k.ModuleDB("discovery")
	before := k.matterDeadlineCount(w.Matter)
	if _, err := db.Exec(`ALTER TABLE set_deadlines ADD CONSTRAINT test_refuse_insert CHECK (false) NOT VALID`); err != nil {
		t.Fatal(err)
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets", w.Matter,
		map[string]any{"matter_id": w.Matter, "file_id": served, "type": "interrogatories"}), http.StatusBadGateway)
	if n := k.modQuery(`SELECT COUNT(*) FROM sets WHERE source_file_id = $1`, served); n != 0 {
		t.Fatalf("failed start left %d sets for the file", n)
	}
	if _, err := db.Exec(`ALTER TABLE set_deadlines DROP CONSTRAINT test_refuse_insert`); err != nil {
		t.Fatal(err)
	}
	r := k.do(coretest.Staff, "POST", "/api/sets", w.Matter, form)
	if r.Code != http.StatusSeeOther || !strings.Contains(r.Loc, "/matter") {
		t.Fatalf("start by form: %d %s %s", r.Code, r.Loc, r.Body)
	}
	if got := k.matterDeadlineCount(w.Matter) - before; got != 2 {
		t.Fatalf("start retry left %d new calendar deadlines, want 2", got)
	}
	if n := k.modQuery(`SELECT COUNT(*) FROM sets WHERE source_file_id = $1 AND direction = 'requests_received' AND type_override = 'interrogatories'`, served); n != 1 {
		t.Fatalf("%d interrogatory sets from the file", n)
	}
	var setID string
	if err := k.ModuleDB("discovery").QueryRow(`SELECT id FROM sets WHERE source_file_id = $1`, served).Scan(&setID); err != nil {
		t.Fatal(err)
	}

	// The same file again, as requests: refused with a plain message and the set it
	// started, for an agent and for the form.
	again := k.do(coretest.Attorney, "POST", "/api/sets", w.Matter, map[string]any{"matter_id": w.Matter, "file_id": served, "type": "requests_for_production"})
	if again.Code != http.StatusConflict || str(again.JSON["existing_set_id"]) != setID || !strings.Contains(str(again.JSON["message"]), "already started a set") {
		t.Fatalf("second set: %d %s", again.Code, again.Body)
	}
	form.Set("type", "mixed")
	back := k.do(coretest.Staff, "POST", "/api/sets", w.Matter, form)
	if back.Code != http.StatusSeeOther || !strings.Contains(back.Loc, "/sets/"+setID) || !strings.Contains(back.Loc, "message=") {
		t.Fatalf("second set by form should open the first: %d %s", back.Code, back.Loc)
	}
	if n := k.modQuery(`SELECT COUNT(*) FROM sets WHERE source_file_id = $1 AND direction = 'requests_received'`, served); n != 1 {
		t.Fatalf("the file started %d sets of requests", n)
	}
	// Answers received are the other direction: that one set is allowed.
	k.want(k.do(coretest.Staff, "POST", "/api/sets", w.Matter, map[string]any{"matter_id": w.Matter, "file_id": served, "type": "answers_received"}), http.StatusCreated)

	// The picker says which document already started a set.
	page = k.want(k.do(coretest.Staff, "GET", "/matter/start?matter_id="+w.Matter, w.Matter, nil), http.StatusOK).Body
	if !strings.Contains(page, "Already started") {
		t.Fatal("the picker doesn't say the file already started a set")
	}

	// The Documents view's file action opens the start page for that file alone, with
	// the type choice.
	one := k.want(k.do(coretest.Staff, "GET", "/matter/start?file_id="+newer, w.Matter, nil), http.StatusOK).Body
	if !strings.Contains(one, `name="file_id" value="`+newer+`"`) || strings.Contains(one, `type="radio" name="file_id"`) || !strings.Contains(one, "cover-letter.pdf") {
		t.Fatal("the file action doesn't show the file alone")
	}
	for _, typ := range []string{"interrogatories", "requests_for_production", "requests_for_admission", "mixed", "answers_received"} {
		if !strings.Contains(one, `name="type" value="`+typ+`"`) {
			t.Fatalf("the type choice lacks %s", typ)
		}
	}
	// A file on another matter is refused.
	otherMatter, _ := k.Matter("Other v. Sample", "", nil)
	other := k.file(coretest.Attorney, otherMatter, "other.pdf", []byte("other"), nil)
	k.want(k.do(coretest.Staff, "GET", "/matter/start?matter_id="+w.Matter+"&file_id="+other, w.Matter, nil), http.StatusNotFound)
}
