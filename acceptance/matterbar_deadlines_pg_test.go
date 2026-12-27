package acceptance

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// setModuleSettings changes some of the module's settings, keeping the rest.
func (k *kit) setModuleSettings(change map[string]string) {
	k.t.Helper()
	var cur []map[string]any
	k.decode(k.Admin.Must(http.StatusOK, "GET", "/api/v1/modules/discovery/settings", nil), &cur)
	settings := map[string]string{}
	for _, row := range cur {
		settings[str(row["key"])] = str(row["value"])
	}
	for key, v := range change {
		settings[key] = v
	}
	k.Admin.Must(http.StatusOK, "PUT", "/api/v1/modules/discovery/settings", settings)
}

// coreDue is a core deadline's due date.
func (k *kit) coreDue(id string) string {
	k.t.Helper()
	var d struct {
		DueOn string `json:"due_on"`
		Title string `json:"title"`
	}
	k.want(k.coreJSON(coretest.Attorney, "/api/v1/deadlines/"+id, &d), http.StatusOK)
	return d.DueOn
}

// fileReceived is the day a file was uploaded in the firm's time zone (the world's firm
// is in America/Chicago).
func (k *kit) fileReceived(fileID string) time.Time {
	k.t.Helper()
	var f struct {
		CreatedAt string `json:"created_at"`
	}
	k.want(k.coreJSON(coretest.Attorney, "/api/v1/files/"+fileID, &f), http.StatusOK)
	at, err := time.Parse(time.RFC3339Nano, f.CreatedAt)
	if err != nil {
		k.t.Fatal(err)
	}
	loc, err := time.LoadLocation("America/Chicago")
	if err != nil {
		k.t.Fatal(err)
	}
	y, m, d := at.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

type deadlinesJSON struct {
	Received      string `json:"received_on"`
	Served        string `json:"served_on"`
	ServiceMethod string `json:"service_method"`
	Basis         string `json:"basis"`
	NeedsPick     bool   `json:"needs_pick"`
	PickedBy      string `json:"basis_picked_by"`
	Options       []struct {
		Basis   string `json:"basis"`
		Date    string `json:"date"`
		FirmDue string `json:"firm_due"`
		Client  string `json:"client_due"`
	} `json:"options"`
	Firm   sideJSON `json:"firm"`
	Client sideJSON `json:"client"`
}

type sideJSON struct {
	Due            string `json:"due_on"`
	Calculated     string `json:"calculated"`
	Overridden     bool   `json:"overridden"`
	OverrideBy     string `json:"override_by"`
	OverrideAt     string `json:"override_at"`
	OverrideReason string `json:"override_reason"`
	Deadline       string `json:"deadline_id"`
}

func (k *kit) deadlines(who, matter, setID string) deadlinesJSON {
	k.t.Helper()
	var d deadlinesJSON
	k.decode(k.want(k.do(who, "GET", "/api/sets/"+setID+"/deadlines", matter, nil), http.StatusOK), &d)
	return d
}

func iso(t time.Time) string { return t.Format(time.DateOnly) }

// MOD-DSC-21 The firm and client deadlines follow the response, mail and lead day
// settings, an override keeps the calculated date, and a certificate of service date
// that differs from the received date asks staff to pick.
func TestMODDSC21Deadlines(t *testing.T) {
	k := installed(t)
	w := k.world()
	k.setModuleSettings(map[string]string{"response_days": "20", "mail_service_days": "4", "client_lead_days": "7"})

	// The fixture's certificate says October 1, 2026; served here by U.S. Mail.
	md := strings.Replace(k.fixture("served-1-rogs-only.md"), "by electronic mail upon", "by U.S. Mail, first class postage prepaid, upon", 1)
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "mailed-rogs.pdf", md)
	set := k.startSet(coretest.Staff, w.Matter, fid, "requests_received")
	id := str(set["id"])
	received := k.fileReceived(fid)
	served := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

	// The new table is installed and the set has its row.
	if n := k.modQuery(`SELECT COUNT(*) FROM set_deadlines WHERE set_id = $1 AND client_deadline_id IS NOT NULL`, id); n != 1 {
		t.Fatalf("%d set_deadlines rows", n)
	}
	d := k.deadlines(coretest.Staff, w.Matter, id)
	if d.Received != iso(received) || d.Served != "2026-10-01" || d.ServiceMethod != "mail" {
		t.Fatalf("dates: %+v", d)
	}
	// The dates differ: the set asks staff to pick, and shows the deadline each gives
	// (20 response days plus 4 for mail; the client 7 days before).
	if !d.NeedsPick || d.Basis != "served" || len(d.Options) != 2 {
		t.Fatalf("no pick asked: %+v", d)
	}
	byBasis := map[string]int{}
	for i, o := range d.Options {
		byBasis[o.Basis] = i
	}
	sOpt, rOpt := d.Options[byBasis["served"]], d.Options[byBasis["received"]]
	if sOpt.FirmDue != iso(served.AddDate(0, 0, 24)) || sOpt.Client != iso(served.AddDate(0, 0, 17)) ||
		rOpt.FirmDue != iso(received.AddDate(0, 0, 24)) || rOpt.Client != iso(received.AddDate(0, 0, 17)) {
		t.Fatalf("options: %+v", d.Options)
	}
	// Until the pick, the certificate's date counts, on the set and both core deadlines.
	if d.Firm.Due != "2026-10-25" || d.Client.Due != "2026-10-18" || k.coreDue(d.Firm.Deadline) != "2026-10-25" || k.coreDue(d.Client.Deadline) != "2026-10-18" {
		t.Fatalf("deadlines before the pick: %+v %+v", d.Firm, d.Client)
	}
	if got := str(k.getSet(coretest.Staff, w.Matter, id)["response_deadline"]); got != "2026-10-25" {
		t.Fatalf("set response deadline %s", got)
	}
	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+id+"/deadlines", w.Matter, nil), http.StatusOK).Body
	if !strings.Contains(page, "Pick the date the deadlines count from") || !strings.Contains(page, "Oct 25, 2026") || !strings.Contains(page, `name="basis" value="received"`) {
		t.Fatal("the deadlines page doesn't ask for the pick with each deadline")
	}
	bar := k.want(k.do(coretest.Staff, "GET", "/matter/bar?matter_id="+w.Matter, w.Matter, nil), http.StatusOK).Body
	if !strings.Contains(bar, "Pick the service date") {
		t.Fatal("the info bar doesn't flag the pick")
	}

	// Staff pick the received date (by the page's form).
	r := k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/basis", w.Matter, url.Values{"basis": {"received"}, "_return": {"/sets/" + id + "/deadlines"}})
	if r.Code != http.StatusSeeOther {
		t.Fatalf("pick: %d %s", r.Code, r.Body)
	}
	d = k.deadlines(coretest.Staff, w.Matter, id)
	firmCalc, clientCalc := iso(received.AddDate(0, 0, 24)), iso(received.AddDate(0, 0, 17))
	if d.NeedsPick || d.Basis != "received" || d.PickedBy != k.Staff.ID || d.Firm.Due != firmCalc || d.Client.Due != clientCalc ||
		k.coreDue(d.Firm.Deadline) != firmCalc || k.coreDue(d.Client.Deadline) != clientCalc {
		t.Fatalf("after the pick: %+v", d)
	}
	// Reprocessing keeps the pick.
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/process", w.Matter, nil), http.StatusOK)
	if d = k.deadlines(coretest.Staff, w.Matter, id); d.NeedsPick || d.Basis != "received" {
		t.Fatalf("reprocessing undid the pick: %+v", d)
	}

	// Staff override the firm deadline: who and when are kept, the calculated date stays
	// beside it, the core deadline moves, and the client's follows the new date.
	override := iso(received.AddDate(0, 0, 40))
	r = k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter, map[string]any{"which": "firm", "due_on": override}), http.StatusOK)
	k.decode(r, &d)
	if d.Firm.Due != override || d.Firm.Calculated != firmCalc || !d.Firm.Overridden || d.Firm.OverrideBy != k.Staff.ID || d.Firm.OverrideAt == "" {
		t.Fatalf("firm override: %+v", d.Firm)
	}
	if k.coreDue(d.Firm.Deadline) != override || d.Client.Due != iso(received.AddDate(0, 0, 33)) || k.coreDue(d.Client.Deadline) != iso(received.AddDate(0, 0, 33)) {
		t.Fatalf("core deadlines after the firm override: %+v", d)
	}
	if got := str(k.getSet(coretest.Staff, w.Matter, id)["response_deadline"]); got != override {
		t.Fatalf("set response deadline %s", got)
	}
	// The client's date can be changed by itself.
	clientOverride := iso(received.AddDate(0, 0, 10))
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter, map[string]any{"which": "client", "due_on": clientOverride}), http.StatusOK), &d)
	if d.Client.Due != clientOverride || d.Client.Calculated != iso(received.AddDate(0, 0, 33)) || d.Client.OverrideBy != k.Attorney.ID || k.coreDue(d.Client.Deadline) != clientOverride {
		t.Fatalf("client override: %+v", d.Client)
	}
	// Clearing the firm override puts the calculated date back.
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter, map[string]any{"which": "firm", "due_on": ""}), http.StatusOK), &d)
	if d.Firm.Due != firmCalc || d.Firm.Overridden || k.coreDue(d.Firm.Deadline) != firmCalc {
		t.Fatalf("cleared firm override: %+v", d.Firm)
	}
	// Changing a rule affects the next calculation, while reads show both saved dates.
	k.setModuleSettings(map[string]string{"response_days": "28", "client_lead_days": "9"})
	saved := k.deadlines(coretest.Staff, w.Matter, id)
	if saved.Firm.Due != d.Firm.Due || saved.Firm.Calculated != d.Firm.Calculated ||
		saved.Client.Due != d.Client.Due || saved.Client.Calculated != d.Client.Calculated {
		t.Fatalf("settings change altered saved deadline display: %+v", saved)
	}
	setPage := k.want(k.do(coretest.Staff, "GET", "/sets/"+id, w.Matter, nil), http.StatusOK).Body
	if !strings.Contains(setPage, "/sets/"+id+"/deadlines?") {
		t.Fatal("the set page lost its deadlines link after choosing the service date")
	}

	// Bad input is refused.
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter, map[string]any{"which": "firm", "due_on": "next week"}), http.StatusUnprocessableEntity)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter, map[string]any{"which": "judge", "due_on": firmCalc}), http.StatusUnprocessableEntity)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/basis", w.Matter, map[string]any{"basis": "yesterday"}), http.StatusUnprocessableEntity)

	// A set created before this slice has a firm date and no client deadline row.
	if _, err := k.ModuleDB("discovery").Exec("DELETE FROM set_deadlines WHERE set_id = $1", id); err != nil {
		t.Fatal(err)
	}
	oldClientID := d.Client.Deadline
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "client", "due_on": clientOverride}), http.StatusOK), &d)
	if d.Client.Deadline == "" || d.Client.Deadline == oldClientID || k.coreDue(d.Client.Deadline) != clientOverride {
		t.Fatalf("upgraded set did not get a client calendar deadline: %+v", d.Client)
	}
	newClientID := d.Client.Deadline
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "client", "due_on": ""}), http.StatusOK), &d)
	if d.Client.Deadline != newClientID || k.coreDue(newClientID) != d.Client.Due {
		t.Fatalf("upgraded set did not keep one calendar deadline: %+v", d.Client)
	}
}

