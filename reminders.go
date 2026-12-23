package discovery

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Reminders (slice L, PRD-2 section 5): before the client's due date, on the days the
// firm's reminder_days_before setting names, Discovery sends the client what is still
// open on each shared set, by email through the core's module mail and by text through
// the texting module's sms.send.v1 contract (kind reminder). Nothing goes for a set that
// isn't shared, is submitted, has nothing open, or has reminders turned off.
//
// The module's timer runs the check once an hour in the module process, as background
// work the kit supports. Several copies of the module can run: each check holds an
// advisory lock, and each reminder is claimed by its set and day in set_reminders before
// it goes. Each channel keeps its status on that row, so a channel that went never goes
// again for that day, and a channel that failed is tried again on the next check.

// smsContract is the texting module's send contract.
const smsContract = "sms.send.v1"

// Reminder channel settings.
const (
	channelsBoth  = "both"
	channelsEmail = "email"
	channelsText  = "text"
)

// Channel statuses a reminder keeps.
const (
	chSent      = "sent"
	chQueued    = "queued"
	chFailed    = "failed"
	chNotSent   = "not_sent"
	chSending   = "sending"
	chNoClient  = "no_client"
	chNoAddress = "no_address"
)

var (
	// reminderTickMinutes is how often the module looks for reminders that are due.
	reminderTickMinutes = (one << 6) - (one << 2) // 60
	// reminderClaimStaleMinutes is how long a sending claim may sit before a later check
	// treats it as abandoned (for example after a crash) and recovers it.
	reminderClaimStaleMinutes = (one << 4) - one // 15
	// fallbackReminderDays is the reminder_days_before default, used when the setting
	// can't be read.
	fallbackReminderDays = []int{(one << 3) - one, one + one + one, one} // 7, 3, 1
)

// reminderClaimStale is reminderClaimStaleMinutes as a time.Duration.
func reminderClaimStale() time.Duration {
	d, err := time.ParseDuration(strconv.Itoa(reminderClaimStaleMinutes) + "m")
	if err != nil {
		return time.Duration(zero)
	}
	return d
}

// reminderRunLockKey is the advisory lock one reminder check holds.
func reminderRunLockKey() int64 {
	sum := sha256.Sum256([]byte("discovery:reminder-run"))
	return int64(binary.BigEndian.Uint64(sum[:binary.Size(uint64(zero))]))
}

// reminderSettings is what the firm's settings say about reminders and automatic starts.
type reminderSettings struct {
	Days      []int // days before the client due date, largest first
	DaysSet   bool  // the setting was read (an empty list then means none)
	Email     bool
	Text      bool
	AutoParse bool
}

// parseReminderDays reads "7,3,1" into the days, largest first, each once. Anything that
// isn't a whole number of zero or more is left out.
func parseReminderDays(v string) []int {
	seen := map[int]bool{}
	var out []int
	for _, p := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < zero || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(out)))
	return out
}

// readReminderSettings reads the reminder settings, with the manifest's defaults for any
// that are missing.
func readReminderSettings(st map[string]string) reminderSettings {
	rs := reminderSettings{Days: fallbackReminderDays, Email: true, Text: true, AutoParse: true}
	if v, ok := st["reminder_days_before"]; ok {
		rs.Days, rs.DaysSet = parseReminderDays(v), true
	}
	switch strings.TrimSpace(strings.ToLower(st["reminder_channels"])) {
	case channelsEmail:
		rs.Text = false
	case channelsText:
		rs.Email = false
	}
	if v, ok := st["auto_parse_on_tag"]; ok {
		if b, err := strconv.ParseBool(strings.TrimSpace(v)); err == nil {
			rs.AutoParse = b
		}
	}
	return rs
}

// reminderSettingsNow reads the settings from the core. When they can't be read, the
// defaults apply.
func (s *Server) reminderSettingsNow(ctx context.Context) reminderSettings {
	st, err := s.settings(ctx)
	if err != nil {
		s.logf("discovery: reminder settings: %v", err)
		st = nil
	}
	return readReminderSettings(st)
}

// reminderMark is one reminder on a set's schedule: so many days before the due date,
// on that firm day.
type reminderMark struct {
	DaysBefore int
	On         time.Time // a date at midnight UTC, as dateIn gives
}

