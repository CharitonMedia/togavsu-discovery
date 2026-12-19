package discovery

import (
	"strings"
	"testing"
)

// The set page's type check and the Client tab's reminder card draw into balanced
// markup, with every word following the writing rules.
func TestRemindersPanelsDraw(t *testing.T) {
	base := samplePages(t)["set"]
	pd := base
	d := base.Data.(setPageData)
	d.AutoStart = &autoStartPanel{SetID: "s1",
		Types: []typeChoice{{Key: "interrogatories", Label: "Interrogatories", Help: typeHelp["interrogatories"], Checked: true},
			{Key: "mixed", Label: "Mixed", Help: typeHelp["mixed"]}},
		Confirm: action{Label: "Confirm the type", Kind: "primary", API: "sets/s1/type-check", Return: "/sets/s1"},
		Delete:  &action{Label: "Delete this set", Kind: "danger", API: "sets/s1/auto-start/delete", Return: "/matter?matter_id=m1"}}
	pd.Data = d
	page := drawPage(t, "set", pd)
	checkMarkup(t, "set/autostart", page)
	for _, m := range textRE.FindAllStringSubmatch(page, -1) {
		checkCopy(t, "set/autostart", m[one])
	}
	for _, want := range []string{"Parsed, waiting for review", `action="/m/discovery/api/sets/s1/type-check"`, `name="type" value="interrogatories" checked`,
		`action="/m/discovery/api/sets/s1/auto-start/delete"`, "btn btn-danger", `name="csrf"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the type check lacks %q", want)
		}
	}

	for _, p := range []*reminderPanel{
		{Schedule: scheduleWords([]int{7, 3, 1}, channelsBoth), Next: "Dec 19, 2026",
			Last:   &reminderLast{SentAt: "Dec 15, 2026 at 9:00 AM", Items: 1, Email: "Emailed the client.", Text: textingMissing},
			Toggle: action{Label: "Turn off reminders", API: "sets/s1/reminders", Return: "/sets/s1?tab=client", Fields: map[string]string{"reminders_off": "true"}}},
		{Off: true, OffLine: "Turned off by Jordan Testwell on Dec 18, 2026 at 4:00 PM. No reminders go for this set until someone turns them back on.",
			Schedule: scheduleWords([]int{1}, channelsText), Waiting: []string{"Reminders are turned off for this set."},
			Toggle: action{Label: "Turn reminders back on", API: "sets/s1/reminders", Return: "/sets/s1?tab=client", Fields: map[string]string{"reminders_off": "false"}}},
	} {
		pd := base
		d := base.Data.(setPageData)
		d.Cards, d.Jump, d.Filters = nil, nil, nil
		d.Strip = questionStrip("Client answers", nil, nil, false, true)
		d.Client = &clientPanel{Shared: true, Send: action{Label: "Send to client", API: "sets/s1/share"}, Reminders: p}
		pd.Data = d
		pd.Head.Actions = nil
		page := drawPage(t, "set", pd)
		checkMarkup(t, "set/reminders", page)
		for _, m := range textRE.FindAllStringSubmatch(page, -1) {
			checkCopy(t, "set/reminders", m[one])
		}
		if !strings.Contains(page, `action="/m/discovery/api/sets/s1/reminders"`) || !strings.Contains(page, p.Toggle.Label) || !strings.Contains(page, "Next reminder") {
			t.Errorf("the reminder card lacks its switch or next date (off = %t)", p.Off)
		}
		if p.Off != strings.Contains(page, "Reminders are off for this set") {
			t.Errorf("the reminder card's off notice (off = %t)", p.Off)
		}
	}
}
