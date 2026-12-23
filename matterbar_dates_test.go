package discovery

import (
	"testing"
	"time"
)

func day(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

var testRules = deadlineRules{ResponseDays: 30, MailDays: 3, LeadDays: 5}

// The firm deadline is the basis plus the response days (plus the mail days for mail
// service); the client's is the firm deadline less the lead days.
func TestCalcDeadlines(t *testing.T) {
	cases := map[string]struct {
		in                 deadlineInput
		r                  deadlineRules
		basis, firm, fcalc string
		client, ccalc      string
	}{
		"received only": {in: deadlineInput{Received: day("2026-12-01"), Basis: basisReceived}, r: testRules,
			basis: basisReceived, firm: "2026-12-31", fcalc: "2026-12-31", client: "2026-12-26", ccalc: "2026-12-26"},
		"served by mail adds mail days": {in: deadlineInput{Received: day("2026-12-04"), Served: day("2026-12-01"), Method: methodMail, Basis: basisServed}, r: testRules,
			basis: basisServed, firm: "2027-01-03", fcalc: "2027-01-03", client: "2026-12-29", ccalc: "2026-12-29"},
		"electronic service adds nothing": {in: deadlineInput{Served: day("2026-10-01"), Method: methodElectronic, Basis: basisServed}, r: testRules,
			basis: basisServed, firm: "2026-10-31", fcalc: "2026-10-31", client: "2026-10-26", ccalc: "2026-10-26"},
		"settings change the counts": {in: deadlineInput{Received: day("2026-12-01"), Method: methodMail}, r: deadlineRules{ResponseDays: 20, MailDays: 5, LeadDays: 7},
			basis: basisReceived, firm: "2026-12-26", fcalc: "2026-12-26", client: "2026-12-19", ccalc: "2026-12-19"},
		"served basis with no served date falls back": {in: deadlineInput{Received: day("2026-12-01"), Basis: basisServed}, r: testRules,
			basis: basisReceived, firm: "2026-12-31", fcalc: "2026-12-31", client: "2026-12-26", ccalc: "2026-12-26"},
		"firm override keeps the calculated date and moves the client's": {in: deadlineInput{Received: day("2026-12-01"), FirmOverride: day("2027-01-15")}, r: testRules,
			basis: basisReceived, firm: "2027-01-15", fcalc: "2026-12-31", client: "2027-01-10", ccalc: "2027-01-10"},
		"client override stands alone": {in: deadlineInput{Received: day("2026-12-01"), ClientOverride: day("2026-12-20")}, r: testRules,
			basis: basisReceived, firm: "2026-12-31", fcalc: "2026-12-31", client: "2026-12-20", ccalc: "2026-12-26"},
		"no dates, only an override": {in: deadlineInput{FirmOverride: day("2027-02-01")}, r: testRules,
			basis: basisReceived, firm: "2027-02-01", fcalc: "", client: "2027-01-27", ccalc: "2027-01-27"},
		"nothing at all": {in: deadlineInput{}, r: testRules, basis: basisReceived},
		"zero lead days": {in: deadlineInput{Received: day("2026-12-01")}, r: deadlineRules{ResponseDays: 30, LeadDays: 0},
			basis: basisReceived, firm: "2026-12-31", fcalc: "2026-12-31", client: "2026-12-31", ccalc: "2026-12-31"},
	}
	for name, c := range cases {
		got := calcDeadlines(c.in, c.r)
		if got.Basis != c.basis || dateText(got.Firm) != c.firm || dateText(got.FirmCalculated) != c.fcalc ||
			dateText(got.Client) != c.client || dateText(got.ClientCalculated) != c.ccalc {
			t.Errorf("%s: basis %s firm %s (calc %s) client %s (calc %s); want %s %s (%s) %s (%s)", name, got.Basis,
				dateText(got.Firm), dateText(got.FirmCalculated), dateText(got.Client), dateText(got.ClientCalculated),
				c.basis, c.firm, c.fcalc, c.client, c.ccalc)
		}
	}
}

// The received date is the upload day in the firm's time zone, not UTC's.
func TestReceivedOnFirmTimeZone(t *testing.T) {
	chicago, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		at  string
		loc *time.Location
		day string
	}{
		"evening in Chicago is the next day in UTC": {"2026-12-02T03:30:00Z", chicago, "2026-12-01"},
		"morning in Chicago":                        {"2026-12-02T15:00:00Z", chicago, "2026-12-02"},
		"no time zone reads UTC":                    {"2026-12-02T03:30:00Z", nil, "2026-12-02"},
		"fractional seconds":                        {"2026-12-02T05:59:59.123456Z", chicago, "2026-12-01"},
	}
	for name, c := range cases {
		got, ok := receivedOn(c.at, c.loc)
		if !ok || dateText(got) != c.day {
			t.Errorf("%s: %s %v, want %s", name, dateText(got), ok, c.day)
		}
	}
	if _, ok := receivedOn("yesterday", chicago); ok {
		t.Error("a bad time read as a date")
	}
	// An Overdue deadline is past today in the firm's time zone: late on the 19th in
	// Chicago is still the 19th, so a deadline of the 19th is due today, not overdue.
	late := time.Date(2026, 12, 20, 4, 0, 0, 0, time.UTC).In(chicago)
	if d := newDeadline("2026-12-19", late); d.Overdue || !d.DueToday {
		t.Errorf("deadline on the firm's today: %+v", d)
	}
	if d := newDeadline("2026-12-18", late); !d.Overdue {
		t.Errorf("yesterday's deadline isn't overdue: %+v", d)
	}
}