// reminderMarks is a set's schedule, earliest first.
func reminderMarks(days []int, due time.Time) []reminderMark {
	out := make([]reminderMark, zero, len(days))
	for _, d := range days {
		out = append(out, reminderMark{DaysBefore: d, On: due.AddDate(zero, zero, -d)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].On.Before(out[j].On) })
	return out
}

// daysUntil is the whole days from today to due (negative once due has passed). Both are
// dates at midnight UTC.
func daysUntil(today, due time.Time) int {
	return int(due.Sub(today).Hours()) / hoursPerDay
}

// dueReminder is the reminder that goes today, if any. It is the latest mark whose day
// has come, so a check missed on its day still sends that one reminder later, but never
// a pile of them. A mark from before the set reached the client is skipped, and so is a
// day already claimed. today, due and shared are firm dates.
func dueReminder(days []int, due, today, shared time.Time, sent map[string]bool) (reminderMark, bool) {
	if today.After(due) {
		return reminderMark{}, false
	}
	var pick reminderMark
	found := false
	for _, m := range reminderMarks(days, due) {
		if !m.On.After(today) {
			pick, found = m, true
		}
	}
	if !found || pick.On.Before(shared) || sent[dateText(pick.On)] {
		return reminderMark{}, false
	}
	return pick, true
}

// nextReminder is the next reminder that will go: today's when one is waiting, else the
// earliest mark still to come that wasn't claimed.
func nextReminder(days []int, due, today, shared time.Time, sent map[string]bool) (reminderMark, bool) {
	if m, ok := dueReminder(days, due, today, shared, sent); ok {
		return reminderMark{DaysBefore: m.DaysBefore, On: today}, true
	}
	for _, m := range reminderMarks(days, due) {
		if m.On.After(today) && !m.On.Before(shared) && !sent[dateText(m.On)] {
			return m, true
		}
	}
	return reminderMark{}, false
}

