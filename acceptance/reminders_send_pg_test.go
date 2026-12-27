package acceptance

import (
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// reminderTexting is a stand-in texting module that provides sms.send.v1, keeps every
// send it gets and answers with a refusal when one is set. It never reaches a phone
// network.
type reminderTexting struct {
	mu      sync.Mutex
	sends   []map[string]any
	ctx     []string
	refusal string // a sms.send.v1 error code to answer with, or ""
}

func (f *reminderTexting) refuse(code string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refusal = code
}

func (f *reminderTexting) got() ([]map[string]any, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.sends...), append([]string(nil), f.ctx...)
}

const reminderTextingID = "texting-stand-in"

const reminderTextingManifest = `id: texting-stand-in
name: Texting stand-in
version: "1.0.0"
author: Chariton Media
homepage: https://github.com/CharitonMedia/togavsu-discovery
license: Same as Togavsu
price: Free
container:
  image: ghcr.io/charitonmedia/togavsu-texting-stand-in
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  port: 8080
permissions:
  - scope: contracts:provide
    reason: Synthetic texting provider for the Discovery acceptance suite.
provides:
  - contract: sms.send.v1
    operations:
      - name: send
        path: /send
`

// installReminderTexting serves, installs and links the stand-in texting module to
// Discovery for sms.send.v1.
func (k *kit) installReminderTexting() *reminderTexting {
	k.t.Helper()
	f := &reminderTexting{}
	k.Serve(reminderTextingID, func(m coretest.Module) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			if err := modulekit.VerifyWebhookHeaders(m.WebhookSecret, r.Header, raw, time.Now(), 0); err != nil || r.URL.Path != "/send" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			send := body
			if in, ok := body["input"].(map[string]any); ok {
				send = in
			}
			f.mu.Lock()
			f.sends = append(f.sends, send)
			f.ctx = append(f.ctx, r.Header.Get(modulekit.ContextHeader))
			refusal := f.refusal
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if refusal != "" {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(`{"code":"` + refusal + `","message":"Synthetic refusal","message_id":"synthetic-text-q","send_at":"2026-12-20T14:00:00Z"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":"synthetic-text-1","status":"sent"}}`))
		})
	})
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		k.t.Fatal(err)
	}
	signed, err := modulekit.Build(priv, map[string][]byte{modulekit.ManifestFile: []byte(reminderTextingManifest)})
	if err != nil {
		k.t.Fatal(err)
	}
	k.TrustKey("Texting stand-in key", pub)
	k.Install(signed)
	k.ApproveAll(reminderTextingID)
	k.Admin.Must(http.StatusCreated, "POST", "/api/v1/modules/contract-links", map[string]any{"contract": "sms.send.v1", "provider_id": reminderTextingID, "consumer_id": "discovery"})
	return f
}

type channelJSON struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

type reminderStateJSON struct {
	RemindersOff   bool     `json:"reminders_off"`
	TurnedOffBy    string   `json:"turned_off_by"`
	Today          string   `json:"today"`
	ClientDue      string   `json:"client_due"`
	OpenItems      int      `json:"open_items"`
	NextOn         string   `json:"next_on"`
	NextDaysBefore *int     `json:"next_days_before"`
	Waiting        []string `json:"waiting"`
	Sent           []struct {
		RemindOn   string `json:"remind_on"`
		DaysBefore int    `json:"days_before"`
		Items      []struct {
			Number string `json:"number"`
		} `json:"items"`
		Email channelJSON `json:"email"`
		Text  channelJSON `json:"text"`
	} `json:"sent"`
}

type reminderRunJSON struct {
	Ran  bool `json:"ran"`
	Sent []struct {
		SetID      string      `json:"set_id"`
		RemindOn   string      `json:"remind_on"`
		DaysBefore int         `json:"days_before"`
		Items      int         `json:"items"`
		Email      channelJSON `json:"email"`
		Text       channelJSON `json:"text"`
	} `json:"sent"`
}

func (k *kit) reminderState(matter, setID string) reminderStateJSON {
	k.t.Helper()
	var st reminderStateJSON
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID+"/reminders", matter, nil), http.StatusOK), &st)
	return st
}

// clientDueIn moves a set's client due date to days after the firm's today. The date
// is often past the firm deadline (the reminders run before the client's date), so the
// change acknowledges the late override and records a reason (C02).
func (k *kit) clientDueIn(matter, setID string, days int) string {
	k.t.Helper()
	today, err := time.Parse(time.DateOnly, k.reminderState(matter, setID).Today)
	if err != nil {
		k.t.Fatal(err)
	}
	due := iso(today.AddDate(0, 0, days))
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/deadlines/override", matter, map[string]any{
		"which": "client", "due_on": due, "acknowledge": true, "reason": "Reminder testing moves the client date."}), http.StatusOK)
	return due
}

