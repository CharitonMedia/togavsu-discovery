package discovery

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Deadlines for a set of requests received (slice A, PRD-2 section 3).
//
// The received date is the served file's upload date in the firm's time zone. The served
// date and its method come from the certificate of service when processing finds one.
// Both deadlines count from one of those two dates (the basis): the firm deadline is the
// basis plus the response_days setting, plus mail_service_days when the requests were
// served by mail; the client deadline is the firm deadline less client_lead_days. Staff
// can override either date; the calculated date is kept beside the override. The firm
// deadline is the set's core deadline (sets.deadline_id, MOD-DSC-18) and the client's is
// a second core deadline linked to the set (set_deadlines.client_deadline_id).

// Bases a set's deadlines count from.
const (
	basisReceived = "received"
	basisServed   = "served"
)

// Service methods read from a certificate of service.
const (
	methodMail       = "mail"
	methodElectronic = "electronic"
	methodHand       = "hand"
	methodFax        = "fax"
	methodOther      = "other"
)

var serviceMethods = map[string]bool{"": true, methodMail: true, methodElectronic: true, methodHand: true, methodFax: true, methodOther: true}

var serviceMethodWords = map[string]string{
	methodMail:       "by mail",
	methodElectronic: "electronically",
	methodHand:       "by hand",
	methodFax:        "by fax",
	methodOther:      "another way",
}

// deadlineRules are the firm's day counts, from the module settings.
type deadlineRules struct {
	ResponseDays int
	MailDays     int
	LeadDays     int
}

// deadlineInput is what a set's deadlines are worked out from. A zero time is a date
// that isn't known (or an override that isn't set).
type deadlineInput struct {
	Received       time.Time
	Served         time.Time
	Method         string
	Basis          string
	FirmOverride   time.Time
	ClientOverride time.Time
}

// deadlineResult is a set's worked-out deadlines.
type deadlineResult struct {
	Basis            string
	BasisDate        time.Time
	FirmCalculated   time.Time
	Firm             time.Time
	ClientCalculated time.Time
	Client           time.Time
}

// firmDueFrom is the firm deadline counted from one date: the response days, plus the
// mail days when the requests came by mail.
func firmDueFrom(from time.Time, method string, r deadlineRules) time.Time {
	days := r.ResponseDays
	if method == methodMail {
		days += r.MailDays
	}
	return from.AddDate(zero, zero, days)
}

// clientDueFrom is the client's deadline for a firm deadline.
func clientDueFrom(firm time.Time, r deadlineRules) time.Time {
	return firm.AddDate(zero, zero, -r.LeadDays)
}

// calcDeadlines works out both deadlines. The basis falls back to the other date when its
// date isn't known; with neither date nothing is calculated and only an override
// stands. An override wins over the calculated date, and the client's calculated date
// follows the firm deadline that stands (override included).
func calcDeadlines(in deadlineInput, r deadlineRules) deadlineResult {
	out := deadlineResult{Basis: in.Basis}
	if out.Basis != basisServed {
		out.Basis = basisReceived
	}
	switch {
	case out.Basis == basisServed && !in.Served.IsZero():
		out.BasisDate = in.Served
	case out.Basis == basisReceived && !in.Received.IsZero():
		out.BasisDate = in.Received
	case !in.Received.IsZero():
		out.Basis, out.BasisDate = basisReceived, in.Received
	case !in.Served.IsZero():
		out.Basis, out.BasisDate = basisServed, in.Served
	}
	if !out.BasisDate.IsZero() {
		out.FirmCalculated = firmDueFrom(out.BasisDate, in.Method, r)
	}
	out.Firm = out.FirmCalculated
	if !in.FirmOverride.IsZero() {
		out.Firm = in.FirmOverride
	}
	if !out.Firm.IsZero() {
		out.ClientCalculated = clientDueFrom(out.Firm, r)
	}
	out.Client = out.ClientCalculated
	if !in.ClientOverride.IsZero() {
		out.Client = in.ClientOverride
	}
	return out
}

