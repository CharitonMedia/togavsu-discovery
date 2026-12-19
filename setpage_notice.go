package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The outstanding items notice (slice B, PRD-2 section 5): one button builds the list
// of what's still open on a set and sends it to the client with the link, by email
// through the core's module mail and by text through the texting module's sms.send.v1
// contract. Reminders (slice L) reuse openItems and openItemsFor.

// smsContract is the texting module's send contract.
const smsContract = "sms.send.v1"

// Columns other slices add. Discovery reads each only once it exists, so this slice
// builds before them: slice D marks a request not applicable, slice A gives a set the
// client's due date.
const (
	notApplicableColumn = "not_applicable"
	clientDueColumn     = "client_due_date"
)

// itemAnswer is what the open-items check reads for one request.
type itemAnswer struct {
	Q             questionRow
	Files         int
	NotApplicable bool
}

// openItem is one request still waiting on the client.
type openItem struct {
	QuestionID string `json:"question_id"`
	Number     string `json:"number"`
	Type       string `json:"item_type"`
	Text       string `json:"text"`
}

// openItems is every request the client hasn't answered: no answer text, no file, and
// not marked not applicable. It keeps the set's order.
func openItems(items []itemAnswer) []openItem {
	out := []openItem{}
	for _, it := range items {
		if it.NotApplicable || strings.TrimSpace(it.Q.ClientAnswer) != "" || it.Files > zero {
			continue
		}
		text := it.Q.PlainText
		if strings.TrimSpace(text) == "" {
			text = it.Q.ExactText
		}
		out = append(out, openItem{QuestionID: it.Q.ID, Number: it.Q.Number, Type: it.Q.ItemType, Text: shortLine(text)})
	}
	return out
}

// shortLine is text on one line, cut at plainTextMax characters.
func shortLine(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > plainTextMax {
		return string(r[:plainTextEllipsis]) + "..."
	}
	return text
}

// hasColumn reports whether a column exists in the module's schema.
func (s *Server) hasColumn(ctx context.Context, table, column string) (bool, error) {
	var ok bool
	err := s.c.DB.QueryRowContext(ctx, `
SELECT EXISTS (SELECT 1 FROM information_schema.columns
                WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2)`, table, column).Scan(&ok)
	return ok, err
}