// startReminderTicker runs the hourly reminder check in the module's process. Canceling
// the event worker (s.workerCancel) stops it too.
func (s *Server) startReminderTicker() {
	if s.c.DB == nil || s.c.ProcessSync {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	prev := s.workerCancel
	s.workerCancel = func() {
		cancel()
		if prev != nil {
			prev()
		}
	}
	go s.reminderTicker(ctx)
}

// reminderEvery is the time between reminder checks.
func reminderEvery() time.Duration {
	d, err := time.ParseDuration(strconv.Itoa(reminderTickMinutes) + "m")
	if err != nil {
		return time.Duration(zero)
	}
	return d
}

func (s *Server) reminderTicker(ctx context.Context) {
	every := reminderEvery()
	if every <= time.Duration(zero) {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if _, err := s.runReminders(ctx); err != nil && ctx.Err() == nil {
			s.logf("discovery: reminders: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// reminderRun is what one check did.
type reminderRun struct {
	Ran     bool           `json:"ran"` // false when another copy of the module held the check
	Today   string         `json:"today"`
	Checked int            `json:"checked"`
	Sent    []reminderSent `json:"sent"`
	// WaiversWaiting counts deadlines of deleted sets the core still hasn't marked waived
	// after this check tried them again.
	WaiversWaiting int `json:"waivers_waiting"`
}

// reminderSent is one reminder a check sent.
type reminderSent struct {
	SetID      string        `json:"set_id"`
	RemindOn   string        `json:"remind_on"`
	DaysBefore int           `json:"days_before"`
	Items      int           `json:"items"`
	Email      channelResult `json:"email"`
	Text       channelResult `json:"text"`
}

// runReminders sends every reminder due today in the firm's time zone, as the module.
func (s *Server) runReminders(ctx context.Context) (reminderRun, error) {
	return s.runRemindersFor(ctx, "")
}

// runRemindersFor sends every reminder due today. When viewerTok is non-empty (a manual
// run from a firm user), only sets and deadline waivers on matters the viewer can see
// are checked and returned.
func (s *Server) runRemindersFor(ctx context.Context, viewerTok string) (reminderRun, error) {
	run := reminderRun{Sent: []reminderSent{}}
	var visible map[string]coreMatter
	if viewerTok != "" {
		var err error
		if visible, err = s.visibleMatters(ctx, viewerTok); err != nil {
			return run, err
		}
	}
	conn, err := s.c.DB.Conn(ctx)
	if err != nil {
		return run, err
	}
	defer conn.Close()
	key := reminderRunLockKey()
	var got bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, key).Scan(&got); err != nil {
		return run, err
	}
	if !got {
		return run, nil
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, key) }()
	run.Ran = true

	// Deadlines of deleted sets that the core didn't mark waived at the time go again
	// first, whatever the reminder settings say.
	if run.WaiversWaiting, err = s.waiveOutstandingVisible(ctx, viewerTok, "", visible); err != nil {
		s.logf("discovery: deadline waivers: %v", err)
	}

	rs := s.reminderSettingsNow(ctx)
	today := dateIn(s.now(), s.firmLocation(ctx, viewerTok))
	run.Today = dateText(today)
	if len(rs.Days) == zero || (!rs.Email && !rs.Text) {
		return run, nil
	}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT s.id, s.matter_id FROM sets s JOIN set_deadlines d ON d.set_id = s.id
 WHERE s.direction = 'requests_received' AND s.shared_at IS NOT NULL AND s.submitted_at IS NULL
   AND s.status IN ('shared', 'in_progress') AND NOT s.reminders_off
   AND d.client_due_date IS NOT NULL AND d.client_due_date >= $1::date
 ORDER BY d.client_due_date, s.id`, dateText(today))
	if err != nil {
		return run, err
	}
	var ids []string
	for rows.Next() {
		var id, matterID string
		if err := rows.Scan(&id, &matterID); err != nil {
			rows.Close()
			return run, err
		}
		if visible != nil {
			if _, ok := visible[matterID]; !ok {
				continue
			}
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return run, err
	}
	for _, id := range ids {
		run.Checked++
		sent, ok, err := s.remindSet(ctx, id, rs, today)
		if err != nil {
			// One set's trouble doesn't hold up the rest; the next check tries again.
			s.logf("discovery: reminder for set %s: %v", id, err)
			continue
		}
		if ok {
			run.Sent = append(run.Sent, sent)
		}
	}
	return run, nil
}

// reminderPlan is where one set stands for reminders today.
type reminderPlan struct {
	Due     time.Time // the client due date; zero when the set has none
	Shared  time.Time
	Sent    map[string]bool
	Waiting []string // why no reminder can go, in plain words; empty when one can
}

// reminderPlanFor reads a set's due date, share day and claimed reminders, and says why
// no reminder can go when that is so.
func (s *Server) reminderPlanFor(ctx context.Context, set setRow, rs reminderSettings, loc *time.Location) (reminderPlan, error) {
	p := reminderPlan{Sent: map[string]bool{}}
	due, err := s.clientDueDate(ctx, set.ID)
	if err != nil {
		return p, err
	}
	if due != "" {
		if p.Due, err = time.Parse(time.DateOnly, due); err != nil {
			return p, err
		}
	}
	if set.SharedAt.Valid {
		p.Shared = dateIn(set.SharedAt.Time, loc)
	}
	// A day counts as sent once no channel waits on a retry or an unfinished send.
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT remind_on FROM set_reminders
 WHERE set_id = $1 AND email_status NOT IN ('failed', 'sending') AND text_status NOT IN ('failed', 'sending')`, set.ID)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var on time.Time
		if err := rows.Scan(&on); err != nil {
			return p, err
		}
		p.Sent[on.Format(time.DateOnly)] = true
	}
	if err := rows.Err(); err != nil {
		return p, err
	}
	off, err := s.remindersOff(ctx, set.ID)
	if err != nil {
		return p, err
	}
	switch {
	case set.Direction != "requests_received":
		p.Waiting = append(p.Waiting, "Reminders go only for requests the client answers.")
	case set.SubmittedAt.Valid || !reminderStatus(set.Status):
		if set.SharedAt.Valid {
			p.Waiting = append(p.Waiting, "The client submitted this set, so no more reminders go.")
		} else {
			p.Waiting = append(p.Waiting, "Reminders start once the set is sent to the client.")
		}
	case !set.SharedAt.Valid:
		p.Waiting = append(p.Waiting, "Reminders start once the set is sent to the client.")
	}
	if off {
		p.Waiting = append(p.Waiting, "Reminders are turned off for this set.")
	}
	if p.Due.IsZero() {
		p.Waiting = append(p.Waiting, "This set has no client due date, so there is nothing to count reminders from.")
	}
	if len(rs.Days) == zero {
		p.Waiting = append(p.Waiting, "The firm's reminder days setting names no days, so no reminders go.")
	}
	if !rs.Email && !rs.Text {
		p.Waiting = append(p.Waiting, "The firm's reminder channels setting sends neither email nor text.")
	}
	return p, nil
}

// reminderStatus reports whether a set's status is one where the client is still
// answering.
func reminderStatus(status string) bool {
	return status == "shared" || status == "in_progress"
}

// remindersOff reads a set's switch.
func (s *Server) remindersOff(ctx context.Context, setID string) (bool, error) {
	var off bool
	err := s.c.DB.QueryRowContext(ctx, `SELECT reminders_off FROM sets WHERE id = $1`, setID).Scan(&off)
	if err == sql.ErrNoRows {
		return false, notFound()
	}
	return off, err
}

// reminderItems is what a reminder lists: the open requests (slice B's openItemsFor),
// leaving out requests the firm objected to, which are the firm's to handle and locked on
// the client's side (portalObjected).
func (s *Server) reminderItems(ctx context.Context, set setRow) ([]openItem, error) {
	open, err := s.openItemsFor(ctx, set.ID)
	if err != nil {
		return nil, err
	}
	noObj, err := s.noObjections(ctx, set.ID)
	if err != nil {
		return nil, err
	}
	objected := map[string]bool{}
	for _, q := range set.Questions {
		if portalObjected(q, noObj) {
			objected[q.ID] = true
		}
	}
	out := []openItem{}
	for _, it := range open {
		if !objected[it.QuestionID] {
			out = append(out, it)
		}
	}
	return out, nil
}

// What a reminder day records for a channel Discovery won't send.
const (
	msgEmailOff     = "Email reminders are off in the firm's reminder channels setting."
	msgTextOff      = "Text reminders are off in the firm's reminder channels setting."
	msgClientUnread = "Discovery couldn't read the matter's client. It tries again within the hour."
	msgNothingOpen  = "Nothing was open when Discovery tried again, so nothing more went."
	msgLaterDay     = "The next reminder's day came first, so that reminder went instead of a second try."
)

// remindSet sends one set's reminder when one is due today. The first check on a day
// claims it and sends every channel; a later check that day sends again only a channel
// that failed, never one that went. ok is false when nothing went.
func (s *Server) remindSet(ctx context.Context, setID string, rs reminderSettings, today time.Time) (reminderSent, bool, error) {
	set, err := s.loadSet(ctx, setID)
	if err != nil {
		return reminderSent{}, false, err
	}
	loc := s.firmLocation(ctx, "")
	plan, err := s.reminderPlanFor(ctx, set, rs, loc)
	if err != nil || len(plan.Waiting) > zero {
		return reminderSent{}, false, err
	}
	mark, ok := dueReminder(rs.Days, plan.Due, today, plan.Shared, plan.Sent)
	if !ok {
		return reminderSent{}, false, nil
	}
	day := dateText(mark.On)
	items, err := s.reminderItems(ctx, set)
	if err != nil {
		return reminderSent{}, false, err
	}
	if len(items) == zero {
		// A channel waiting on a retry has nothing left to say.
		return reminderSent{}, false, settleRetries(ctx, s.c.DB, set.ID, day, false, msgNothingOpen)
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return reminderSent{}, false, err
	}
	claim, err := s.claimReminder(ctx, set.ID, mark, plan.Due, raw)
	if err != nil || (!claim.Email && !claim.Text) {
		return reminderSent{}, false, err
	}
	words := reminderWords(s.firmName(ctx), set.Title, items, plan.Due, daysUntil(today, plan.Due))
	out := reminderSent{SetID: set.ID, RemindOn: day, DaysBefore: mark.DaysBefore, Items: len(items),
		Email: claim.PrevEmail, Text: claim.PrevText}
	if claim.Email && !rs.Email {
		out.Email = channelResult{Status: chNotSent, Message: msgEmailOff}
	}
	if claim.Text && !rs.Text {
		out.Text = channelResult{Status: chNotSent, Message: msgTextOff}
	}
	sendEmail, sendText := claim.Email && rs.Email, claim.Text && rs.Text
	if sendEmail || sendText {
		contacts, err := s.clientContacts(ctx, "", set.MatterID)
		switch {
		case err != nil:
			s.logf("discovery: reminder %s: client parties: %v", set.ID, err)
			if sendEmail {
				out.Email = channelResult{Status: chFailed, Message: msgClientUnread}
			}
			if sendText {
				out.Text = channelResult{Status: chFailed, Message: msgClientUnread}
			}
		default:
			if sendEmail {
				out.Email = s.emailClient(ctx, set.MatterID, contacts, words)
			}
			if sendText {
				out.Text = s.textClient(ctx, set.ID, day, set.MatterID, contacts, words.Text)
			}
		}
	}
	// A channel that failed stays failed on the row, so the next check sends it again.
	went := (sendEmail && out.Email.Status != chFailed) || (sendText && out.Text.Status != chFailed)
	if _, err := s.c.DB.ExecContext(ctx, `
UPDATE set_reminders
   SET email_status = CASE WHEN $3::boolean THEN $4::text ELSE email_status END,
       email_message = CASE WHEN $3::boolean THEN $5::text ELSE email_message END,
       text_status = CASE WHEN $6::boolean THEN $7::text ELSE text_status END,
       text_message = CASE WHEN $6::boolean THEN $8::text ELSE text_message END
 WHERE set_id = $1 AND remind_on = $2::date`, set.ID, day,
		claim.Email, out.Email.Status, out.Email.Message, claim.Text, out.Text.Status, out.Text.Message); err != nil {
		return out, went, err
	}
	return out, went, nil
}

// reminderClaim is what one check took on of a reminder day: the channels it sends, and
// where each channel stood before.
type reminderClaim struct {
	Email, Text         bool
	PrevEmail, PrevText channelResult
}

// channelReached reports whether a channel's status means the client was reached (or
// texting took the text to send).
func channelReached(status string) bool {
	return status == chSent || status == chQueued
}

// claimReminder claims a reminder day for one check. A new day is claimed whole: both
// channels are marked sending. A day already claimed gives this check only the channels
// that failed, marked sending under a row lock, so two checks never send one channel
// twice. When nothing reached the client yet, the day's list becomes today's open items.
func (s *Server) claimReminder(ctx context.Context, setID string, mark reminderMark, due time.Time, items []byte) (reminderClaim, error) {
	var c reminderClaim
	day := dateText(mark.On)
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return c, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `
INSERT INTO set_reminders (set_id, remind_on, days_before, due_on, items, sent_at)
VALUES ($1, $2::date, $3, $4::date, $5::jsonb, $6)
ON CONFLICT (set_id, remind_on) DO NOTHING`, setID, day, mark.DaysBefore, dateText(due), string(items), s.now())
	if err != nil {
		return c, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return c, err
	}
	if n > int64(zero) {
		c.Email, c.Text = true, true
		c.PrevEmail, c.PrevText = channelResult{Status: chSending}, channelResult{Status: chSending}
		// An earlier day still waiting on a retry gets none: this reminder goes instead.
		if err := settleRetries(ctx, tx, setID, day, true, msgLaterDay); err != nil {
			return c, err
		}
		return c, tx.Commit()
	}
	var claimedAt time.Time
	if err := tx.QueryRowContext(ctx, `
SELECT email_status, email_message, text_status, text_message, sent_at FROM set_reminders
 WHERE set_id = $1 AND remind_on = $2::date FOR UPDATE`, setID, day).Scan(
		&c.PrevEmail.Status, &c.PrevEmail.Message, &c.PrevText.Status, &c.PrevText.Message, &claimedAt); err != nil {
		return c, err
	}
	now := s.now()
	stale := !now.Before(claimedAt.Add(reminderClaimStale()))
	c.Email = c.PrevEmail.Status == chFailed || (c.PrevEmail.Status == chSending && stale)
	c.Text = c.PrevText.Status == chFailed || (c.PrevText.Status == chSending && stale)
	if !c.Email && !c.Text {
		return c, tx.Commit()
	}
	reached := channelReached(c.PrevEmail.Status) || channelReached(c.PrevText.Status)
	if _, err := tx.ExecContext(ctx, `
UPDATE set_reminders
   SET email_status = CASE WHEN $3::boolean THEN 'sending' ELSE email_status END,
       text_status = CASE WHEN $4::boolean THEN 'sending' ELSE text_status END,
       items = CASE WHEN $5::boolean THEN items ELSE $6::jsonb END,
       due_on = CASE WHEN $5::boolean THEN due_on ELSE $7::date END,
       sent_at = $8
 WHERE set_id = $1 AND remind_on = $2::date`, setID, day, c.Email, c.Text, reached, string(items), dateText(due), now); err != nil {
		return c, err
	}
	return c, tx.Commit()
}