func (k *kit) runReminders(matter string) reminderRunJSON {
	k.t.Helper()
	var run reminderRunJSON
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/reminders/run", matter, nil), http.StatusOK), &run)
	if !run.Ran {
		k.t.Fatal("the reminder check didn't run")
	}
	return run
}

// sentFor is the reminder a run sent for one set, if any.
func (r reminderRunJSON) sentFor(setID string) (int, channelJSON, channelJSON, bool) {
	for _, s := range r.Sent {
		if s.SetID == setID {
			return s.Items, s.Email, s.Text, true
		}
	}
	return 0, channelJSON{}, channelJSON{}, false
}

func (k *kit) answer(matter, setID, qid string) {
	k.t.Helper()
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{"answer": "Synthetic answer for Testcounty"}), http.StatusOK)
}

// MOD-DSC-24 (reminders) A reminder lists only the open requests, leaves out requests the
// firm objected to, goes by email and by text, and never goes twice for the same day.
// Without texting it says so; texting's refusals are recorded.
func TestMODDSC24RemindersListOpenItemsOnce(t *testing.T) {
	k := installed(t)
	matter, setID, first := k.readyRogSet()
	ids := k.questionIDs(matter, setID)
	k.shareWithClient(matter, setID)
	k.answer(matter, setID, first)
	// The firm objects to the second request: that one is the firm's to handle.
	k.want(k.do(coretest.Attorney, "PATCH", "/api/sets/"+setID+"/questions/"+ids[1]+"/review", matter, map[string]any{"objection_text": "Overly broad."}), http.StatusOK)
	numbers := map[string]string{}
	for _, q := range k.getSet(coretest.Staff, matter, setID)["questions"].([]any) {
		numbers[str(q.(map[string]any)["id"])] = str(q.(map[string]any)["number"])
	}

	k.clientDueIn(matter, setID, 3)
	st := k.reminderState(matter, setID)
	if st.NextOn != st.Today || st.NextDaysBefore == nil || *st.NextDaysBefore != 3 || len(st.Waiting) != 0 {
		t.Fatalf("before the check: %+v", st)
	}
	if st.OpenItems != len(ids)-2 {
		t.Fatalf("open items %d, want %d", st.OpenItems, len(ids)-2)
	}

	// Without texting: the email goes, the text says what to install.
	run := k.runReminders(matter)
	items, email, text, ok := run.sentFor(setID)
	if !ok {
		t.Fatalf("no reminder went: %+v", run)
	}
	if items != len(ids)-2 || email.Status != "sent" || text.Status != "not_installed" || !strings.Contains(text.Message, "Install the texting module") {
		t.Fatalf("the reminder: %d items, email %+v, text %+v", items, email, text)
	}
	k.DeliverMail()
	mails := k.Mail.To("cleo@client.example")
	if len(mails) == 0 {
		t.Fatal("no email reached the client")
	}
	mail := mails[len(mails)-1].Data
	if strings.Contains(mail, "Question "+numbers[first]+":") || strings.Contains(mail, "Question "+numbers[ids[1]]+":") || !strings.Contains(mail, "Question "+numbers[ids[2]]+":") {
		t.Errorf("the email doesn't list only the open requests:\n%s", mail)
	}
	if !strings.Contains(mail, "in 3 days") {
		t.Errorf("the email doesn't say when they're due:\n%s", mail)
	}

	// The same day again: nothing.
	before := len(k.Mail.To("cleo@client.example"))
	run = k.runReminders(matter)
	if _, _, _, ok := run.sentFor(setID); ok {
		t.Fatal("the reminder went twice on one day")
	}
	k.DeliverMail()
	if len(k.Mail.To("cleo@client.example")) != before {
		t.Fatal("a second email went on the same day")
	}
	// Moving the due date doesn't send another one today either: the day is the key.
	k.clientDueIn(matter, setID, 1)
	if _, _, _, ok := k.runReminders(matter).sentFor(setID); ok {
		t.Fatal("a second reminder went on the same day after the due date moved")
	}
	if n := k.modQuery(`SELECT COUNT(*) FROM set_reminders WHERE set_id = $1`, setID); n != 1 {
		t.Fatalf("%d reminders logged", n)
	}
	st = k.reminderState(matter, setID)
	if len(st.Sent) != 1 || st.Sent[0].Email.Status != "sent" || len(st.Sent[0].Items) != len(ids)-2 {
		t.Fatalf("the reminder log: %+v", st.Sent)
	}
	// The Client tab shows the card: the schedule, the last reminder and the switch.
	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"?tab=client", matter, nil), http.StatusOK).Body
	for _, want := range []string{"Reminders", "7, 3 and 1 days before the client due date, by email and text.", "Emailed the client.", "Texting isn&#39;t set up", "Turn off reminders"} {
		if !strings.Contains(page, want) {
			t.Errorf("the Client tab lacks %q", want)
		}
	}

	// With texting linked: the text goes through sms.send.v1 as a reminder, as the module.
	f := k.installReminderTexting()
	_, second, _ := k.readyRogSet()
	k.shareWithClient(matter, second)
	k.clientDueIn(matter, second, 7)
	k.setModuleSettings(map[string]string{"reminder_channels": "text"})
	mailBefore := len(k.Mail.Messages())
	_, email, text, ok = k.runReminders(matter).sentFor(second)
	if !ok || text.Status != "sent" || email.Status != "not_sent" {
		t.Fatalf("text-only reminder: email %+v, text %+v", email, text)
	}
	k.DeliverMail()
	if len(k.Mail.Messages()) != mailBefore {
		t.Error("a text-only reminder emailed")
	}
	sends, ctxs := f.got()
	if len(sends) != 1 {
		t.Fatalf("texting got %d sends", len(sends))
	}
	if sends[0]["kind"] != "reminder" || sends[0]["contact_id"] != k.ClientContact || sends[0]["matter_id"] != matter {
		t.Errorf("the send: %v", sends[0])
	}
	if body := str(sends[0]["body"]); !strings.Contains(body, "still need your answer") || !strings.Contains(body, "in 7 days") {
		t.Errorf("the text: %s", body)
	}
	if ctxs[0] != "" {
		t.Error("a scheduled reminder carried a person's context")
	}

	// Texting's refusals are kept, in plain words: quiet hours queue the text, an opt-out
	// sends nothing.
	k.setModuleSettings(map[string]string{"reminder_channels": "both"})
	for code, want := range map[string]string{"quiet_hours": "queued", "opted_out": "opted_out"} {
		_, set, _ := k.readyRogSet()
		k.shareWithClient(matter, set)
		k.clientDueIn(matter, set, 3)
		f.refuse(code)
		_, email, text, ok := k.runReminders(matter).sentFor(set)
		if !ok || text.Status != want || email.Status != "sent" {
			t.Fatalf("texting refused with %s: email %+v, text %+v", code, email, text)
		}
		if st := k.reminderState(matter, set); len(st.Sent) != 1 || st.Sent[0].Text.Status != want || st.Sent[0].Text.Message == "" {
			t.Fatalf("the refusal wasn't recorded: %+v", st.Sent)
		}
	}
}

