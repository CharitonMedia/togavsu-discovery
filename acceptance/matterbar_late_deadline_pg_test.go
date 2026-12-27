package acceptance

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// C02: a client deadline past the firm deadline is a late override. The deadlines page
// shows both dates before saving, and the handler permits the late change only with a
// deliberate acknowledgement and a recorded reason. The calculated date and the policy
// stay: before and equal dates save as they always did, a correction or a cancel needs
// no acknowledgement, and the reset puts the calculated date back.
func TestLateClientDeadlineNeedsAcknowledgement(t *testing.T) {
	k := installed(t)
	w := k.world()
	// The firm settings from world() apply, but the set lives on the Open matter,
	// whose client party is coretest's client user: only there can the client view
	// the set after it is shared.
	w.Matter = k.Open
	// The fixture's certificate says October 1, 2026; the received date is the upload
	// day in the firm's time zone (America/Chicago). Staff count from the received
	// date, so the firm deadline is a known date: received plus 30 response days.
	md := k.fixture("served-1-rogs-only.md")
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "late-rogs.pdf", md)
	id := str(k.startSet(coretest.Staff, w.Matter, fid, "requests_received")["id"])
	received := k.fileReceived(fid)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/basis", w.Matter, url.Values{"basis": {"received"}}), http.StatusOK)
	d := k.deadlines(coretest.Staff, w.Matter, id)
	if d.Received != iso(received) {
		t.Fatalf("received %s, want the upload day in the firm's zone %s", d.Received, iso(received))
	}
	firm := iso(received.AddDate(0, 0, 30))
	calc := iso(received.AddDate(0, 0, 25))
	if d.Basis != "received" || d.Firm.Due != firm || d.Client.Due != calc {
		t.Fatalf("deadlines: %+v", d)
	}

	// Before saving, the page shows both dates and the late-override fields.
	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+id+"/deadlines", w.Matter, nil), http.StatusOK).Body
	for _, want := range []string{
		"Before you save: firm deadline " + longText(received.AddDate(0, 0, 30)) + "; client deadline " + longText(received.AddDate(0, 0, 25)) + ".",
		`data-late-when="after" data-late-threshold="` + firm + `"`,
		`name="acknowledge"`, `name="reason"`,
		"A client deadline past the firm deadline is a late override.",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the deadlines page lacks %q", want)
		}
	}

	// A client date before or equal to the firm deadline saves with no acknowledgement.
	early := iso(received.AddDate(0, 0, 29))
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "client", "due_on": early}), http.StatusOK), &d)
	if d.Client.Due != early || !d.Client.Overridden || d.Client.OverrideReason != "" {
		t.Fatalf("early client override: %+v", d.Client)
	}
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "client", "due_on": firm}), http.StatusOK), &d)
	if d.Client.Due != firm || d.Client.OverrideReason != "" {
		t.Fatalf("client equal to the firm deadline: %+v", d.Client)
	}

	// A client date past the firm deadline is late: refused without the acknowledgement
	// and without the reason, and nothing changes on the set or in the table.
	late := iso(received.AddDate(0, 0, 32))
	reason := "The client travels and asked for the extra days"
	refused := k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "client", "due_on": late}), http.StatusUnprocessableEntity)
	if !strings.Contains(refused.Body, "past the firm deadline") || !strings.Contains(refused.Body, "late override") || !strings.Contains(refused.Body, firm) {
		t.Fatalf("late refusal: %s", refused.Body)
	}
	if n := k.modQuery(`SELECT COUNT(*) FROM set_deadlines WHERE set_id = $1 AND client_override = $2::date`, id, firm); n != 1 {
		t.Fatalf("the refused override changed the stored date: %d", n)
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "client", "due_on": late, "acknowledge": true}), http.StatusUnprocessableEntity)
	// With the acknowledgement and the reason, the late override is permitted.
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "client", "due_on": late, "acknowledge": true, "reason": reason}), http.StatusOK), &d)
	if d.Client.Due != late || d.Client.OverrideReason != reason || d.Client.OverrideBy != k.Staff.ID || d.Client.OverrideAt == "" {
		t.Fatalf("late client override: %+v", d.Client)
	}
	if d.Client.Calculated != calc || k.coreDue(d.Client.Deadline) != late {
		t.Fatalf("late override lost the calculated date or the core deadline: %+v", d.Client)
	}

	// Reload: the firm and the client view both keep the history, and the page shows
	// the reason beside who changed the date and when. The firm form now carries the
	// client deadline as its late threshold.
	d = k.deadlines(coretest.Staff, w.Matter, id)
	if d.Client.Due != late || d.Client.OverrideReason != reason {
		t.Fatalf("reload: %+v", d.Client)
	}
	page = k.want(k.do(coretest.Staff, "GET", "/sets/"+id+"/deadlines", w.Matter, nil), http.StatusOK).Body
	if !strings.Contains(page, "Reason: "+reason+".") || !strings.Contains(page, "Changed by "+k.Staff.Name) {
		t.Fatalf("the page lost the override history: %s", page)
	}
	if !strings.Contains(page, `data-late-when="before" data-late-threshold="`+late+`"`) {
		t.Fatal("the firm form no longer guards the client deadline")
	}

	// The client view keeps the late date: the client sees the date the firm agreed
	// to, with the firm deadline unchanged beside it.
	k.shareWithClient(w.Matter, id)
	var clientView struct {
		ResponseDeadline string `json:"response_deadline"`
		ClientDue        string `json:"client_due_date"`
	}
	k.decode(k.want(k.do(coretest.ClientRole, "GET", "/api/sets/"+id+"/client", w.Matter, nil), http.StatusOK), &clientView)
	if clientView.ClientDue != late || clientView.ResponseDeadline != firm {
		t.Fatalf("the client view lost the late date: %+v", clientView)
	}

	// A correction to a date that is not late needs no acknowledgement, and the old
	// reason does not stand on it.
	corrected := iso(received.AddDate(0, 0, 20))
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "client", "due_on": corrected}), http.StatusOK)
	d = k.deadlines(coretest.Staff, w.Matter, id)
	if d.Client.Due != corrected || d.Client.OverrideReason != "" {
		t.Fatalf("correction: %+v", d.Client)
	}

	// A cancel (the reset to the calculated date) needs no acknowledgement either, by
	// the page's form or the API, and restores the calculated date and core deadline.
	r := k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		url.Values{"which": {"client"}, "due_on": {""}, "_return": {"/sets/" + id + "/deadlines"}})
	if r.Code != http.StatusSeeOther {
		t.Fatalf("cancel by form: %d %s", r.Code, r.Body)
	}
	d = k.deadlines(coretest.Staff, w.Matter, id)
	if d.Client.Due != calc || d.Client.Overridden || d.Client.OverrideReason != "" || k.coreDue(d.Client.Deadline) != calc {
		t.Fatalf("cancelled client override: %+v", d.Client)
	}
	// The client view restores the calculated date with the reset.
	k.decode(k.want(k.do(coretest.ClientRole, "GET", "/api/sets/"+id+"/client", w.Matter, nil), http.StatusOK), &clientView)
	if clientView.ClientDue != calc {
		t.Fatalf("the client view kept the cancelled date: %+v", clientView)
	}

	// The same rule by form: a late date without the acknowledgement comes back as the
	// refusal page; with it, the form posts and redirects.
	form := url.Values{"which": {"client"}, "due_on": {late}, "_return": {"/sets/" + id + "/deadlines"}}
	refused = k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter, form), http.StatusUnprocessableEntity)
	if !strings.Contains(refused.Body, "late override") {
		t.Fatalf("the form refusal lacks the reason: %s", refused.Body)
	}
	form.Set("acknowledge", "on")
	form.Set("reason", "Filed by the form with the reason.")
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter, form), http.StatusSeeOther)
	d = k.deadlines(coretest.Staff, w.Matter, id)
	if d.Client.Due != late || d.Client.OverrideReason != "Filed by the form with the reason." {
		t.Fatalf("form late override: %+v", d.Client)
	}
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		url.Values{"which": {"client"}, "due_on": {""}, "_return": {"/sets/" + id + "/deadlines"}}), http.StatusSeeOther)
}

