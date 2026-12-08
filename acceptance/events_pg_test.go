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
	k.As(coretest.Attorney).Must(http.StatusOK, "POST", "/api/v1/files/"+fid+"/trash", map[string]any{})
	k.DeliverEvents()
	if n := k.moduleCount(`SELECT COUNT(*) FROM received_events WHERE action = 'file.trashed' AND record_id = $1`, fid); n != 1 {
		t.Fatalf("file.trashed not received: %d", n)
	}
	if got := str(k.getSet(coretest.Attorney, w.Matter, str(set["id"]))["status"]); got != "source_trashed" {
		t.Fatalf("set status after trash: %s", got)
	}
}