// openItemsFor reads a set's requests and returns the open ones.
func (s *Server) openItemsFor(ctx context.Context, setID string) ([]openItem, error) {
	na, err := s.hasColumn(ctx, "questions", notApplicableColumn)
	if err != nil {
		return nil, err
	}
	naExpr := "false"
	if na {
		naExpr = "COALESCE(" + notApplicableColumn + ", false)"
	}
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT id, number, item_type, exact_text, plain_text, client_answer,
       jsonb_array_length(COALESCE(client_answer_files, '[]'::jsonb)), `+naExpr+`
  FROM questions WHERE set_id = $1 ORDER BY sort_order, number`, setID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []itemAnswer
	for rows.Next() {
		var it itemAnswer
		if err := rows.Scan(&it.Q.ID, &it.Q.Number, &it.Q.ItemType, &it.Q.ExactText, &it.Q.PlainText, &it.Q.ClientAnswer, &it.Files, &it.NotApplicable); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return openItems(items), nil
}

// clientDueDate is the set's client due date (YYYY-MM-DD) once slice A stores it, and
// "" until then or when the set has none.
func (s *Server) clientDueDate(ctx context.Context, setID string) (string, error) {
	ok, err := s.hasColumn(ctx, "sets", clientDueColumn)
	if err != nil || !ok {
		return "", err
	}
	var d sql.NullTime
	if err := s.c.DB.QueryRowContext(ctx, `SELECT `+clientDueColumn+` FROM sets WHERE id = $1`, setID).Scan(&d); err != nil {
		return "", err
	}
	if !d.Valid {
		return "", nil
	}
	return d.Time.Format(time.DateOnly), nil
}

// noticeWords is the notice as the client reads it, in an email and a text.
type noticeWords struct {
	Subject string
	Email   string
	Text    string
}

// buildNotice words the notice. due is the client's due date as people read it, or "".
// The email lists every open request; the text names their numbers. Neither carries the
// link's address: the core's mail adds it below the email, and the text sends the
// client to the portal until texting can get a discovery portal address (core change C2).
func buildNotice(title string, items []openItem, due string) noticeWords {
	var b strings.Builder
	n := len(items)
	noun := "questions"
	if n == one {
		noun = "question"
	}
	fmt.Fprintf(&b, "Hello,\n\n%d %s in %q still need your answer:\n\n", n, noun, title)
	nums := make([]string, zero, n)
	for _, it := range items {
		fmt.Fprintf(&b, "- Question %s: %s\n", it.Number, it.Text)
		nums = append(nums, it.Number)
	}
	if due != "" {
		fmt.Fprintf(&b, "\nPlease answer them by %s.", due)
	}
	b.WriteString("\nSign in to your client portal to answer them. Your answers save as you go.\n")
	text := fmt.Sprintf("%d %s in %q still need your answer (%s).", n, noun, title, strings.Join(nums, ", "))
	if due != "" {
		text += " Please answer them by " + due + "."
	}
	text += " Sign in to your client portal to answer them."
	return noticeWords{Subject: "Questions that still need your answer", Email: b.String(), Text: text}
}

// channelResult is how one channel went: a status key and a plain sentence.
type channelResult struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

// noticeResult is the answer to sendOpenItemsNotice.
type noticeResult struct {
	Items []openItem    `json:"items"`
	Email channelResult `json:"email"`
	Text  channelResult `json:"text"`
}

type noticeInput struct {
	Channels []string `json:"channels"` // email, text; empty sends both
}

func (s *Server) listOpenItems(w http.ResponseWriter, r *http.Request, v viewer) {
	set, err := s.clientSet(r.Context(), v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items, err := s.openItemsFor(r.Context(), set.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
}

func (s *Server) sendOpenItemsNotice(w http.ResponseWriter, r *http.Request, v viewer) {
	var in noticeInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	set, err := s.clientSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !set.SharedAt.Valid {
		s.fail(w, r, conflict("send the set to the client first"))
		return
	}
	email, text := len(in.Channels) == zero, len(in.Channels) == zero
	for _, c := range in.Channels {
		switch c {
		case "email":
			email = true
		case "text":
			text = true
		default:
			s.fail(w, r, unprocessable("channels are email and text", nil))
			return
		}
	}
	items, err := s.openItemsFor(ctx, set.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res := noticeResult{Items: items, Email: channelResult{Status: "not_sent", Message: "Email wasn't asked for."},
		Text: channelResult{Status: "not_sent", Message: "A text wasn't asked for."}}
	if len(items) == zero {
		res.Email = channelResult{Status: "nothing_open", Message: "Every question has an answer, so nothing was sent."}
		res.Text = res.Email
		doneWithMessage(r, res.Email.Message)
		s.done(w, r, http.StatusOK, res)
		return
	}
	due := ""
	if d, err := s.clientDueDate(ctx, set.ID); err != nil {
		s.fail(w, r, err)
		return
	} else if d != "" {
		due = newDeadline(d, s.firmNow(ctx, v.Token)).Text
	}
	words := buildNotice(set.Title, items, due)
	contacts, err := s.clientContacts(ctx, v.Token, set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	link, err := s.linkStatus(ctx, set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	linkPath := ""
	if link.State == linkActive {
		linkPath = link.LinkPath
	}
	if email {
		res.Email = s.emailNotice(ctx, v.Token, set.MatterID, contacts, words, linkPath)
	}
	if text {
		res.Text = s.textNotice(ctx, v.Token, set.MatterID, contacts, words.Text)
	}
	raw, _ := json.Marshal(items)
	if _, err := s.c.DB.ExecContext(ctx, `
INSERT INTO set_notices (id, set_id, items, email_status, text_status, sent_by, sent_at) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		s.id(), set.ID, raw, res.Email.Status, res.Text.Status, v.UserID, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	doneWithMessage(r, res.Email.Message+" "+res.Text.Message)
	s.done(w, r, http.StatusOK, res)
}

// doneWithMessage puts a line on the page a form returns to (?message=), so the person
// sees how a send went. A JSON call is left alone.
func doneWithMessage(r *http.Request, msg string) {
	ret := wantsPage(r)
	if ret == "" {
		return
	}
	u, err := url.Parse(ret)
	if err != nil {
		return
	}
	q := u.Query()
	q.Set("message", msg)
	u.RawQuery = q.Encode()
	r.Form.Set("_return", u.String())
}

// emailNotice mails the notice to the matter's client parties through the core.
func (s *Server) emailNotice(ctx context.Context, tok, matterID string, contacts []string, words noticeWords, linkPath string) channelResult {
	if len(contacts) == zero {
		return channelResult{Status: "no_client", Message: "This matter has no client party to email."}
	}
	body := map[string]any{"subject": words.Subject, "text": words.Email, "matter_id": matterID, "to_contact_ids": contacts}
	if linkPath != "" {
		body["link_path"] = linkPath
	}
	var out struct {
		Results []struct {
			Status string `json:"status"`
		} `json:"results"`
	}
	if err := s.call(ctx, http.MethodPost, "/api/v1/mail/messages", tok, body, &out); err != nil {
		if isStatus(err, http.StatusForbidden) {
			return channelResult{Status: "not_allowed", Message: "Discovery isn't allowed to send email. An admin can approve its mail:send permission on the Modules page."}
		}
		s.logf("discovery: notice email: %v", err)
		return channelResult{Status: "failed", Message: "The email didn't go. Try again in a minute."}
	}
	sent := zero
	for _, r := range out.Results {
		if r.Status == "sent" || r.Status == "queued" {
			sent++
		}
	}
	if sent == zero {
		return channelResult{Status: "no_address", Message: "The client has no email address on file, so no email went."}
	}
	return channelResult{Status: "sent", Message: "Emailed the client."}
}