// Reminders go only to a set that is shared, not submitted, with something open and
// reminders on, and never for a reminder day that came before the set reached the client.
func TestMODDSC24RemindersOnlyWhenTheyShould(t *testing.T) {
	k := installed(t)
	matter := k.Open
	waitingFor := func(setID, word string) {
		t.Helper()
		st := k.reminderState(matter, setID)
		for _, w := range st.Waiting {
			if strings.Contains(w, word) {
				return
			}
		}
		t.Errorf("set %s: the reminder state doesn't say %q: %+v", setID, word, st.Waiting)
	}

	_, notShared, _ := k.readyRogSet()
	k.clientDueIn(matter, notShared, 3)

	_, off, _ := k.readyRogSet()
	k.shareWithClient(matter, off)
	k.clientDueIn(matter, off, 3)
	var st reminderStateJSON
	k.decode(k.want(k.do(coretest.Staff, "POST", "/api/sets/"+off+"/reminders", matter, map[string]any{"reminders_off": true}), http.StatusOK), &st)
	if !st.RemindersOff || st.TurnedOffBy != k.Staff.ID {
		t.Fatalf("the switch: %+v", st)
	}

	_, submitted, q := k.readyRogSet()
	k.shareWithClient(matter, submitted)
	k.answer(matter, submitted, q)
	k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+submitted+"/submit", matter, nil), http.StatusOK)
	k.clientDueIn(matter, submitted, 3)

	_, answered, _ := k.readyRogSet()
	k.shareWithClient(matter, answered)
	for _, id := range k.questionIDs(matter, answered) {
		k.answer(matter, answered, id)
	}
	k.clientDueIn(matter, answered, 3)

	// Shared two days before the due date: the 3-day reminder's day came before the set
	// reached the client, so the first reminder is the 1-day one.
	_, late, _ := k.readyRogSet()
	k.shareWithClient(matter, late)
	k.clientDueIn(matter, late, 2)

	run := k.runReminders(matter)
	for name, id := range map[string]string{"not shared": notShared, "reminders off": off, "submitted": submitted, "nothing open": answered, "shared late": late} {
		if _, _, _, ok := run.sentFor(id); ok {
			t.Errorf("a reminder went for the %s set", name)
		}
	}
	if n := k.modQuery(`SELECT COUNT(*) FROM set_reminders`); n != 0 {
		t.Fatalf("%d reminders logged", n)
	}
	waitingFor(notShared, "once the set is sent to the client")
	waitingFor(off, "turned off")
	waitingFor(submitted, "submitted")
	waitingFor(answered, "Nothing is open")
	lateState := k.reminderState(matter, late)
	if lateState.NextDaysBefore == nil || *lateState.NextDaysBefore != 1 || lateState.NextOn == lateState.Today {
		t.Errorf("the late set's next reminder: %+v", lateState)
	}
	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+off+"?tab=client", matter, nil), http.StatusOK).Body
	if !strings.Contains(page, "Reminders are off for this set") || !strings.Contains(page, "Turn reminders back on") {
		t.Error("the Client tab doesn't show reminders are off")
	}

	// Turned back on, the reminder goes; with the reminder days setting empty, none do.
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+off+"/reminders", matter, map[string]any{"reminders_off": false}), http.StatusOK)
	k.setModuleSettings(map[string]string{"reminder_days_before": ""})
	if _, _, _, ok := k.runReminders(matter).sentFor(off); ok {
		t.Fatal("a reminder went with no reminder days set")
	}
	waitingFor(off, "names no days")
	k.setModuleSettings(map[string]string{"reminder_days_before": "7,3,1"})
	if _, email, _, ok := k.runReminders(matter).sentFor(off); !ok || email.Status != "sent" {
		t.Fatalf("the reminder didn't go once turned back on: %+v", email)
	}
	// The form on the Client tab turns them off as well.
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+off+"/reminders", matter, url.Values{"reminders_off": {"true"}}), http.StatusOK)
	if !k.reminderState(matter, off).RemindersOff {
		t.Fatal("the switch didn't turn reminders off")
	}
}

