package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Reminder status on a set's Client tab, with an endpoint for each part: where the set
// stands, the next reminder, how the last one went, and the switch that turns reminders
// off for the set.

// reminderLog is one reminder that went, as the endpoints answer it.
type reminderLog struct {
	RemindOn   string        `json:"remind_on"`
	DaysBefore int           `json:"days_before"`
	DueOn      string        `json:"due_on"`
	SentAt     time.Time     `json:"sent_at"`
	Items      []openItem    `json:"items"`
	Email      channelResult `json:"email"`
	Text       channelResult `json:"text"`
}

// reminderState is a set's reminders.
type reminderState struct {
	SetID          string        `json:"set_id"`
	RemindersOff   bool          `json:"reminders_off"`
	TurnedOffBy    string        `json:"turned_off_by,omitempty"`
	TurnedOffAt    *time.Time    `json:"turned_off_at,omitempty"`
	DaysBefore     []int         `json:"days_before"`
	Channels       string        `json:"channels"`
	ClientDue      string        `json:"client_due,omitempty"`
	Today          string        `json:"today"`
	OpenItems      int           `json:"open_items"`
	NextOn         string        `json:"next_on,omitempty"`
	NextDaysBefore *int          `json:"next_days_before,omitempty"`
	Waiting        []string      `json:"waiting"`
	Sent           []reminderLog `json:"sent"`
}

// channelsWord names the channels setting the way people say it.
func channelsWord(rs reminderSettings) string {
	switch {
	case rs.Email && rs.Text:
		return channelsBoth
	case rs.Email:
		return channelsEmail
	case rs.Text:
		return channelsText
	}
	return "none"
}