// C02 on the firm side: a firm deadline before a client deadline the set already
// carries is late too, and the firm moving its own deadline past the calculated date
// stays the firm's call with no acknowledgement.
func TestLateFirmDeadlineBeforeClient(t *testing.T) {
	k := installed(t)
	w := k.world()
	md := k.fixture("served-1-rogs-only.md")
	fid, _ := k.publishMD(coretest.Attorney, w.Matter, "firm-late-rogs.pdf", md)
	id := str(k.startSet(coretest.Staff, w.Matter, fid, "requests_received")["id"])
	received := k.fileReceived(fid)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/basis", w.Matter, url.Values{"basis": {"received"}}), http.StatusOK)
	d := k.deadlines(coretest.Staff, w.Matter, id)
	firm := iso(received.AddDate(0, 0, 30))
	if d.Firm.Due != firm {
		t.Fatalf("deadlines: %+v", d)
	}
	// The client's date moves to two days before the firm deadline: not late.
	client := iso(received.AddDate(0, 0, 28))
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "client", "due_on": client}), http.StatusOK)
	// A firm deadline before the client deadline the set carries is late: the
	// acknowledgement and the reason are required, and with them the change is
	// permitted.
	pastCalc := iso(received.AddDate(0, 0, 10))
	refused := k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "firm", "due_on": pastCalc}), http.StatusUnprocessableEntity)
	if !strings.Contains(refused.Body, "before the client deadline") || !strings.Contains(refused.Body, "late override") {
		t.Fatalf("firm late refusal: %s", refused.Body)
	}
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "firm", "due_on": pastCalc, "acknowledge": true, "reason": "Court closed the week."}), http.StatusOK), &d)
	if d.Firm.Due != pastCalc || d.Firm.OverrideReason != "Court closed the week." {
		t.Fatalf("firm override: %+v", d.Firm)
	}
	if d.Client.Due != client || k.coreDue(d.Client.Deadline) != client {
		t.Fatalf("the client deadline moved with the firm's: %+v", d)
	}
	// A firm date at or after the client deadline is not late.
	afterClient := iso(received.AddDate(0, 0, 29))
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "firm", "due_on": afterClient}), http.StatusOK)
	// The cancel restores the calculated firm date and keeps the client's override.
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+id+"/deadlines/override", w.Matter,
		map[string]any{"which": "firm", "due_on": ""}), http.StatusOK)
	d = k.deadlines(coretest.Staff, w.Matter, id)
	if d.Firm.Due != firm || d.Firm.Overridden || d.Client.Due != client {
		t.Fatalf("cleared firm override: %+v", d)
	}
}

// longText is the page's long date, the same format the deadlines page prints.
func longText(when time.Time) string { return when.Format("Jan 2, 2006") }