// execer runs a statement: the database or a transaction.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// settleRetries records, for each channel of a set's reminder day that waits on a retry,
// that Discovery won't try it again, and why. before picks every day before day instead
// of day itself.
func settleRetries(ctx context.Context, db execer, setID, day string, before bool, why string) error {
	op := "="
	if before {
		op = "<"
	}
	_, err := db.ExecContext(ctx, `
UPDATE set_reminders
   SET email_status = CASE WHEN email_status = 'failed' THEN 'not_sent' ELSE email_status END,
       email_message = CASE WHEN email_status = 'failed' THEN $3::text ELSE email_message END,
       text_status = CASE WHEN text_status = 'failed' THEN 'not_sent' ELSE text_status END,
       text_message = CASE WHEN text_status = 'failed' THEN $3::text ELSE text_message END
 WHERE set_id = $1 AND remind_on `+op+` $2::date AND (email_status = 'failed' OR text_status = 'failed')`, setID, day, why)
	return err
}

// firmName is the firm's name for a reminder's first line, or "" when it can't be read.
func (s *Server) firmName(ctx context.Context) string {
	f, err := s.firm(ctx, "")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(f.Name)
}

// noticeWords is a reminder as the client reads it, in an email and a text.
type noticeWords struct {
	Subject string
	Email   string
	Text    string
}