// A channel that fails is sent again on the next check of the day, alone: the email that
// went never goes a second time, and once the text goes the day is done.
func TestMODDSC24ReminderRetriesOnlyTheFailedChannel(t *testing.T) {
	k := installed(t)
	f := k.installReminderTexting()
	matter, setID, _ := k.readyRogSet()
	k.shareWithClient(matter, setID)
	k.clientDueIn(matter, setID, 3)

	// Texting can't be reached: the email goes, the text fails and says it tries again.
	f.refuse("synthetic_outage")
	_, email, text, ok := k.runReminders(matter).sentFor(setID)
	if !ok || email.Status != "sent" || text.Status != "failed" || !strings.Contains(text.Message, "tries again") {
		t.Fatalf("first check: email %+v, text %+v", email, text)
	}
	k.DeliverMail()
	mails := len(k.Mail.To("cleo@client.example"))
	if st := k.reminderState(matter, setID); st.NextOn != st.Today {
		t.Fatalf("the failed text isn't waiting for the next check: %+v", st)
	}

	// Still down: only the text is tried again.
	k.runReminders(matter)
	k.DeliverMail()
	if n := len(k.Mail.To("cleo@client.example")); n != mails {
		t.Fatalf("the email went again on a retry: %d emails, want %d", n, mails)
	}
	if sends, _ := f.got(); len(sends) != 2 {
		t.Fatalf("texting got %d sends, want 2", len(sends))
	}

	// Texting is back: the text goes and the email still doesn't.
	f.refuse("")
	_, email, text, ok = k.runReminders(matter).sentFor(setID)
	if !ok || text.Status != "sent" || email.Status != "sent" {
		t.Fatalf("the retry that worked: email %+v, text %+v", email, text)
	}
	k.DeliverMail()
	if n := len(k.Mail.To("cleo@client.example")); n != mails {
		t.Fatalf("the email went again when the text went: %d emails, want %d", n, mails)
	}

	// The day is done: nothing more goes.
	if _, _, _, ok := k.runReminders(matter).sentFor(setID); ok {
		t.Fatal("a reminder went after both channels went")
	}
	if sends, _ := f.got(); len(sends) != 3 {
		t.Fatalf("texting got %d sends, want 3", len(sends))
	}
	st := k.reminderState(matter, setID)
	if len(st.Sent) != 1 || st.Sent[0].Email.Status != "sent" || st.Sent[0].Text.Status != "sent" || st.NextOn == st.Today {
		t.Fatalf("the reminder log: %+v", st)
	}
}