// chooseBasis decides which date counts once processing has read the certificate of
// service. Without a served date the received date counts. Without a received date the
// served date counts. When the two are the same day nothing needs picking. When they
// differ and staff haven't picked, the served date counts for now (it is the date the
// response days run from) and the set asks staff to pick; a pick staff made stands.
func chooseBasis(received, served time.Time, current string, picked bool) (basis string, needsPick bool) {
	switch {
	case served.IsZero():
		return basisReceived, false
	case received.IsZero():
		return basisServed, false
	case picked:
		if current != basisServed {
			current = basisReceived
		}
		return current, false
	case received.Equal(served):
		return basisReceived, false
	}
	return basisServed, true
}

// dateIn is the calendar day t falls on in loc, as a date at midnight UTC.
func dateIn(t time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, zero, zero, zero, zero, time.UTC)
}

// receivedOn is the day a core file was uploaded, in the firm's time zone.
func receivedOn(createdAt string, loc *time.Location) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return time.Time{}, false
	}
	return dateIn(t, loc), true
}

// firmLocation is the firm's time zone, UTC when the firm profile names none.
func (s *Server) firmLocation(ctx context.Context, tok string) *time.Location {
	if f, err := s.firm(ctx, tok); err == nil && f.TimeZone != "" {
		if loc, err := time.LoadLocation(f.TimeZone); err == nil {
			return loc
		}
	}
	return time.UTC
}

// Defaults for the day counts when a setting can't be read: the manifest's defaults.
var (
	fallbackMailDays = one + one + one  // 3, the mail_service_days default
	fallbackLeadDays = (one << 2) + one // 5, the client_lead_days default
)

// deadlineRules reads the day counts from the settings. A missing or bad value uses the
// manifest's default.
func (s *Server) deadlineRules(ctx context.Context) deadlineRules {
	r := deadlineRules{ResponseDays: fallbackResponseDays, MailDays: fallbackMailDays, LeadDays: fallbackLeadDays}
	st, err := s.settings(ctx)
	if err != nil {
		return r
	}
	read := func(key string, into *int, low int) {
		if n, err := strconv.Atoi(strings.TrimSpace(st[key])); err == nil && n >= low {
			*into = n
		}
	}
	read("response_days", &r.ResponseDays, one)
	read("mail_service_days", &r.MailDays, zero)
	read("client_lead_days", &r.LeadDays, zero)
	return r
}

// Reading the method of service from a certificate of service.

var (
	certSectionRe = regexp.MustCompile(`(?is)CERTIFICATE OF SERVICE(.{0,600})`)
	methodRes     = []struct {
		method string
		re     *regexp.Regexp
	}{
		{methodElectronic, regexp.MustCompile(`(?i)\b((by|via)\s+(e-?mail|electronic mail|electronic service)|(?:served|sent|delivered)\s+electronically|e-?serv(ed|ice)|electronic service)\b`)},
		{methodFax, regexp.MustCompile(`(?i)\b(fax|facsimile|telecop(y|ier))\b`)},
		{methodHand, regexp.MustCompile(`(?i)\b(hand[- ]deliver(ed|y)?|by hand|personal(ly)? (service|served|deliver(ed|y)))\b`)},
		{methodMail, regexp.MustCompile(`(?i)\b(u\.?\s?s\.? mail|first[- ]class mail|regular mail|certified mail|postage (pre-?)?paid|by mail|mailed|mail(ing)? (to|upon))\b`)},
	}
)

// localServiceMethod reads how the requests were served from the certificate of
// service: electronic service is never mail, even when it names electronic mail.
func localServiceMethod(md string) string {
	m := certSectionRe.FindStringSubmatch(md)
	if m == nil {
		return ""
	}
	for _, mr := range methodRes {
		if mr.re.MatchString(m[one]) {
			return mr.method
		}
	}
	return ""
}

// normalMethod maps a model's answer to a stored method; anything else is unknown.
func normalMethod(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "us_mail", "u.s. mail", "postal", "post", "first_class_mail", "certified_mail":
		return methodMail
	case "email", "e-mail", "electronic_mail", "electronic service":
		return methodElectronic
	case "hand_delivery", "personal", "in_person":
		return methodHand
	case "facsimile":
		return methodFax
	}
	if serviceMethods[s] {
		return s
	}
	return ""
}