// dueWords says when the open requests are due: "today, Dec 22, 2026".
func dueWords(due time.Time, daysLeft int) string {
	date := due.Format("January 2, 2006")
	switch {
	case daysLeft <= zero:
		return "today, " + date
	case daysLeft == one:
		return "tomorrow, " + date
	}
	return fmt.Sprintf("%s, in %d days", date, daysLeft)
}

// reminderWords words a reminder. The email lists every open request; the text names
// their numbers. Neither carries a link: the client signs in to the client portal, until
// the core issues a link to the set (CORE-42).
func reminderWords(firm, title string, items []openItem, due time.Time, daysLeft int) noticeWords {
	from := "your lawyer's office"
	if firm != "" {
		from = firm
	}
	n := len(items)
	noun, verb, lead := "questions", "need", "They are"
	if n == one {
		noun, verb, lead = "question", "needs", "It is"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Hello,\n\nThis is a reminder from %s. %d %s in %q still %s your answer. %s due %s.\n\n",
		from, n, noun, title, verb, lead, dueWords(due, daysLeft))
	nums := make([]string, zero, n)
	for _, it := range items {
		fmt.Fprintf(&b, "- Question %s: %s\n", it.Number, it.Text)
		nums = append(nums, it.Number)
	}
	b.WriteString("\nSign in to your client portal to answer. Your answers save as you go.\n")
	text := fmt.Sprintf("Reminder from %s: %d %s in %q still %s your answer (%s). %s due %s. Sign in to your client portal to answer.",
		from, n, noun, title, verb, strings.Join(nums, ", "), lead, dueWords(due, daysLeft))
	return noticeWords{Subject: "Reminder: questions that still need your answer", Email: b.String(), Text: text}
}

