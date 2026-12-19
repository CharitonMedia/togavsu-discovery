package acceptance

import (
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// fakeTexting is a stand-in texting module that provides sms.send.v1 and keeps every
// send it gets. It never reaches a phone network.
type fakeTexting struct {
	mu    sync.Mutex
	sends []map[string]any
	ctx   []string
}

const fakeTextingID = "texting-fake"

const fakeTextingManifest = `id: texting-fake
name: Texting stand-in
version: "1.0.0"
author: Chariton Media
homepage: https://github.com/CharitonMedia/togavsu-discovery
license: Same as Togavsu
price: Free
container:
  image: ghcr.io/charitonmedia/togavsu-texting-fake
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

// installFakeTexting serves, installs and links the stand-in texting module to
// Discovery for sms.send.v1.
func (k *kit) installFakeTexting() *fakeTexting {
	k.t.Helper()
	f := &fakeTexting{}
	k.Serve(fakeTextingID, func(m coretest.Module) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			if err := modulekit.VerifyWebhookHeaders(m.WebhookSecret, r.Header, raw, time.Now(), 0); err != nil || r.URL.Path != "/send" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			f.mu.Lock()
			f.sends = append(f.sends, body)
			f.ctx = append(f.ctx, r.Header.Get(modulekit.ContextHeader))
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"message_id":"synthetic-text-1","status":"queued"}`))
		})
	})
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		k.t.Fatal(err)
	}
	signed, err := modulekit.Build(priv, map[string][]byte{modulekit.ManifestFile: []byte(fakeTextingManifest)})
	if err != nil {
		k.t.Fatal(err)
	}
	k.TrustKey("Texting stand-in key", pub)
	k.Install(signed)
	k.ApproveAll(fakeTextingID)
	k.Admin.Must(http.StatusCreated, "POST", "/api/v1/modules/contract-links", map[string]any{"contract": "sms.send.v1", "provider_id": fakeTextingID, "consumer_id": "discovery"})
	return f
}

// notice sends the outstanding items notice as who and returns the result.
func (k *kit) notice(who, matter, setID string, body map[string]any) map[string]any {
	k.t.Helper()
	var out map[string]any
	k.decode(k.want(k.do(who, "POST", "/api/sets/"+setID+"/open-items/notice", matter, body), http.StatusOK), &out)
	return out
}

func channel(out map[string]any, name string) (status, message string) {
	c, _ := out[name].(map[string]any)
	return str(c["status"]), str(c["message"])
}

// MOD-DSC-24 The outstanding items notice lists only open items and goes by email and by
// text; without texting it says so.
func TestMODDSC24OutstandingItemsNotice(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	got := k.getSet(coretest.Staff, matter, setID)
	qs := got["questions"].([]any)
	if len(qs) < 2 {
		t.Fatalf("the fixture needs at least two requests, has %d", len(qs))
	}
	// A notice needs the set sent first.
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/open-items/notice", matter, nil), http.StatusConflict)
	k.shareWithClient(matter, setID)

	// The client answers the first request; only the rest are open.
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{"answer": "Cleo Client, 1 Test Lane, Testcounty"}), http.StatusOK)
	var open struct {
		Items []map[string]any `json:"items"`
		Count int              `json:"count"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/sets/"+setID+"/open-items", matter, nil), http.StatusOK), &open)
	if open.Count != len(qs)-1 || len(open.Items) != open.Count {
		t.Fatalf("open items %d of %d requests: %v", open.Count, len(qs), open.Items)
	}
	for _, it := range open.Items {
		if it["question_id"] == qid {
			t.Fatal("the answered request is listed as open")
		}
	}
	firstNumber := str(qs[0].(map[string]any)["number"])
	secondNumber := str(qs[1].(map[string]any)["number"])

	// Without texting: the email goes, the text says what to install.
	page := k.want(k.do(coretest.Staff, "GET", "/sets/"+setID+"?tab=client", matter, nil), http.StatusOK).Body
	if !strings.Contains(page, "Texting isn&#39;t set up") || !strings.Contains(page, "texting module") {
		t.Error("the Client tab doesn't say texting isn't set up")
	}
	out := k.notice(coretest.Staff, matter, setID, nil)
	if status, msg := channel(out, "text"); status != "not_installed" || !strings.Contains(msg, "Install the texting module") {
		t.Fatalf("without texting the text reads %s: %s", status, msg)
	}
	if status, msg := channel(out, "email"); status != "sent" {
		t.Fatalf("the email didn't go: %s %s", status, msg)
	}
	if items, _ := out["items"].([]any); len(items) != len(qs)-1 {
		t.Fatalf("the notice listed %d items, want %d", len(items), len(qs)-1)
	}
	k.DeliverMail()
	mails := k.Mail.To("cleo@client.example")
	if len(mails) == 0 {
		t.Fatal("no email reached the client")
	}
	mail := mails[len(mails)-1].Data
	if !strings.Contains(mail, "Question "+secondNumber+":") || strings.Contains(mail, "Question "+firstNumber+":") {
		t.Errorf("the email doesn't list only the open requests:\n%s", mail)
	}
	if !strings.Contains(mail, "https://firm.example/portal/discovery/answers?") {
		t.Errorf("the email doesn't carry the client link:\n%s", mail)
	}
	if k.moduleCount(`SELECT count(*) FROM set_notices WHERE set_id = $1 AND email_status = 'sent' AND text_status = 'not_installed'`, setID) != 1 {
		t.Error("the notice wasn't logged")
	}

	// With texting linked: the text goes through sms.send.v1 as a reminder, as the staff
	// member who pressed the button.
	f := k.installFakeTexting()
	if page := k.do(coretest.Staff, "GET", "/sets/"+setID+"?tab=client", matter, nil).Body; strings.Contains(page, "Install the texting module") {
		t.Error("the Client tab still says texting isn't set up")
	}
	out = k.notice(coretest.Staff, matter, setID, map[string]any{"channels": []string{"text"}})
	if status, msg := channel(out, "text"); status != "sent" {
		t.Fatalf("the text didn't go: %s %s", status, msg)
	}
	if status, _ := channel(out, "email"); status != "not_sent" {
		t.Errorf("text only still emailed: %s", status)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sends) != 1 {
		t.Fatalf("texting got %d sends", len(f.sends))
	}
	send := f.sends[0]
	if send["kind"] != "reminder" || send["contact_id"] != k.ClientContact || send["matter_id"] != matter {
		t.Errorf("the send: %v", send)
	}
	if body := str(send["body"]); !strings.Contains(body, secondNumber) || strings.Contains(body, "("+firstNumber+",") {
		t.Errorf("the text doesn't name only the open requests: %s", body)
	}
	if f.ctx[0] == "" {
		t.Error("the send didn't carry the staff member's context")
	}

	// Nothing open: nothing is sent.
	for _, q := range qs {
		id := str(q.(map[string]any)["id"])
		k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+id+"/answer", matter, map[string]any{"answer": "Synthetic answer for Testcounty"}), http.StatusOK)
	}
	out = k.notice(coretest.Staff, matter, setID, nil)
	if status, _ := channel(out, "email"); status != "nothing_open" {
		t.Errorf("with nothing open the notice reads %s", status)
	}
}
