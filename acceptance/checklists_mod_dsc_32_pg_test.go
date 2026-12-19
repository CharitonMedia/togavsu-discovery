package acceptance

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	discovery "github.com/CharitonMedia/togavsu-discovery"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// fakeAI stands in for the core's createAiCall: it answers the discovery_local_rules
// task for the courts it knows and fails every other call, so those fall back to the
// module's rules.
type fakeAI struct {
	mu    sync.Mutex
	calls []string
	rules map[string]string // court name in the prompt -> JSON answer
}

func (f *fakeAI) call(ctx context.Context, tok, task, matterID string, input map[string]any) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, task)
	if task != "discovery_local_rules" || matterID != "" {
		return "", errors.New("no AI provider in this test")
	}
	prompt, _ := input["prompt"].(string)
	for court, out := range f.rules {
		if strings.Contains(strings.ToLower(prompt), strings.ToLower("<court>"+court+"</court>")) {
			return out, nil
		}
	}
	return "", errors.New("the model is unavailable")
}

// installedWithAI is installed(t) with the module's AI calls going to ai.
func installedWithAI(t *testing.T, ai *fakeAI) *kit {
	t.Helper()
	c := coretest.New(t)
	k := &kit{Core: c, t: t, logs: &syncBuffer{}}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("module log:\n%s", k.logs.String())
		}
	})
	c.Serve(discovery.ID, func(m coretest.Module) http.Handler {
		handler := discovery.New(discovery.Config{Core: m.CoreURL, Token: m.Token, WebhookSecret: m.WebhookSecret, DB: m.DB,
			ProcessSync: true, AICall: ai.call, Log: log.New(k.logs, "", 0)}).Handler()
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.Header.Get(modulekit.FrameSessionCSRFHeader) != "" {
				k.frameCSRF.Store(r.URL.Query().Get("context"), r.Header.Get(modulekit.FrameSessionCSRFHeader))
			}
			handler.ServeHTTP(w, r)
		})
	})
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	k.priv = priv
	if k.signed, _, err = modulekit.BuildInstallable(priv, shipped(t)); err != nil {
		t.Fatal(err)
	}
	c.TrustKey("Discovery test key", pub)
	r := c.NewClient().Do("GET", "/api/v1/openapi.json", nil)
	if r.Code != http.StatusOK {
		t.Fatalf("openapi: %d", r.Code)
	}
	if err := json.Unmarshal([]byte(r.Body), &k.api); err != nil {
		t.Fatal(err)
	}
	k.Install(k.signed)
	k.ApproveAll(discovery.ID)
	return k
}

// Synthetic local rules, read by the fake AI task.
const circuitRulesAI = `{"rules": [
 {"number": "50", "heading": "Courtroom decorum", "text": "Phones are silenced in the courtroom.", "topics": ["other"]},
 {"number": "33.01", "heading": "Interrogatories", "text": "A party answers interrogatories within thirty days after service.", "topics": ["discovery", "deadlines"]},
 {"number": "37.1", "heading": "Motions to compel", "text": "Counsel meet and confer before a motion to compel.", "topics": ["motions_to_compel", "meet_and_confer"]}
]}`

// Synthetic rules the AI can't read; the rule numbers split them.
const associateRulesText = "Local Rules of the Associate Circuit Court\n\nRule 1 Scope\nThese rules apply to small claims.\n\nRule 2 Discovery\nNo interrogatories without leave.\n"

type panelJSON struct {
	Court   string `json:"court"`
	County  string `json:"county"`
	Found   bool   `json:"found"`
	Total   int    `json:"total"`
	Shown   int    `json:"shown"`
	Note    string `json:"note"`
	Related []struct {
		Number string   `json:"number"`
		Topics []string `json:"topics"`
	} `json:"related"`
	Other []struct {
		Number string `json:"number"`
	} `json:"other"`
}

func (k *kit) panel(who, matter, q string) panelJSON {
	k.t.Helper()
	path := "/api/matters/" + matter + "/local-rules"
	if q != "" {
		path += "?q=" + q
	}
	var p panelJSON
	k.decode(k.want(k.do(who, "GET", path, matter, nil), http.StatusOK), &p)
	return p
}