// channelResult is how one channel went: a status key and a plain sentence.
type channelResult struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

// emailClient mails a reminder to the matter's client parties through the core, as the
// module (there is no person behind a scheduled reminder).
func (s *Server) emailClient(ctx context.Context, matterID string, contacts []string, words noticeWords) channelResult {
	if len(contacts) == zero {
		return channelResult{Status: chNoClient, Message: "This matter has no client party to email."}
	}
	body := map[string]any{"subject": words.Subject, "text": words.Email, "matter_id": matterID, "to_contact_ids": contacts}
	var out struct {
		Results []struct {
			Status string `json:"status"`
		} `json:"results"`
	}
	if err := s.call(ctx, http.MethodPost, "/api/v1/mail/messages", "", body, &out); err != nil {
		if isStatus(err, http.StatusForbidden) || isCode(err, "scope_denied") {
			return channelResult{Status: "not_allowed", Message: "Discovery isn't allowed to send email. An admin can approve its mail:send permission on the Modules page."}
		}
		s.logf("discovery: reminder email: %v", err)
		return channelResult{Status: chFailed, Message: "The email didn't go. Discovery tries again within the hour."}
	}
	sent := zero
	for _, r := range out.Results {
		if r.Status == chSent || r.Status == chQueued {
			sent++
		}
	}
	if sent == zero {
		return channelResult{Status: chNoAddress, Message: "The client has no email address on file, so no email went."}
	}
	return channelResult{Status: chSent, Message: "Emailed the client."}
}