// The stored deadline state.

// setDeadlineRow is one set_deadlines row with the set fields it is read with.
type setDeadlineRow struct {
	SetID                string
	MatterID             string
	Direction            string
	Title                string
	CreatedBy            string
	ClientDue            sql.NullTime
	DeadlineID           sql.NullString
	Served               sql.NullTime
	Received             sql.NullTime
	Method               string
	Basis                string
	NeedsPick            bool
	PickedBy             sql.NullString
	PickedAt             sql.NullTime
	FirmCalculated       sql.NullTime
	LegacyFirmDue        sql.NullTime
	FirmOverride         sql.NullTime
	FirmOverrideBy       sql.NullString
	FirmOverrideAt       sql.NullTime
	FirmOverrideReason   sql.NullString
	ClientCalculated     sql.NullTime
	ClientOverride       sql.NullTime
	ClientOverrideBy     sql.NullString
	ClientOverrideAt     sql.NullTime
	ClientOverrideReason sql.NullString
	ClientDeadlineID     sql.NullString
	Due                  sql.NullTime
	HasRow               bool
}

func nullDate(t sql.NullTime) time.Time {
	if !t.Valid {
		return time.Time{}
	}
	y, m, d := t.Time.Date()
	return time.Date(y, m, d, zero, zero, zero, zero, time.UTC)
}

func dateText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.DateOnly)
}

func dateArg(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.Format(time.DateOnly)
}

func (s *Server) loadSetDeadlines(ctx context.Context, setID string) (setDeadlineRow, error) {
	var d setDeadlineRow
	var rowID sql.NullString
	var basis, method sql.NullString
	var needs sql.NullBool
	err := s.c.DB.QueryRowContext(ctx, `
SELECT s.id, s.matter_id, s.direction, s.title, s.created_by, s.deadline_id, s.date_served, s.response_deadline,
       d.set_id, d.received_on, d.service_method, d.basis, d.basis_needs_pick, d.basis_picked_by, d.basis_picked_at,
       d.firm_calculated, d.legacy_firm_due, d.firm_override, d.firm_override_by, d.firm_override_at, d.firm_override_reason,
       d.client_calculated, d.client_override, d.client_override_by, d.client_override_at, d.client_override_reason, d.client_deadline_id, d.client_due_date
  FROM sets s LEFT JOIN set_deadlines d ON d.set_id = s.id WHERE s.id = $1`, setID).Scan(
		&d.SetID, &d.MatterID, &d.Direction, &d.Title, &d.CreatedBy, &d.DeadlineID, &d.Served, &d.Due,
		&rowID, &d.Received, &method, &basis, &needs, &d.PickedBy, &d.PickedAt,
		&d.FirmCalculated, &d.LegacyFirmDue, &d.FirmOverride, &d.FirmOverrideBy, &d.FirmOverrideAt, &d.FirmOverrideReason,
		&d.ClientCalculated, &d.ClientOverride, &d.ClientOverrideBy, &d.ClientOverrideAt, &d.ClientOverrideReason, &d.ClientDeadlineID, &d.ClientDue)
	if errors.Is(err, sql.ErrNoRows) {
		return d, notFound()
	}
	if err != nil {
		return d, err
	}
	d.HasRow = rowID.Valid
	d.Method, d.Basis, d.NeedsPick = method.String, basis.String, needs.Bool
	if d.Basis == "" {
		d.Basis = basisReceived
	}
	return d, nil
}

func (d setDeadlineRow) input() deadlineInput {
	return deadlineInput{Received: nullDate(d.Received), Served: nullDate(d.Served), Method: d.Method, Basis: d.Basis,
		FirmOverride: nullDate(d.FirmOverride), ClientOverride: nullDate(d.ClientOverride)}
}