// Plain words for each sms.send.v1 refusal.
var smsRefusals = map[string]channelResult{
	"no_consent":         {"no_consent", "The client hasn't agreed to texts, so no text went."},
	"opted_out":          {"opted_out", "The client opted out of texts, so no text went."},
	"no_number":          {"no_number", "The client has no mobile number, or texting has no firm number, so no text went."},
	"not_contact_number": {"no_number", "The number isn't one of the client's saved numbers, so no text went."},
	"texting_off":        {"texting_off", "Texting is turned off, so no text went."},
	"contract_unlinked":  {"not_installed", textingMissing},
	"not_allowed":        {"not_allowed", "You can't text about this matter."},
}

// textingMissing is the panel's line when no texting module is linked.
const textingMissing = "Texting isn't set up. Install the texting module and link it to Discovery for sms.send.v1 on the Modules page."

// textingLinked reports whether a texting provider is linked to Discovery.
func (s *Server) textingLinked(ctx context.Context) (linked bool, err error) {
	var out struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := s.call(ctx, http.MethodGet, "/api/v1/modules/contracts/"+smsContract+"/providers", "", nil, &out); err != nil {
		return false, err
	}
	return len(out.Data) > zero, nil
}

// textNotice texts the notice to the matter's primary client through sms.send.v1, as
// the staff member who pressed the button.
func (s *Server) textNotice(ctx context.Context, tok, matterID string, contacts []string, body string) channelResult {
	if len(contacts) == zero {
		return channelResult{Status: "no_client", Message: "This matter has no client party to text."}
	}
	linked, err := s.textingLinked(ctx)
	switch {
	case isStatus(err, http.StatusForbidden):
		return channelResult{Status: "not_allowed", Message: "Discovery isn't allowed to use texting. An admin can approve its contracts:call permission on the Modules page."}
	case err != nil:
		s.logf("discovery: texting providers: %v", err)
		return channelResult{Status: "failed", Message: "Discovery couldn't reach texting. Try again in a minute."}
	case !linked:
		return channelResult{Status: "not_installed", Message: textingMissing}
	}
	var out struct {
		Status string `json:"status"`
	}
	err = s.call(ctx, http.MethodPost, "/api/v1/modules/contracts/"+smsContract+"/send", tok,
		map[string]any{"contact_id": contacts[zero], "matter_id": matterID, "body": body, "kind": "reminder"}, &out)
	if err == nil {
		return channelResult{Status: "sent", Message: "Texted the client."}
	}
	if isCode(err, "quiet_hours") {
		return channelResult{Status: "queued", Message: "It's quiet hours for texting, so the text goes when they end."}
	}
	for code, res := range smsRefusals {
		if isCode(err, code) {
			return res
		}
	}
	s.logf("discovery: notice text: %v", err)
	return channelResult{Status: "failed", Message: "The text didn't go. Try again in a minute."}
}

// lastNotice is the newest notice sent for a set, for the send panel.
type lastNotice struct {
	SentAt string
	Count  int
	Email  string
	Text   string
}

func (s *Server) lastNoticeFor(ctx context.Context, setID string, loc *time.Location) (*lastNotice, error) {
	var at time.Time
	var raw []byte
	var email, text string
	err := s.c.DB.QueryRowContext(ctx, `
SELECT sent_at, items, email_status, text_status FROM set_notices WHERE set_id = $1 ORDER BY sent_at DESC, id DESC LIMIT 1`, setID).Scan(&at, &raw, &email, &text)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var items []openItem
	_ = json.Unmarshal(raw, &items)
	return &lastNotice{SentAt: at.In(loc).Format("Jan 2, 2006 at 3:04 PM"), Count: len(items), Email: noticeStatusWord(email), Text: noticeStatusWord(text)}, nil
}

// noticeStatusWord is a stored channel status as the panel reads it.
func noticeStatusWord(status string) string {
	switch status {
	case "sent":
		return "Sent"
	case "queued":
		return "Waiting for quiet hours to end"
	case "not_sent", "":
		return "Not sent"
	case "nothing_open":
		return "Nothing open"
	case "not_installed":
		return "Texting isn't set up"
	case "not_allowed":
		return "Not allowed"
	case "no_client":
		return "No client on the matter"
	case "no_address":
		return "No email address"
	case "no_number":
		return "No mobile number"
	case "no_consent":
		return "No consent to texts"
	case "opted_out":
		return "Opted out of texts"
	case "texting_off":
		return "Texting turned off"
	}
	return "Didn't go"
}
