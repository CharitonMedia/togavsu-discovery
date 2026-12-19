package discovery

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseReminderDays(t *testing.T) {
	for in, want := range map[string][]int{
		"7,3,1":       {7, 3, 1},
		"1, 3,7,3":    {7, 3, 1},
		"14;7 2":      {14, 7, 2},
		"x,-2,0":      {0},
		"":            nil,
		"none at all": nil,
	} {
		if got := parseReminderDays(in); !reflect.DeepEqual(got, want) {
			t.Errorf("parseReminderDays(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestReadReminderSettings(t *testing.T) {
	rs := readReminderSettings(nil)
	if !reflect.DeepEqual(rs.Days, []int{7, 3, 1}) || !rs.Email || !rs.Text || !rs.AutoParse {
		t.Fatalf("defaults: %+v", rs)
	}
	rs = readReminderSettings(map[string]string{"reminder_days_before": "", "reminder_channels": "email", "auto_parse_on_tag": "false"})
	if len(rs.Days) != 0 || !rs.DaysSet || !rs.Email || rs.Text || rs.AutoParse {
		t.Fatalf("an empty days list, email only, no automatic starts: %+v", rs)
	}
	if rs = readReminderSettings(map[string]string{"reminder_channels": "Text"}); rs.Email || !rs.Text {
		t.Fatalf("text only: %+v", rs)
	}
	if rs = readReminderSettings(map[string]string{"reminder_channels": "both", "auto_parse_on_tag": "maybe"}); !rs.Email || !rs.Text || !rs.AutoParse {
		t.Fatalf("both, and an unreadable switch keeps the default: %+v", rs)
	}
}

// The reminder for a day goes on that day, a missed day sends one late reminder and not a
// pile, a claimed day never goes again, nothing goes after the due date, and a day before
// the set reached the client is skipped.
func TestDueReminder(t *testing.T) {
	days := []int{7, 3, 1}
	due := day("2026-12-22")
	shared := day("2026-12-01")
	none := map[string]bool{}
	cases := []struct {
		today  string
		sent   map[string]bool
		shared time.Time
		want   int // days before; -1 for none
	}{
		{"2026-12-14", none, shared, -1},
		{"2026-12-15", none, shared, 7},
		{"2026-12-16", map[string]bool{"2026-12-15": true}, shared, -1},
		{"2026-12-16", none, shared, 7},
		{"2026-12-19", map[string]bool{"2026-12-15": true}, shared, 3},
		{"2026-12-20", none, shared, 3},
		{"2026-12-21", map[string]bool{"2026-12-15": true, "2026-12-19": true}, shared, 1},
		{"2026-12-22", none, shared, 1},
		{"2026-12-22", map[string]bool{"2026-12-21": true}, shared, -1},
		{"2026-12-23", none, shared, -1},
		{"2026-12-20", none, day("2026-12-20"), -1},
		{"2026-12-21", none, day("2026-12-20"), 1},
	}
	for _, c := range cases {
		m, ok := dueReminder(days, due, day(c.today), c.shared, c.sent)
		got := -1
		if ok {
			got = m.DaysBefore
			if m.On != due.AddDate(0, 0, -m.DaysBefore) {
				t.Errorf("%s: the reminder's day is %s", c.today, dateText(m.On))
			}
		}
		if got != c.want {
			t.Errorf("today %s, sent %v, shared %s: reminder %d, want %d", c.today, c.sent, dateText(c.shared), got, c.want)
		}
	}
	if _, ok := dueReminder(nil, due, day("2026-12-21"), shared, none); ok {
		t.Error("a reminder went with no reminder days")
	}
	// Day 0 is the due date itself.
	if m, ok := dueReminder([]int{0}, due, due, shared, none); !ok || m.DaysBefore != 0 {
		t.Errorf("due-day reminder: %+v %v", m, ok)
	}
}

func TestNextReminder(t *testing.T) {
	days := []int{7, 3, 1}
	due := day("2026-12-22")
	shared := day("2026-12-01")
	check := func(today string, sent map[string]bool, sharedOn time.Time, wantOn string, wantDays int) {
		t.Helper()
		m, ok := nextReminder(days, due, day(today), sharedOn, sent)
		if wantOn == "" {
			if ok {
				t.Errorf("today %s: next %s, want none", today, dateText(m.On))
			}
			return
		}
		if !ok || dateText(m.On) != wantOn || m.DaysBefore != wantDays {
			t.Errorf("today %s: next %s (%d days before), want %s (%d)", today, dateText(m.On), m.DaysBefore, wantOn, wantDays)
		}
	}
	check("2026-12-10", nil, shared, "2026-12-15", 7)
	check("2026-12-15", nil, shared, "2026-12-15", 7) // today's is waiting for the check
	check("2026-12-15", map[string]bool{"2026-12-15": true}, shared, "2026-12-19", 3)
	check("2026-12-20", map[string]bool{"2026-12-19": true}, shared, "2026-12-21", 1)
	check("2026-12-21", map[string]bool{"2026-12-21": true}, shared, "", 0)
	check("2026-12-20", nil, day("2026-12-20"), "2026-12-21", 1)
}

// "Today" is the firm's day: at 9 PM in Chicago on Dec 18 it is already Dec 19 in UTC, and
// the reminder that goes is the one for the firm's Dec 18.
func TestReminderTodayIsTheFirmsDay(t *testing.T) {
	chicago, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Skip("no time zone data")
	}
	now := time.Date(2026, time.December, 19, 3, 0, 0, 0, time.UTC)
	due := day("2026-12-22")
	shared := day("2026-12-01")
	firm := dateIn(now, chicago)
	if dateText(firm) != "2026-12-18" {
		t.Fatalf("the firm's day: %s", dateText(firm))
	}
	if m, ok := dueReminder([]int{7, 3, 1}, due, firm, shared, map[string]bool{"2026-12-15": true}); ok {
		t.Fatalf("the firm's Dec 18 sent the %d-day reminder", m.DaysBefore)
	}
	if m, ok := dueReminder([]int{7, 3, 1}, due, dateIn(now, time.UTC), shared, map[string]bool{"2026-12-15": true}); !ok || m.DaysBefore != 3 {
		t.Fatalf("UTC's Dec 19 should be the 3-day reminder: %+v %v", m, ok)
	}
	if daysUntil(firm, due) != 4 {
		t.Fatalf("days left on the firm's day: %d", daysUntil(firm, due))
	}
}

func TestReminderWords(t *testing.T) {
	items := []openItem{{Number: "3", Text: "List every business you owned."}, {Number: "5a", Text: "Describe the shipment."}}
	w := reminderWords("Example Law LLC", "First interrogatories", items, day("2026-12-22"), 3)
	for _, want := range []string{"reminder from Example Law LLC", "2 questions", `"First interrogatories"`, "They are due December 22, 2026, in 3 days.",
		"- Question 3: List every business you owned.", "- Question 5a: Describe the shipment.", "client portal"} {
		if !strings.Contains(w.Email, want) {
			t.Errorf("the email lacks %q:\n%s", want, w.Email)
		}
	}
	if !strings.Contains(w.Text, "(3, 5a)") || !strings.Contains(w.Text, "Reminder from Example Law LLC") {
		t.Errorf("the text: %s", w.Text)
	}
	one := reminderWords("", "Requests", items[:1], day("2026-12-22"), 1)
	if !strings.Contains(one.Email, "your lawyer's office. 1 question in \"Requests\" still needs your answer. It is due tomorrow, December 22, 2026.") {
		t.Errorf("one item due tomorrow:\n%s", one.Email)
	}
	if today := reminderWords("", "Requests", items[:1], day("2026-12-22"), 0); !strings.Contains(today.Text, "It is due today, December 22, 2026.") {
		t.Errorf("due today: %s", today.Text)
	}
	for _, s := range []string{w.Email, w.Text, w.Subject, one.Email} {
		checkCopy(t, "reminder", s)
	}
}

func TestScheduleWords(t *testing.T) {
	for _, c := range []struct {
		days     []int
		channels string
		want     string
	}{
		{[]int{7, 3, 1}, channelsBoth, "7, 3 and 1 days before the client due date, by email and text."},
		{[]int{1}, channelsText, "1 day before the client due date, by text."},
		{[]int{5, 2}, channelsEmail, "5 and 2 days before the client due date, by email."},
		{nil, channelsBoth, "The firm's settings name no reminder days."},
	} {
		if got := scheduleWords(c.days, c.channels); got != c.want {
			t.Errorf("scheduleWords(%v, %s) = %q, want %q", c.days, c.channels, got, c.want)
		}
	}
}