// MOD-DSC-32 Uploaded local rules are stored by court and show on a matching matter's set
// page, discovery topics first; a matter in another court doesn't get them.
func TestMODDSC32LocalRules(t *testing.T) {
	ai := &fakeAI{rules: map[string]string{"Circuit Court": circuitRulesAI}}
	k := installedWithAI(t, ai)
	w := k.world()
	other := k.id(k.Admin.Must(http.StatusCreated, "POST", "/api/v1/matters", map[string]any{"name": "Placeholder v. Sample", "practice_area_id": k.PracticeArea,
		"billing_type": "hourly", "opened_on": time.Now().UTC().Format(time.DateOnly), "court": "Associate Circuit Court",
		"county_id": w.County, "client_position": "Respondent", "responsible_attorney_user_id": k.Attorney.ID}))

	// Staff can't upload rules; that's an admin change.
	k.want(k.do(coretest.Staff, "POST", "/api/local-rules", "", &form{fields: map[string]string{"court": "Circuit Court"}, fileName: "rules.txt", data: []byte("Rule 1 X\nY\n")}), http.StatusNotFound)

	// A PDF waits for its Doc Tender Markdown copy, then is read by the AI task.
	r := k.want(k.do(coretest.Admin, "POST", "/api/local-rules", "", &form{fields: map[string]string{"court": "Circuit  court", "county_id": w.County},
		fileName: "circuit-rules.pdf", data: []byte("synthetic-pdf-bytes-for-circuit-rules")}), http.StatusCreated)
	var court struct {
		ID           string `json:"id"`
		Status       string `json:"status"`
		SourceFileID string `json:"source_file_id"`
		CountyName   string `json:"county_name"`
		RuleCount    int    `json:"rule_count"`
		ParsedBy     string `json:"parsed_by"`
	}
	k.decode(r, &court)
	if court.Status != "waiting" || court.SourceFileID == "" || court.CountyName != "Testcounty" {
		t.Fatalf("a PDF before its Markdown copy: %+v", court)
	}
	if p := k.panel(coretest.Staff, w.Matter, ""); !p.Found || p.Total != 0 {
		t.Fatalf("waiting rules: %+v", p)
	}
	var vs struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	k.want(k.coreJSON(coretest.Admin, "/api/v1/files/"+court.SourceFileID+"/versions", &vs), http.StatusOK)
	k.SeedMarkdownRendition(k.As(coretest.Admin), court.SourceFileID, vs.Data[0].ID, "# Local Rules\n\nRule 50 Courtroom decorum\nPhones are silenced in the courtroom.\n")
	k.decode(k.want(k.do(coretest.Admin, "POST", "/api/local-rules/"+court.ID+"/parse", "", map[string]any{}), http.StatusOK), &court)
	if court.Status != "parsed" || court.ParsedBy != "ai" || court.RuleCount != 3 {
		t.Fatalf("after the Markdown copy: %+v", court)
	}
	if line := k.setupLines(coretest.Admin)["local_rules"]; !done(line) || str(line["detail"]) != "Rules read for 1 court." {
		t.Fatalf("the local rules setup line once a court's rules are read: %v", line)
	}

	// A text file is read as it is; this court's AI call fails, so rule numbers split it.
	r = k.want(k.do(coretest.Admin, "POST", "/api/local-rules", "", &form{fields: map[string]string{"court": "Associate Circuit Court"},
		fileName: "associate.txt", data: []byte(associateRulesText)}), http.StatusCreated)
	var assoc struct {
		ID        string `json:"id"`
		Status    string `json:"status"`
		ParsedBy  string `json:"parsed_by"`
		RuleCount int    `json:"rule_count"`
		Message   string `json:"message"`
	}
	k.decode(r, &assoc)
	if assoc.Status != "parsed" || assoc.ParsedBy != "rules" || assoc.RuleCount != 2 || assoc.Message == "" {
		t.Fatalf("text rules without the AI: %+v", assoc)
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM local_rule_courts WHERE court_key = 'circuit court' AND county_id = $1`, w.County); n != 1 {
		t.Fatalf("circuit court rules stored by court and county: %d", n)
	}
	if n := k.moduleCount(`SELECT COUNT(*) FROM local_rules r JOIN local_rule_courts c ON c.id = r.court_id WHERE c.court_key = 'circuit court'`); n != 3 {
		t.Fatalf("circuit court rules: %d", n)
	}

	// The matching matter shows its court's rules, discovery topics first.
	p := k.panel(coretest.Staff, w.Matter, "")
	if !p.Found || p.Total != 3 || p.County != "Testcounty" || len(p.Related) != 2 || len(p.Other) != 1 || p.Related[0].Number != "33.01" || p.Other[0].Number != "50" ||
		!strings.Contains(p.Note, "never changes a deadline") {
		t.Fatalf("matching matter: %+v", p)
	}
	if s := k.panel(coretest.Staff, w.Matter, "thirty"); s.Shown != 1 || len(s.Related) != 1 || s.Related[0].Number != "33.01" {
		t.Fatalf("search: %+v", s)
	}
	// The other court's matter gets only that court's rules.
	q := k.panel(coretest.Staff, other, "")
	if !q.Found || q.Total != 2 || len(q.Related) != 1 || q.Related[0].Number != "2" || q.Court != "Associate Circuit Court" {
		t.Fatalf("another court's matter: %+v", q)
	}
	for _, n := range q.Related {
		if n.Number == "33.01" {
			t.Fatal("a matter in another court shows the Circuit Court's rules")
		}
	}

	// The set page link target and the checklists page show the panel for the matter.
	ck := k.want(k.do(coretest.Admin, "POST", "/api/checklists", "", &form{fileName: "c.txt", data: []byte("Quick list\nPay stubs\n")}), http.StatusCreated)
	var draft map[string]any
	k.decode(ck, &draft)
	k.want(k.do(coretest.Admin, "POST", "/api/checklists/"+str(draft["id"])+"/save", "", map[string]any{}), http.StatusOK)
	for _, m := range []string{w.Matter, other} {
		sr := k.want(k.do(coretest.Staff, "POST", "/api/checklists/"+str(draft["id"])+"/apply", m, map[string]any{"matter_id": m}), http.StatusCreated)
		var set map[string]any
		k.decode(sr, &set)
		page := k.want(k.do(coretest.Staff, "GET", "/sets/"+str(set["id"])+"/local-rules", m, nil), http.StatusOK).Body
		searched := k.want(k.do(coretest.Staff, "GET", "/sets/"+str(set["id"])+"/local-rules?rules_q=thirty", m, nil), http.StatusOK).Body
		if m == w.Matter {
			if !strings.Contains(page, "Rule 33.01") || strings.Index(page, "Rule 33.01") > strings.Index(page, "Rule 50") || !strings.Contains(page, "Circuit Court, Testcounty") {
				t.Errorf("the set's local rules page for the matching matter: %s", page)
			}
			if !strings.Contains(searched, "1 of 3 rules match") || strings.Contains(searched, "Rule 50") {
				t.Errorf("search without JavaScript: %s", searched)
			}
		} else if strings.Contains(page, "Rule 33.01") || !strings.Contains(page, "Rule 2") {
			t.Errorf("the set's local rules page for another court: %s", page)
		}
	}
	cp := k.want(k.do(coretest.Staff, "GET", "/checklists?matter_id="+w.Matter, w.Matter, nil), http.StatusOK).Body
	if !strings.Contains(cp, "Rule 37.1") {
		t.Error("the checklists page lacks the matter's local rules")
	}
	admin := k.want(k.do(coretest.Staff, "GET", "/admin/local-rules", "", nil), http.StatusOK).Body
	if !strings.Contains(admin, "Circuit court, Testcounty") || !strings.Contains(admin, "Associate Circuit Court, any county") || strings.Contains(admin, `action="/m/discovery/api/local-rules"`) {
		t.Errorf("the local rules list for staff: %s", admin)
	}
	adminForm := k.want(k.do(coretest.Admin, "GET", "/admin/local-rules", "", nil), http.StatusOK).Body
	if !strings.Contains(adminForm, `<option value="`+w.County+`">Testcounty</option>`) {
		t.Error("the upload form doesn't offer the core's counties")
	}

	// Uploading again for the same court and county replaces its rules; remove takes them off.
	k.want(k.do(coretest.Admin, "POST", "/api/local-rules", "", &form{fields: map[string]string{"court": "Associate Circuit Court"},
		fileName: "associate-2.txt", data: []byte("Rule 9 Only rule\nText.\n")}), http.StatusCreated)
	if q := k.panel(coretest.Staff, other, ""); q.Total != 1 {
		t.Fatalf("replaced rules: %+v", q)
	}
	k.want(k.do(coretest.Staff, "POST", "/api/local-rules/"+assoc.ID+"/remove", "", map[string]any{}), http.StatusNotFound)
	k.want(k.do(coretest.Admin, "POST", "/api/local-rules/"+assoc.ID+"/remove", "", map[string]any{}), http.StatusOK)
	if q := k.panel(coretest.Staff, other, ""); q.Found {
		t.Fatalf("removed rules still show: %+v", q)
	}
	if !containsTask(ai, "discovery_local_rules") {
		t.Fatal("the AI task was never called")
	}
}

func containsTask(ai *fakeAI, task string) bool {
	ai.mu.Lock()
	defer ai.mu.Unlock()
	for _, c := range ai.calls {
		if c == task {
			return true
		}
	}
	return false
}
