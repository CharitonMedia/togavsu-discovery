package acceptance

import (
	"net/http"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// Every firm user sees every matter: staff find the attorney's set in their list and
// reach it by set, question and file id.
func TestFirmUsersSeeEverySet(t *testing.T) {
	k := installed(t)
	w := k.world()
	md := k.fixture("served-1-rogs-only.md")
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "rogs-open.pdf", md)
	set := k.startSet(coretest.Attorney, w.Matter, fid, "requests_received")
	setID := str(set["id"])
	got := k.getSet(coretest.Attorney, w.Matter, setID)
	qs := got["questions"].([]any)
	qid := str(qs[0].(map[string]any)["id"])
	exhibit := k.file(coretest.Attorney, w.Matter, "exhibit.pdf", minimalPDF(), nil)

	list := k.want(k.do(coretest.Staff, "GET", "/api/sets", "", nil), http.StatusOK)
	var listed struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(list, &listed)
	found := false
	for _, row := range listed.Data {
		if str(row["id"]) == setID {
			found = true
		}
	}
	if !found {
		t.Fatalf("staff list is missing the attorney's set: %s", list.Body)
	}
	k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID, w.Matter, nil), http.StatusOK)
	k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID+"/questions/"+qid+"/history", w.Matter, nil), http.StatusOK)
	if r := k.do(coretest.Staff, "POST", "/api/matters/"+w.Matter+"/exhibits", w.Matter, map[string]any{"file_id": exhibit}); r.Code >= 300 {
		t.Fatalf("staff exhibit on the attorney's file: %d %s", r.Code, r.Body)
	}
}