// effectiveDeadlines is the firm and client deadline that stand now, read the way the
// views read them: the set's stored response deadline and the row's client due date,
// which every recompute keeps current, with the row's firm dates and the legacy firm
// deadline of a set older than the deadline table behind them. The firm side of a set
// with no client date yet gets the client default the rules give.
func effectiveDeadlines(d setDeadlineRow, r deadlineRules) (firm, client time.Time) {
	firm = nullDate(d.Due)
	if firm.IsZero() {
		firm = nullDate(d.FirmOverride)
		if firm.IsZero() {
			firm = nullDate(d.FirmCalculated)
			if firm.IsZero() {
				firm = nullDate(d.LegacyFirmDue)
			}
		}
	}
	client = nullDate(d.ClientDue)
	if client.IsZero() && !firm.IsZero() {
		client = clientDueFrom(firm, r)
	}
	return firm, client
}

// lateOverride reports whether a new due date would be late: past the deadline it
// would displace (C02). A client deadline past the firm deadline that stands is late,
// and so is a firm deadline before a client deadline the set already carries. Equal
// dates are not late, and neither is a firm date the rules calculate (the firm owns
// its own deadline). The returned date names the deadline the new date would pass,
// zero when the new date is not late.
func lateOverride(which string, due time.Time, d setDeadlineRow, r deadlineRules) (bool, time.Time) {
	if which == "client" {
		firm, _ := effectiveDeadlines(d, r)
		if !firm.IsZero() && due.After(firm) {
			return true, firm
		}
		return false, time.Time{}
	}
	if d.ClientOverride.Valid && due.Before(nullDate(d.ClientOverride)) {
		return true, nullDate(d.ClientOverride)
	}
	return false, time.Time{}
}

// ensureDeadlineRow makes the set's set_deadlines row if it has none (a set started
// before this table).
func (s *Server) ensureDeadlineRow(ctx context.Context, setID string) error {
	_, err := s.c.DB.ExecContext(ctx, `
INSERT INTO set_deadlines (set_id, legacy_firm_due, updated_at)
SELECT id, CASE WHEN date_served IS NULL THEN response_deadline END, $2 FROM sets WHERE id = $1
ON CONFLICT (set_id) DO NOTHING`, setID, s.now())
	return err
}

