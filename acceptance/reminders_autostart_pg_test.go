package acceptance

import (
	"net/http"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// fileAsDiscovery files a document as discovery the way Doc Tender's category does, and
// hands the core's events to the module.
func (k *kit) fileAsDiscovery(fileID string) {
	k.t.Helper()
	k.As(coretest.Attorney).Must(http.StatusOK, "PATCH", "/api/v1/files/"+fileID, map[string]any{"category_id": k.discoveryCategory()})
	k.DeliverEvents()
}

// setsFromFile counts the sets of requests a file started.
func (k *kit) setsFromFile(fileID string) int {
	k.t.Helper()
	return k.modQuery(`SELECT COUNT(*) FROM sets WHERE source_file_id = $1 AND direction = 'requests_received'`, fileID)
}

// autoSetFor is the set a file started automatically.
func (k *kit) autoSetFor(fileID string) string {
	k.t.Helper()
	var id string
	if err := k.ModuleDB("discovery").QueryRow(`SELECT set_id FROM file_auto_starts WHERE file_id = $1`, fileID).Scan(&id); err != nil {
		k.t.Fatalf("no set started from %s: %v", fileID, err)
	}
	return id
}

// MOD-DSC-33 A file tagged discovery starts one set, never two: the set waits for its type
// check, the notify list hears, a repeated event starts nothing, a file started by hand
// starts nothing more, and a deleted set never comes back.
func TestMODDSC33TaggedFileStartsOneSet(t *testing.T) {
	k := installed(t)
	w := k.world()
	served, _ := k.publishMD(coretest.Attorney, w.Matter, "served-rogs.pdf", k.fixture("served-1-rogs-only.md"))
	k.DeliverEvents()
	if n := k.setsFromFile(served); n != 0 {
		t.Fatalf("an untagged file started %d sets", n)
	}

	// Doc Tender files it as discovery: one set starts, parsed and waiting for review.
	k.fileAsDiscovery(served)
	if n := k.setsFromFile(served); n != 1 {
		t.Fatalf("the tagged file started %d sets", n)
	}
	setID := k.autoSetFor(served)
	var a map[string]any
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID+"/auto-start", w.Matter, nil), http.StatusOK), &a)
	if a["auto_started"] != true || a["waiting_for_review"] != true || a["type_checked"] == true || a["can_delete"] != true {
		t.Fatalf("auto start: %v", a)
	}
	set := k.getSet(coretest.Staff, w.Matter, setID)
	if qs, _ := set["questions"].([]any); len(qs) == 0 {
		t.Fatalf("the parse found no requests: %v", set)
	}
	if str(set["set_type"]) != "interrogatories" {
		t.Errorf("type from the parse: %v", set["set_type"])
	}
	// The set has slice A's two core deadlines.
	var dl deadlinesJSON
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID+"/deadlines", w.Matter, nil), http.StatusOK), &dl)
	if dl.Firm.Deadline == "" || dl.Client.Deadline == "" || dl.Firm.Due == "" || dl.Client.Due == "" {
		t.Fatalf("deadlines on a set started from a tagged file: %+v", dl)
	}
	// The notify list (here the matter team) hears that a set needs its type checked.
	var notes struct {
		Data []map[string]any `json:"data"`
	}
	k.decode(k.want(k.As(coretest.Attorney).Do("GET", "/api/v1/notifications", nil), http.StatusOK), &notes)
	heard := false
	for _, n := range notes.Data {
		if str(n["kind"]) == "discovery.set_auto_started" && strings.Contains(str(n["link"]), setID) {
			heard = true
		}
	}
	if !heard {
		t.Errorf("no set_auto_started notice: %v", notes.Data)
	}
	// The set page says so, with the type check and the delete button.
	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID, w.Matter, nil), http.StatusOK).Body
	for _, want := range []string{"Parsed, waiting for review", "Confirm the type", "Delete this set", `name="type" value="interrogatories" checked`} {
		if !strings.Contains(page, want) {
			t.Errorf("the set page lacks %q", want)
		}
	}

	// The same file's events again (Doc Tender filing it again, a share change): still one.
	k.fileAsDiscovery(served)
	k.As(coretest.Attorney).Must(http.StatusOK, "PATCH", "/api/v1/files/"+served, map[string]any{"shared_with_client": true})
	k.DeliverEvents()
	if n := k.setsFromFile(served); n != 1 {
		t.Fatalf("repeated events started %d sets", n)
	}
	// A person starting it by hand gets the set it already started.
	again := k.do(coretest.Staff, "POST", "/api/sets", w.Matter, map[string]any{"matter_id": w.Matter, "file_id": served, "type": "interrogatories"})
	if again.Code != http.StatusConflict || str(again.JSON["existing_set_id"]) != setID {
		t.Fatalf("a hand start after the automatic one: %d %s", again.Code, again.Body)
	}

	// Staff confirm another type: the type changes and the set stops waiting.
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/type-check", w.Matter, map[string]any{"type": "requests_for_production"}), http.StatusOK), &a)
	if a["waiting_for_review"] != false || a["type_checked"] != true || str(a["type"]) != "requests_for_production" || str(a["type_checked_by"]) != k.Staff.ID {
		t.Fatalf("type check: %v", a)
	}
	if page := k.do(coretest.Staff, "GET", "/sets/"+setID, w.Matter, nil).Body; strings.Contains(page, "Parsed, waiting for review") {
		t.Error("the set still waits for review after the type check")
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/type-check", w.Matter, map[string]any{"type": "answers_received"}), http.StatusUnprocessableEntity)

	// A file started by hand first: filing it as discovery starts nothing more.
	byHand, _ := k.publishMD(coretest.Attorney, w.Matter, "by-hand.pdf", k.fixture("served-1-rogs-only.md"))
	manual := k.startSet(coretest.Staff, w.Matter, byHand, "requests_received")
	k.fileAsDiscovery(byHand)
	if n := k.setsFromFile(byHand); n != 1 {
		t.Fatalf("a file started by hand has %d sets after it was filed as discovery", n)
	}
	if n := k.modQuery(`SELECT COUNT(*) FROM file_auto_starts WHERE file_id = $1`, byHand); n != 0 {
		t.Fatal("a hand-started set was recorded as started automatically")
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+str(manual["id"])+"/type-check", w.Matter, nil), http.StatusConflict)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+str(manual["id"])+"/auto-start/delete", w.Matter, nil), http.StatusConflict)

	// Staff delete a set started from a document that isn't for the client: the set and
	// its deadlines go, and the document never starts a set automatically again.
	letter, _ := k.publishMD(coretest.Attorney, w.Matter, "letter.pdf", k.fixture("served-1-rogs-only.md"))
	k.fileAsDiscovery(letter)
	gone := k.autoSetFor(letter)
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+gone+"/deadlines", w.Matter, nil), http.StatusOK), &dl)
	del := k.want(k.do(coretest.Staff, "POST", "/api/sets/"+gone+"/auto-start/delete", w.Matter, nil), http.StatusOK)
	if n, _ := del.JSON["deadlines_waiting"].(float64); n != 0 || strings.Contains(str(del.JSON["message"]), "tries again") {
		t.Fatalf("the delete left waivers waiting: %s", del.Body)
	}
	if n := k.modQuery(`SELECT COUNT(*) FROM deadline_waivers`); n != 0 {
		t.Fatalf("%d deadline waivers left after the core took them", n)
	}
	k.want(k.do(coretest.Staff, "GET", "/api/sets/"+gone, w.Matter, nil), http.StatusNotFound)
	for _, id := range []string{dl.Firm.Deadline, dl.Client.Deadline} {
		var d map[string]any
		k.decode(k.want(k.coreJSON(coretest.Attorney, "/api/v1/deadlines/"+id, nil), http.StatusOK), &d)
		if str(d["status"]) != "waived" {
			t.Errorf("deadline %s after the delete: %v", id, d["status"])
		}
	}
	k.fileAsDiscovery(letter)
	if n := k.setsFromFile(letter); n != 0 {
		t.Fatalf("a deleted set came back: %d", n)
	}

	// A set that went to the client can't be deleted here.
	k.shareWithClient(w.Matter, setID)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/auto-start/delete", w.Matter, nil), http.StatusConflict)

	// With auto_parse_on_tag off, a tagged file starts nothing.
	k.setModuleSettings(map[string]string{"auto_parse_on_tag": "false"})
	quiet, _ := k.publishMD(coretest.Attorney, w.Matter, "quiet.pdf", k.fixture("served-1-rogs-only.md"))
	k.fileAsDiscovery(quiet)
	if n := k.setsFromFile(quiet); n != 0 {
		t.Fatalf("with automatic starts off a tagged file started %d sets", n)
	}
}

