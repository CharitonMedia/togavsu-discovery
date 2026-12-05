package acceptance

import (
	"net/http"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// Matter wall: a walled matter is invisible in lists and unreachable by set, question, or file id.
func TestMatterWallInvisible(t *testing.T) {
	k := installed(t)
	w := k.world()
	md := k.fixture("served-1-rogs-only.md")
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "wall-open.pdf", md)
	openSet := k.startSet(coretest.Attorney, w.Matter, fid, "requests_received")
	openID := str(openSet["id"])
	got := k.getSet(coretest.Attorney, w.Matter, openID)
	qs := got["questions"].([]any)
	openQ := str(qs[0].(map[string]any)["id"])

	// Staff-walled matter with its own set (only attorney on the wall).
	walled := k.Walled
	k.Wall(walled, k.Attorney)
	wfid, _ := k.publishMD(coretest.Attorney, walled, "wall-secret.pdf", md)
	walledSet := k.startSet(coretest.Attorney, walled, wfid, "requests_received")
	walledID := str(walledSet["id"])
	wgot := k.getSet(coretest.Attorney, walled, walledID)
	wqs := wgot["questions"].([]any)
	walledQ := str(wqs[0].(map[string]any)["id"])
	wfile := k.file(coretest.Attorney, walled, "secret-exhibit.pdf", minimalPDF(), nil)

	// Staff home/list must not show the walled set.
	list := k.want(k.do(coretest.Staff, "GET", "/api/sets", "", nil), http.StatusOK)
	var listed struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(list, &listed)
	for _, row := range listed.Data {
		if str(row["id"]) == walledID || str(row["matter_id"]) == walled {
			t.Fatalf("walled set leaked to staff list: %#v", row)
		}
	}

	// Staff reaches the module with an open-matter context but asks for the walled set /
	// question / file by id — module must 404 after the core wall check.
	if r := k.do(coretest.Staff, "GET", "/api/sets/"+walledID, w.Matter, nil); r.Code != http.StatusNotFound {
		t.Fatalf("walled set get: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.Staff, "GET", "/api/sets/"+walledID+"/questions/"+walledQ+"/history", w.Matter, nil); r.Code != http.StatusNotFound {
		t.Fatalf("walled question: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.Staff, "POST", "/api/matters/"+walled+"/exhibits", w.Matter, map[string]any{"file_id": wfile}); r.Code != http.StatusNotFound {
		t.Fatalf("walled file/matter: %d %s", r.Code, r.Body)
	}

	// Open matter remains reachable; staff still sees the open set.
	k.want(k.do(coretest.Staff, "GET", "/api/sets/"+openID, w.Matter, nil), http.StatusOK)
	k.want(k.do(coretest.Staff, "GET", "/api/sets/"+openID+"/questions/"+openQ+"/history", w.Matter, nil), http.StatusOK)
}