// applyService stores what processing read from the certificate of service (the served
// date, when found, and the method), settles the basis, and works the deadlines out
// again. It replaces build 1's served-plus-response-days step: with no received date on
// file, the served date counts, which is what that step did.
func (s *Server) applyService(ctx context.Context, tok, setID string, served time.Time, hasDate bool, method string) error {
	if hasDate {
		if _, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET date_served = $2::date, updated_at = $3 WHERE id = $1`,
			setID, served.Format(time.DateOnly), s.now()); err != nil {
			return err
		}
	}
	if err := s.ensureDeadlineRow(ctx, setID); err != nil {
		return err
	}
	d, err := s.loadSetDeadlines(ctx, setID)
	if err != nil {
		return err
	}
	if method == "" {
		method = d.Method
	}
	basis, needs := chooseBasis(nullDate(d.Received), nullDate(d.Served), d.Basis, d.PickedAt.Valid)
	if _, err := s.c.DB.ExecContext(ctx, `
UPDATE set_deadlines SET service_method = $2, basis = $3, basis_needs_pick = $4, updated_at = $5 WHERE set_id = $1`,
		setID, method, basis, needs, s.now()); err != nil {
		return err
	}
	_, err = s.recomputeDeadlines(ctx, tok, setID)
	return err
}

// recomputeDeadlines works a set's deadlines out from what is stored, saves them on the
// set and its row, and moves the core deadlines to match.
func (s *Server) recomputeDeadlines(ctx context.Context, tok, setID string) (setDeadlineRow, error) {
	d, err := s.loadSetDeadlines(ctx, setID)
	if err != nil {
		return d, err
	}
	if d.Direction != "requests_received" {
		return d, nil
	}
	rules := s.deadlineRules(ctx)
	res := calcDeadlines(d.input(), rules)
	if res.Firm.IsZero() {
		// Older sets can have a firm response deadline without a service or received
		// date. Keep that date and derive the client default from it.
		res.Firm = nullDate(d.LegacyFirmDue)
		if res.Firm.IsZero() {
			res.Firm = nullDate(d.Due)
		}
		if !res.Firm.IsZero() {
			res.ClientCalculated = clientDueFrom(res.Firm, rules)
			if res.Client.IsZero() {
				res.Client = res.ClientCalculated
			}
		}
	}
	if res.Firm.IsZero() {
		return d, nil
	}
	if err := s.ensureDeadlineRow(ctx, setID); err != nil {
		return d, err
	}
	// Reapply both dates on every recompute. A previous partial update may have
	// changed the core calendar without updating the set's saved dates.
	if d.DeadlineID.Valid && d.DeadlineID.String != "" {
		if err := s.call(ctx, http.MethodPatch, "/api/v1/deadlines/"+url.PathEscape(d.DeadlineID.String), tok,
			map[string]any{"due_on": dateText(res.Firm)}, nil); err != nil {
			return d, err
		}
	}
	if !res.Client.IsZero() {
		if !d.ClientDeadlineID.Valid {
			id, err := s.createDeadline(ctx, tok, d.MatterID, "Client answers due: "+d.Title, dateText(res.Client), d.CreatedBy,
				"discovery:client-deadline:"+setID)
			if err != nil {
				return d, err
			}
			d.ClientDeadlineID = sql.NullString{String: id, Valid: true}
		} else {
			if err := s.call(ctx, http.MethodPatch, "/api/v1/deadlines/"+url.PathEscape(d.ClientDeadlineID.String), tok,
				map[string]any{"due_on": dateText(res.Client)}, nil); err != nil {
				return d, err
			}
		}
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return d, err
	}
	defer tx.Rollback()
	now := s.now()
	if _, err := tx.ExecContext(ctx, `
UPDATE set_deadlines SET basis = $2, firm_calculated = $3::date, client_calculated = $4::date,
    client_due_date = $5::date, client_deadline_id = $6, updated_at = $7 WHERE set_id = $1`,
		setID, res.Basis, dateArg(res.FirmCalculated), dateArg(res.ClientCalculated), dateArg(res.Client), d.ClientDeadlineID, now); err != nil {
		return d, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sets SET response_deadline = $2::date, updated_at = $3 WHERE id = $1`,
		setID, dateArg(res.Firm), now); err != nil {
		return d, err
	}
	if err := tx.Commit(); err != nil {
		return d, err
	}
	return s.loadSetDeadlines(ctx, setID)
}

// JSON and page views.

// deadlineOption is one date the deadlines could count from, with what each gives.
type deadlineOption struct {
	Basis   string `json:"basis"`
	Label   string `json:"label"`
	Date    string `json:"date"`
	FirmDue string `json:"firm_due"`
	Client  string `json:"client_due"`
	Current bool   `json:"current"`
}

// deadlineSide is one of the two deadlines: the date that stands, the calculated date
// kept beside it, and who overrode it, when, and why.
type deadlineSide struct {
	Due            string `json:"due_on"`
	Calculated     string `json:"calculated"`
	Overridden     bool   `json:"overridden"`
	OverrideBy     string `json:"override_by,omitempty"`
	OverrideAt     string `json:"override_at,omitempty"`
	OverrideReason string `json:"override_reason,omitempty"`
	CoreDeadline   string `json:"deadline_id,omitempty"`
}

// deadlinesView is a set's deadlines as the API and the deadlines page give them.
type deadlinesView struct {
	SetID         string           `json:"set_id"`
	Received      string           `json:"received_on"`
	Served        string           `json:"served_on"`
	ServiceMethod string           `json:"service_method"`
	Basis         string           `json:"basis"`
	NeedsPick     bool             `json:"needs_pick"`
	PickedBy      string           `json:"basis_picked_by,omitempty"`
	PickedAt      string           `json:"basis_picked_at,omitempty"`
	Options       []deadlineOption `json:"options"`
	Firm          deadlineSide     `json:"firm"`
	Client        deadlineSide     `json:"client"`
	Rules         map[string]int   `json:"rules"`
}