// textingMissing is what staff read when no texting module is linked.
const textingMissing = "Texting isn't set up. Install the texting module and link it to Discovery for sms.send.v1 on the Modules page."

// Plain words for each sms.send.v1 refusal. Texting keeps the client's consent, opt-out
// and quiet hours; Discovery records what it said.
var smsRefusals = map[string]channelResult{
	"no_consent":         {"no_consent", "The client hasn't agreed to texts, so no text went."},
	"opted_out":          {"opted_out", "The client opted out of texts, so no text went."},
	"no_number":          {"no_number", "The client has no mobile number, or texting has no firm number, so no text went."},
	"not_contact_number": {"no_number", "The number isn't one of the client's saved numbers, so no text went."},
	"texting_off":        {"texting_off", "Texting is turned off, so no text went."},
	"contract_unlinked":  {"not_installed", textingMissing},
	"not_allowed":        {"not_allowed", "Texting can't reach this matter, so no text went."},
}

// textingLinked reports whether a texting provider is linked to Discovery.
func (s *Server) textingLinked(ctx context.Context) (bool, error) {
	var out struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := s.call(ctx, http.MethodGet, "/api/v1/modules/contracts/"+smsContract+"/providers", "", nil, &out); err != nil {
		return false, err
	}
	return len(out.Data) > zero, nil
}

// textClient texts a reminder to the matter's primary client through sms.send.v1 as the
// module, kind reminder. A stable request_id per set and day prevents duplicate texts if
// an abandoned send is retried.
func (s *Server) textClient(ctx context.Context, setID, day, matterID string, contacts []string, body string) channelResult {
	if len(contacts) == zero {
		return channelResult{Status: chNoClient, Message: "This matter has no client party to text."}
	}
	linked, err := s.textingLinked(ctx)
	switch {
	case isStatus(err, http.StatusForbidden) || isCode(err, "scope_denied"):
		return channelResult{Status: "not_allowed", Message: "Discovery isn't allowed to use texting. An admin can approve its contracts:call permission on the Modules page."}
	case err != nil:
		s.logf("discovery: texting providers: %v", err)
		return channelResult{Status: chFailed, Message: "Discovery couldn't reach texting. It tries again within the hour."}
	case !linked:
		return channelResult{Status: "not_installed", Message: textingMissing}
	}
	var out struct {
		OK     *bool  `json:"ok"`
		Status string `json:"status"`
		Result struct {
			Status string `json:"status"`
		} `json:"result"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	reqID := "discovery-reminder-" + setID + "-" + day
	err = s.call(ctx, http.MethodPost, "/api/v1/modules/contracts/"+smsContract+"/send", "",
		map[string]any{
			"request_id": reqID,
			"input":      map[string]any{"contact_id": contacts[zero], "matter_id": matterID, "body": body, "kind": "reminder"},
		}, &out)
	if err == nil {
		if (out.OK != nil && !*out.OK) || (out.Error != nil && out.Error.Code != "") {
			code := ""
			if out.Error != nil {
				code = out.Error.Code
			}
			if code == "quiet_hours" {
				return channelResult{Status: chQueued, Message: "It's quiet hours for texting, so the text goes when they end."}
			}
			if res, ok := smsRefusals[code]; ok {
				return res
			}
			s.logf("discovery: reminder text refused (%s)", code)
			return channelResult{Status: chFailed, Message: "The text didn't go. Discovery tries again within the hour."}
		}
		status := out.Result.Status
		if status == "" {
			status = out.Status
		}
		if status == chQueued {
			return channelResult{Status: chQueued, Message: "Texting took the text and sends it shortly."}
		}
		return channelResult{Status: chSent, Message: "Texted the client."}
	}
	if isCode(err, "quiet_hours") {
		return channelResult{Status: chQueued, Message: "It's quiet hours for texting, so the text goes when they end."}
	}
	for code, res := range smsRefusals {
		if isCode(err, code) {
			return res
		}
	}
	s.logf("discovery: reminder text: %v", err)
	return channelResult{Status: chFailed, Message: "The text didn't go. Discovery tries again within the hour."}
}