// A served document with no certificate of service counts from the day it was received,
// asks for no pick, and electronic service adds no mail days.
func TestMatterbarDeadlinesWithoutCertificate(t *testing.T) {
	k := installed(t)
	w := k.world()
	md := k.fixture("served-1-rogs-only.md")
	if i := strings.Index(md, "CERTIFICATE OF SERVICE"); i > 0 {
		md = md[:i]
	}
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "no-cert.pdf", md)
	id := str(k.startSet(coretest.Staff, w.Matter, fid, "requests_received")["id"])
	received := k.fileReceived(fid)
	d := k.deadlines(coretest.Staff, w.Matter, id)
	if d.NeedsPick || d.Basis != "received" || d.Served != "" || d.Firm.Due != iso(received.AddDate(0, 0, 30)) || d.Client.Due != iso(received.AddDate(0, 0, 25)) {
		t.Fatalf("no certificate: %+v", d)
	}
	if k.coreDue(d.Firm.Deadline) != d.Firm.Due || k.coreDue(d.Client.Deadline) != d.Client.Due {
		t.Fatal("core deadlines don't match")
	}
	// The client's deadline is a second core deadline on the matter, labeled for the client.
	var cl struct {
		Title    string `json:"title"`
		MatterID string `json:"matter_id"`
	}
	k.coreJSON(coretest.Attorney, "/api/v1/deadlines/"+d.Client.Deadline, &cl)
	if !strings.HasPrefix(cl.Title, "Client answers due") || cl.MatterID != w.Matter {
		t.Fatalf("client deadline: %+v", cl)
	}
	// Before the deadline migration, a set without a certificate could have a
	// firm deadline, but neither a basis date nor a client deadline row.
	if _, err := k.ModuleDB("discovery").Exec(`DELETE FROM set_deadlines WHERE set_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	firmDue := d.Firm.Due
	clientOverride := iso(received.AddDate(0, 0, 21))
	db := k.ModuleDB("discovery")
	before := k.matterDeadlineCount(w.Matter)
	if _, err := db.Exec(`ALTER TABLE set_deadlines ADD CONSTRAINT test_refuse_client_deadline CHECK (client_deadline_id IS NULL) NOT VALID`); err != nil {
		t.Fatal(err)
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "client", "due_on": clientOverride}), http.StatusBadGateway)
	if _, err := db.Exec(`ALTER TABLE set_deadlines DROP CONSTRAINT test_refuse_client_deadline`); err != nil {
		t.Fatal(err)
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "client", "due_on": clientOverride}), http.StatusOK)
	if added := k.matterDeadlineCount(w.Matter) - before; added != 1 {
		t.Fatalf("legacy override retry created %d client deadlines, want 1", added)
	}
	d = k.deadlines(coretest.Staff, w.Matter, id)
	if d.Firm.Due != firmDue || d.Firm.Calculated != "" || k.coreDue(d.Firm.Deadline) != firmDue ||
		d.Client.Due != clientOverride || d.Client.Deadline == "" || k.coreDue(d.Client.Deadline) != clientOverride {
		t.Fatalf("client override without a basis date: %+v", d)
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "client", "due_on": ""}), http.StatusOK)
	d = k.deadlines(coretest.Staff, w.Matter, id)
	if d.Client.Due != iso(received.AddDate(0, 0, 25)) || k.coreDue(d.Client.Deadline) != d.Client.Due {
		t.Fatalf("cleared client override without a basis date: %+v", d)
	}
	firmOverride := iso(received.AddDate(0, 0, 40))
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "firm", "due_on": firmOverride}), http.StatusOK)
	d = k.deadlines(coretest.Staff, w.Matter, id)
	if d.Firm.Due != firmOverride || k.coreDue(d.Firm.Deadline) != firmOverride {
		t.Fatalf("firm override without a basis date: %+v", d)
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "firm", "due_on": ""}), http.StatusOK)
	d = k.deadlines(coretest.Staff, w.Matter, id)
	if d.Firm.Due != firmDue || d.Firm.Overridden || k.coreDue(d.Firm.Deadline) != firmDue ||
		d.Client.Due != iso(received.AddDate(0, 0, 25)) || k.coreDue(d.Client.Deadline) != d.Client.Due {
		t.Fatalf("cleared firm override did not restore the legacy date: %+v", d)
	}
	if _, err := db.Exec(`DELETE FROM set_deadlines WHERE set_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE sets SET response_deadline = NULL WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	rejected := k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "client", "due_on": clientOverride}), http.StatusUnprocessableEntity)
	if !strings.Contains(rejected.Body, "set a firm response deadline") ||
		k.modQuery(`SELECT COUNT(*) FROM set_deadlines WHERE set_id = $1`, id) != 0 {
		t.Fatalf("dateless set should refuse the override before writing: %s", rejected.Body)
	}
	// Answers received have no deadlines to change.
	afid, _ := k.publishMD(coretest.Attorney, w.Matter, "answers.pdf", k.fixture("answers-1.md"))
	ans := str(k.startSet(coretest.Staff, w.Matter, afid, "answers_received")["id"])
	k.want(k.do(coretest.Staff, "GET", "/api/sets/"+ans+"/deadlines", w.Matter, nil), http.StatusUnprocessableEntity)
}