func nullStamp(t sql.NullTime) string {
	if !t.Valid {
		return ""
	}
	return t.Time.UTC().Format(time.RFC3339)
}

func (s *Server) deadlinesView(ctx context.Context, d setDeadlineRow) deadlinesView {
	r := s.deadlineRules(ctx)
	in := d.input()
	res := calcDeadlines(in, r)
	v := deadlinesView{SetID: d.SetID, Received: dateText(in.Received), Served: dateText(in.Served), ServiceMethod: d.Method,
		Basis: res.Basis, NeedsPick: d.NeedsPick, PickedBy: d.PickedBy.String, PickedAt: nullStamp(d.PickedAt),
		Rules: map[string]int{"response_days": r.ResponseDays, "mail_service_days": r.MailDays, "client_lead_days": r.LeadDays}}
	if res.Basis == "" || res.BasisDate.IsZero() {
		v.Basis = d.Basis
	}
	for _, o := range []struct {
		basis, label string
		date         time.Time
	}{{basisReceived, "Received date (the day the document was uploaded)", in.Received}, {basisServed, "Certificate of service date", in.Served}} {
		if o.date.IsZero() {
			continue
		}
		firm := firmDueFrom(o.date, in.Method, r)
		v.Options = append(v.Options, deadlineOption{Basis: o.basis, Label: o.label, Date: dateText(o.date),
			FirmDue: dateText(firm), Client: dateText(clientDueFrom(firm, r)), Current: o.basis == res.Basis})
	}
	v.Firm = deadlineSide{Due: dateText(nullDate(d.Due)), Calculated: dateText(nullDate(d.FirmCalculated)), Overridden: d.FirmOverride.Valid,
		OverrideBy: d.FirmOverrideBy.String, OverrideAt: nullStamp(d.FirmOverrideAt), OverrideReason: d.FirmOverrideReason.String,
		CoreDeadline: d.DeadlineID.String}
	v.Client = deadlineSide{Due: dateText(nullDate(d.ClientDue)), Calculated: dateText(nullDate(d.ClientCalculated)), Overridden: d.ClientOverride.Valid,
		OverrideBy: d.ClientOverrideBy.String, OverrideAt: nullStamp(d.ClientOverrideAt), OverrideReason: d.ClientOverrideReason.String,
		CoreDeadline: d.ClientDeadlineID.String}
	return v
}

// requireDeadlineSet loads a set the viewer may see and refuses answers received, which
// owe the firm no response.
func (s *Server) requireDeadlineSet(ctx context.Context, tok, setID string) (setDeadlineRow, error) {
	if _, err := s.requireSet(ctx, tok, setID); err != nil {
		return setDeadlineRow{}, err
	}
	d, err := s.loadSetDeadlines(ctx, setID)
	if err != nil {
		return d, err
	}
	if d.Direction != "requests_received" {
		return d, unprocessable("answers received have no response deadline", nil)
	}
	return d, nil
}

func (s *Server) getSetDeadlines(w http.ResponseWriter, r *http.Request, v viewer) {
	d, err := s.requireDeadlineSet(r.Context(), v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.deadlinesView(r.Context(), d))
}

// pickBasisInput is the body pickDeadlineBasis reads.
type pickBasisInput struct {
	Basis string `json:"basis" enum:"received,served"`
}