// The served date counts until staff pick when the two dates differ; a pick stands.
func TestChooseBasis(t *testing.T) {
	r, sv := day("2026-12-04"), day("2026-12-01")
	cases := []struct {
		name         string
		received, sv time.Time
		current      string
		picked       bool
		basis        string
		needsPick    bool
	}{
		{"no served date", r, time.Time{}, basisServed, false, basisReceived, false},
		{"no received date", time.Time{}, sv, basisReceived, false, basisServed, false},
		{"same day", r, r, basisReceived, false, basisReceived, false},
		{"differ, not picked", r, sv, basisReceived, false, basisServed, true},
		{"differ, staff picked received", r, sv, basisReceived, true, basisReceived, false},
		{"differ, staff picked served", r, sv, basisServed, true, basisServed, false},
	}
	for _, c := range cases {
		b, n := chooseBasis(c.received, c.sv, c.current, c.picked)
		if b != c.basis || n != c.needsPick {
			t.Errorf("%s: %s %v, want %s %v", c.name, b, n, c.basis, c.needsPick)
		}
	}
}

// The method of service is read from the certificate of service; electronic mail is
// never mail.
func TestLocalServiceMethod(t *testing.T) {
	cases := map[string]string{
		"CERTIFICATE OF SERVICE\nThe undersigned certifies that on October 1, 2026, a copy was served by electronic mail upon counsel.": methodElectronic,
		"CERTIFICATE OF SERVICE\nServed by U.S. Mail, postage prepaid, on October 1, 2026.":                                             methodMail,
		"CERTIFICATE OF SERVICE\nA copy was mailed to counsel on October 1, 2026.":                                                      methodMail,
		"CERTIFICATE OF SERVICE\nA copy was sent by first class mail.":                                                                  methodMail,
		"CERTIFICATE OF SERVICE\nHand delivered to counsel on October 1, 2026.":                                                         methodHand,
		"CERTIFICATE OF SERVICE\nSent by facsimile.":                                                                                    methodFax,
		"CERTIFICATE OF SERVICE\nThe undersigned certifies that on October 1, 2026, a copy was served on counsel.":                      "",
		"No certificate here, sent by U.S. Mail.":                                                                                       "",
		"CERTIFICATE OF SERVICE\nFiled electronically and served by U.S. Mail.":                                                         methodMail,
		"CERTIFICATE OF SERVICE\nServed by first class mail.\nEmail: attorney@example.invalid":                                          methodMail,
		"CERTIFICATE OF SERVICE\nThis document was e-filed.\nEmail: attorney@example.invalid":                                           "",
		"CERTIFICATE OF SERVICE\nThe copy was served electronically on counsel.":                                                        methodElectronic,
	}
	for md, want := range cases {
		if got := localServiceMethod(md); got != want {
			t.Errorf("%q: %q, want %q", md, got, want)
		}
	}
	for in, want := range map[string]string{"mail": methodMail, "Electronic": methodElectronic, "email": methodElectronic, "": "", "pigeon": "", "hand": methodHand} {
		if got := normalMethod(in); got != want {
			t.Errorf("normalMethod(%q) = %q, want %q", in, got, want)
		}
	}
}

// The ROGs / RFP choices pick the direction; a type that doesn't fit is refused.
func TestStartType(t *testing.T) {
	cases := []struct {
		in       createSetInput
		dir, typ string
		bad      bool
	}{
		{createSetInput{Type: "interrogatories"}, "requests_received", "interrogatories", false},
		{createSetInput{Type: "mixed"}, "requests_received", "mixed", false},
		{createSetInput{Type: "answers_received"}, "answers_received", "", false},
		{createSetInput{Direction: "requests_received"}, "requests_received", "", false},
		{createSetInput{Direction: "answers_received", Type: "interrogatories"}, "", "", true},
		{createSetInput{Type: "letters"}, "", "", true},
		{createSetInput{}, "", "", true},
	}
	for i, c := range cases {
		in := c.in
		typ, err := startType(&in)
		if (err != nil) != c.bad {
			t.Errorf("%d: err %v", i, err)
			continue
		}
		if !c.bad && (in.Direction != c.dir || typ != c.typ) {
			t.Errorf("%d: direction %s type %s, want %s %s", i, in.Direction, typ, c.dir, c.typ)
		}
	}
	for n, want := range map[int64]string{0: "", 512: "512 bytes", 24 * 1024: "24 KB", 3 * 1024 * 1024: "3.0 MB"} {
		if got := humanSize(n); got != want {
			t.Errorf("humanSize(%d) = %q, want %q", n, got, want)
		}
	}
}