// A deadline waiver the core didn't take when staff deleted the set stays recorded, and
// the hourly check marks the deadline waived as the module; a deadline the core no longer
// has is let go.
func TestMODDSC33DeadlineWaiverRetried(t *testing.T) {
	k := installed(t)
	w := k.world()
	var d map[string]any
	k.decode(k.want(k.As(coretest.Attorney).Do("POST", "/api/v1/deadlines", map[string]any{
		"matter_id": w.Matter, "title": "Client answers due: Sample v. Placeholder", "due_on": "2026-12-30", "responsible_user_id": k.Attorney.ID}), http.StatusCreated), &d)
	open := str(d["id"])
	for _, id := range []string{open, "deadline-the-core-never-had"} {
		if _, err := k.ModuleDB("discovery").Exec(`INSERT INTO deadline_waivers (deadline_id, set_id, matter_id, requested_by, requested_at, tries, last_error)
VALUES ($1, 'set-deleted-earlier', $2, $3, now(), 1, 'synthetic outage')`, id, w.Matter, k.Staff.ID); err != nil {
			t.Fatal(err)
		}
	}
	var run struct {
		Ran            bool `json:"ran"`
		WaiversWaiting int  `json:"waivers_waiting"`
	}
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/reminders/run", w.Matter, nil), http.StatusOK), &run)
	if !run.Ran || run.WaiversWaiting != 0 {
		t.Fatalf("the hourly check: %+v", run)
	}
	k.decode(k.want(k.coreJSON(coretest.Attorney, "/api/v1/deadlines/"+open, nil), http.StatusOK), &d)
	if str(d["status"]) != "waived" {
		t.Fatalf("the deadline after the hourly check: %v", d["status"])
	}
	if n := k.modQuery(`SELECT COUNT(*) FROM deadline_waivers`); n != 0 {
		t.Fatalf("%d deadline waivers left", n)
	}
}