func (s *Server) pickDeadlineBasis(w http.ResponseWriter, r *http.Request, v viewer) {
	var in pickBasisInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	d, err := s.requireDeadlineSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	switch {
	case in.Basis != basisReceived && in.Basis != basisServed:
		err = unprocessable("basis must be received or served", nil)
	case in.Basis == basisReceived && !d.Received.Valid:
		err = unprocessable("this set has no received date to count from", nil)
	case in.Basis == basisServed && !d.Served.Valid:
		err = unprocessable("this set has no certificate of service date to count from", nil)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	err = s.withSetProcLock(ctx, d.SetID, func(ctx context.Context) error {
		if err := s.ensureDeadlineRow(ctx, d.SetID); err != nil {
			return err
		}
		if _, err := s.c.DB.ExecContext(ctx, `
UPDATE set_deadlines SET basis = $2, basis_needs_pick = false, basis_picked_by = $3, basis_picked_at = $4, updated_at = $4 WHERE set_id = $1`,
			d.SetID, in.Basis, v.UserID, s.now()); err != nil {
			return err
		}
		d, err = s.recomputeDeadlines(ctx, v.Token, d.SetID)
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, s.deadlinesView(ctx, d))
}

// overrideInput is the body overrideSetDeadline reads. An empty due_on clears the
// override and puts the calculated date back. A late override (C02: a client deadline
// past the firm deadline, or a firm deadline before a client deadline the set already
// carries) also needs acknowledge and a recorded reason.
type overrideInput struct {
	Which       string `json:"which" enum:"firm,client"`
	DueOn       string `json:"due_on"`
	Acknowledge bool   `json:"acknowledge"`
	Reason      string `json:"reason"`
}

func (s *Server) overrideSetDeadline(w http.ResponseWriter, r *http.Request, v viewer) {
	var in overrideInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	d, err := s.requireDeadlineSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if in.Which != "firm" && in.Which != "client" {
		s.fail(w, r, unprocessable("which must be firm or client", nil))
		return
	}
	var due any
	var dueTime time.Time
	if strings.TrimSpace(in.DueOn) != "" {
		t, err := time.Parse(time.DateOnly, strings.TrimSpace(in.DueOn))
		if err != nil {
			s.fail(w, r, unprocessable("due_on must be a date like 2027-01-04", nil))
			return
		}
		due = t.Format(time.DateOnly)
		dueTime = t
	}
	err = s.withSetProcLock(ctx, d.SetID, func(ctx context.Context) error {
		if due != nil {
			current, err := s.loadSetDeadlines(ctx, d.SetID)
			if err != nil {
				return err
			}
			if in.Which == "client" && !current.Due.Valid && !current.FirmOverride.Valid && !current.Received.Valid && !current.Served.Valid {
				return unprocessable("set a firm response deadline before setting a client deadline", nil)
			}
			// C02: a late override is permitted, but never silent. The screen shows both dates
			// before saving; the handler refuses the change without a deliberate
			// acknowledgement and a recorded reason, validated under the lock against fresh dates.
			if late, ref := lateOverride(in.Which, dueTime, current, s.deadlineRules(ctx)); late {
				if !in.Acknowledge || strings.TrimSpace(in.Reason) == "" {
					what := "The firm deadline is before the client deadline"
					ask := "on or after the client deadline"
					if in.Which == "client" {
						what = "The client deadline is past the firm deadline"
						ask = "on or before the firm deadline"
					}
					return unprocessable(what+" of "+ref.Format(time.DateOnly)+". A late override needs acknowledgement and a recorded reason: acknowledge the change, record why, or choose a date "+ask+".",
						map[string]any{"late_override": true, "reference_due_on": ref.Format(time.DateOnly)})
				}
			}
		}
		if err := s.ensureDeadlineRow(ctx, d.SetID); err != nil {
			return err
		}
		var by, at, reason any
		if due != nil {
			by, at = v.UserID, s.now()
			if rr := strings.TrimSpace(in.Reason); rr != "" {
				reason = rr
			}
		}
		q := `UPDATE set_deadlines SET firm_override = $2::date, firm_override_by = $3, firm_override_at = $4, updated_at = $5, firm_override_reason = $6 WHERE set_id = $1`
		if in.Which == "client" {
			q = `UPDATE set_deadlines SET client_override = $2::date, client_override_by = $3, client_override_at = $4, updated_at = $5, client_override_reason = $6 WHERE set_id = $1`
		}
		if _, err := s.c.DB.ExecContext(ctx, q, d.SetID, due, by, at, s.now(), reason); err != nil {
			return err
		}
		d, err = s.recomputeDeadlines(ctx, v.Token, d.SetID)
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, s.deadlinesView(ctx, d))
}