// reminderStateFor reads a set's reminders.
func (s *Server) reminderStateFor(ctx context.Context, set setRow, tok string) (reminderState, error) {
	rs := s.reminderSettingsNow(ctx)
	loc := s.firmLocation(ctx, tok)
	today := dateIn(s.now(), loc)
	st := reminderState{SetID: set.ID, DaysBefore: rs.Days, Channels: channelsWord(rs), Today: dateText(today),
		Waiting: []string{}, Sent: []reminderLog{}}
	if st.DaysBefore == nil {
		st.DaysBefore = []int{}
	}
	plan, err := s.reminderPlanFor(ctx, set, rs, loc)
	if err != nil {
		return st, err
	}
	st.ClientDue = dateText(plan.Due)
	st.Waiting = append(st.Waiting, plan.Waiting...)
	var by sql.NullString
	var at sql.NullTime
	if err := s.c.DB.QueryRowContext(ctx, `SELECT reminders_off, reminders_off_by, reminders_off_at FROM sets WHERE id = $1`, set.ID).Scan(&st.RemindersOff, &by, &at); err != nil {
		return st, err
	}
	if st.RemindersOff {
		st.TurnedOffBy = by.String
		if at.Valid {
			st.TurnedOffAt = &at.Time
		}
	}
	items, err := s.reminderItems(ctx, set)
	if err != nil {
		return st, err
	}
	st.OpenItems = len(items)
	if len(items) == zero && len(plan.Waiting) == zero {
		st.Waiting = append(st.Waiting, "Nothing is open for the client, so no reminder goes.")
	}
	if len(st.Waiting) == zero {
		if m, ok := nextReminder(rs.Days, plan.Due, today, plan.Shared, plan.Sent); ok {
			st.NextOn = dateText(m.On)
			d := m.DaysBefore
			st.NextDaysBefore = &d
		} else {
			st.Waiting = append(st.Waiting, "No reminder days are left before the client due date.")
		}
	}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT remind_on, days_before, due_on, sent_at, items, email_status, email_message, text_status, text_message
  FROM set_reminders WHERE set_id = $1 ORDER BY sent_at DESC, remind_on DESC`, set.ID)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var l reminderLog
		var on, due time.Time
		var raw []byte
		if err := rows.Scan(&on, &l.DaysBefore, &due, &l.SentAt, &raw, &l.Email.Status, &l.Email.Message, &l.Text.Status, &l.Text.Message); err != nil {
			return st, err
		}
		l.RemindOn, l.DueOn = on.Format(time.DateOnly), due.Format(time.DateOnly)
		l.Items = []openItem{}
		_ = json.Unmarshal(raw, &l.Items)
		st.Sent = append(st.Sent, l)
	}
	return st, rows.Err()
}

func (s *Server) getSetReminders(w http.ResponseWriter, r *http.Request, v viewer) {
	set, err := s.requireSet(r.Context(), v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	st, err := s.reminderStateFor(r.Context(), set, v.Token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// remindersSwitchInput is the body setSetReminders reads.
type remindersSwitchInput struct {
	RemindersOff bool `json:"reminders_off"`
}

// setSetReminders turns reminders off or back on for one set. Anyone at the firm can.
func (s *Server) setSetReminders(w http.ResponseWriter, r *http.Request, v viewer) {
	var in remindersSwitchInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	now := s.now()
	var by, at any
	if in.RemindersOff {
		by, at = v.UserID, now
	}
	if _, err := s.c.DB.ExecContext(ctx, `UPDATE sets SET reminders_off = $2, reminders_off_by = $3, reminders_off_at = $4, updated_at = $5 WHERE id = $1`,
		set.ID, in.RemindersOff, by, at, now); err != nil {
		s.fail(w, r, err)
		return
	}
	st, err := s.reminderStateFor(ctx, set, v.Token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, st)
}

// runRemindersNow runs the reminder check now for matters the viewer can see. A
// reminder already sent for today never goes again.
func (s *Server) runRemindersNow(w http.ResponseWriter, r *http.Request, v viewer) {
	run, err := s.runRemindersFor(r.Context(), v.Token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, run)
}

// reminderPanel is the Client tab's reminder card.
type reminderPanel struct {
	Off      bool
	OffLine  string // who turned them off and when
	Schedule string // "7, 3 and 1 days before the client due date, by email and text"
	Next     string
	Waiting  []string
	Last     *reminderLast
	Count    int
	Toggle   action
}

// reminderLast is the newest reminder as the card reads it.
type reminderLast struct {
	SentAt string
	Items  int
	Email  string
	Text   string
}

// dayList is "7, 3 and 1".
func dayList(days []int) string {
	words := make([]string, zero, len(days))
	for _, d := range days {
		words = append(words, strconv.Itoa(d))
	}
	switch len(words) {
	case zero:
		return ""
	case one:
		return words[zero]
	}
	return strings.Join(words[:len(words)-one], ", ") + " and " + words[len(words)-one]
}

// scheduleWords says when reminders go and how.
func scheduleWords(days []int, channels string) string {
	if len(days) == zero {
		return "The firm's settings name no reminder days."
	}
	how := map[string]string{channelsBoth: "by email and text", channelsEmail: "by email", channelsText: "by text"}[channels]
	if how == "" {
		how = "by neither email nor text"
	}
	unit := "days"
	if len(days) == one && days[zero] == one {
		unit = "day"
	}
	return fmt.Sprintf("%s %s before the client due date, %s.", dayList(days), unit, how)
}

// reminderPanelFor builds the card, or nil for a set with no client side.
func (s *Server) reminderPanelFor(ctx context.Context, set setRow, tok string) *reminderPanel {
	if set.Direction != "requests_received" {
		return nil
	}
	st, err := s.reminderStateFor(ctx, set, tok)
	if err != nil {
		s.logf("discovery: reminder panel for %s: %v", set.ID, err)
		return nil
	}
	loc := s.firmLocation(ctx, tok)
	p := &reminderPanel{Off: st.RemindersOff, Schedule: scheduleWords(st.DaysBefore, st.Channels), Waiting: st.Waiting, Count: len(st.Sent),
		Toggle: action{Label: "Turn off reminders", API: "sets/" + set.ID + "/reminders", Return: "/sets/" + set.ID + "?tab=client",
			Fields: map[string]string{"reminders_off": "true"}}}
	if st.RemindersOff {
		p.Toggle.Label, p.Toggle.Fields["reminders_off"] = "Turn reminders back on", "false"
		p.OffLine = "No reminders go for this set until someone turns them back on."
		if st.TurnedOffBy != "" && st.TurnedOffAt != nil {
			names := s.setupUserNames(ctx, tok, []string{st.TurnedOffBy})
			p.OffLine = "Turned off by " + strings.Join(names, ", ") + " on " + st.TurnedOffAt.In(loc).Format("Jan 2, 2006 at 3:04 PM") + ". " + p.OffLine
		}
	}
	if st.NextOn != "" {
		next := newDeadline(st.NextOn, s.firmNow(ctx, tok))
		p.Next = next.Text
		if next.DueToday {
			p.Next = "Today, at the next hourly check"
		}
	}
	if len(st.Sent) > zero {
		l := st.Sent[zero]
		p.Last = &reminderLast{SentAt: l.SentAt.In(loc).Format("Jan 2, 2006 at 3:04 PM"), Items: len(l.Items),
			Email: l.Email.Message, Text: l.Text.Message}
	}
	return p
}
