package acceptance

import (
	"net/http"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// A real core delivery reaches the module: the core signs events with a timestamp and a
// sender binding, and trashing a set's source marks the set.
func TestCoreEventDelivered(t *testing.T) {
	k := installed(t)
	w := k.world()
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "evt.pdf", k.fixture("served-1-rogs-only.md"))
	set := k.startSet(coretest.Attorney, w.Matter, fid, "requests_received")
	k.DeliverEvents()
	// A change to the source (Doc Tender filing it, or an edit) is heard and the set is
	// reprocessed in the background.
	before := k.moduleCount(`SELECT COUNT(*) FROM sets WHERE id = $1 AND updated_at = (SELECT updated_at FROM sets WHERE id = $1)`, str(set["id"]))
	var stamp string
	if err := k.ModuleDB("discovery").QueryRow(`SELECT updated_at::text FROM sets WHERE id = $1`, str(set["id"])).Scan(&stamp); err != nil || before != 1 {
		t.Fatal(err)
	}
	k.As(coretest.Attorney).Must(http.StatusOK, "PATCH", "/api/v1/files/"+fid, map[string]any{"shared_with_client": true})
	k.DeliverEvents()
	// A share change leaves the Markdown copy as it was, so nothing is reprocessed.
	if n := k.moduleCount(`SELECT COUNT(*) FROM sets WHERE id = $1 AND updated_at::text = $2`, str(set["id"]), stamp); n != 1 {
		t.Fatal("a share change reprocessed the set")
	}
	// A new Markdown copy does reprocess it.
	var vs struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	k.want(k.coreJSON(coretest.Attorney, "/api/v1/files/"+fid+"/versions", &vs), http.StatusOK)
	k.SeedMarkdownRendition(k.As(coretest.Attorney), fid, vs.Data[0].ID, k.fixture("served-1-rogs-only.md")+"\n\nINTERROGATORY NO. 99: State your favorite color.\n")
	k.As(coretest.Attorney).Must(http.StatusOK, "PATCH", "/api/v1/files/"+fid, map[string]any{"shared_with_client": false})
	k.DeliverEvents()
	if n := k.moduleCount(`SELECT COUNT(*) FROM questions WHERE set_id = $1 AND number = '99'`, str(set["id"])); n != 1 {
		t.Fatal("a new Markdown copy was not reprocessed")
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM received_events WHERE action = 'file.updated' AND record_id = $1`, fid); n < 1 {
		t.Fatal("file.updated not received")
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM received_events WHERE action = 'file.updated' AND record_id = $1 AND status = 'done'`, fid); n < 1 {
		t.Fatal("file.updated not handled")
	}
	k.As(coretest.Attorney).Must(http.StatusOK, "POST", "/api/v1/files/"+fid+"/trash", map[string]any{})
	k.DeliverEvents()
	if n := k.moduleCount(`SELECT COUNT(*) FROM received_events WHERE action = 'file.trashed' AND record_id = $1`, fid); n != 1 {
		t.Fatalf("file.trashed not received: %d", n)
	}
	if got := str(k.getSet(coretest.Attorney, w.Matter, str(set["id"]))["status"]); got != "source_trashed" {
		t.Fatalf("set status after trash: %s", got)
	}
}
