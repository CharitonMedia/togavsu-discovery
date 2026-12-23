package acceptance

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// MOD-DSC-22 The info bar shows progress, the next deadline and Overdue in red when
// past.
func TestMODDSC22InfoBar(t *testing.T) {
	k := installed(t)
	matter, setID, qid := k.readyRogSet()
	set := k.getSet(coretest.Staff, matter, setID)
	total := len(set["questions"].([]any))

	// The fixture was served October 1, 2026; staff move the deadline a month out.
	future := time.Now().UTC().AddDate(0, 1, 0).Format(time.DateOnly)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/deadlines/override", matter, map[string]any{"which": "firm", "due_on": future}), http.StatusOK)

	// The panel is the module page the manifest's matter item names.
	bar := k.want(k.do(coretest.Staff, "GET", "/matter/bar?matter_id="+matter, matter, nil), http.StatusOK).Body
	title := str(set["title"])
	for _, want := range []string{title, `<progress max="`, "0 of ", "Next deadline", `datetime="` + future + `"`, "ROGs / RFP", ">Interrogatories<", ">Open discovery<"} {
		if !strings.Contains(bar, want) {
			t.Errorf("the info bar lacks %q", want)
		}
	}
	if strings.Contains(bar, "<strong>Overdue</strong>") {
		t.Error("a deadline in the future reads Overdue")
	}

	db := k.ModuleDB("discovery")
	if _, err := db.Exec(`UPDATE sets SET status = 'source_trashed' WHERE id = $1`, setID); err != nil {
		t.Fatal(err)
	}
	bar = k.want(k.do(coretest.Staff, "GET", "/matter/bar?matter_id="+matter, matter, nil), http.StatusOK).Body
	if !strings.Contains(bar, "No open sets") || strings.Contains(bar, future) {
		t.Fatal("a trashed-source set still contributes to the open sets or next deadline")
	}
	if _, err := db.Exec(`UPDATE sets SET status = 'ready' WHERE id = $1`, setID); err != nil {
		t.Fatal(err)
	}

	// The client answers one request and submits: progress counts it and the flag shows.
	k.shareWithClient(matter, setID)
	k.want(k.do(coretest.ClientRole, "PUT", "/api/sets/"+setID+"/questions/"+qid+"/answer", matter, map[string]any{
		"answer": "A complete enough answer for the record.",
	}), http.StatusOK)
	k.want(k.do(coretest.ClientRole, "POST", "/api/sets/"+setID+"/submit", matter, nil), http.StatusOK)

	// The deadline passes: staff move it to last week.
	past := time.Now().UTC().AddDate(0, 0, -7).Format(time.DateOnly)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/deadlines/override", matter, map[string]any{"which": "firm", "due_on": past}), http.StatusOK)

	bar = k.want(k.do(coretest.Staff, "GET", "/matter/bar?matter_id="+matter, matter, nil), http.StatusOK).Body
	for _, want := range []string{`class="due due-overdue"`, "<strong>Overdue</strong>", `datetime="` + past + `"`, "Client completed: review", "st-overdue"} {
		if !strings.Contains(bar, want) {
			t.Errorf("the overdue info bar lacks %q", want)
		}
	}
	// Submitting locks every answer, so the progress reads all of them done.
	if !strings.Contains(bar, `value="`+strconv.Itoa(total)+`"`) {
		t.Errorf("progress after submit should read %d of %d", total, total)
	}

	// Agents read the same bar.
	var api struct {
		Sets []struct {
			ID      string `json:"id"`
			Done    int    `json:"done"`
			Total   int    `json:"total"`
			Overdue bool   `json:"overdue"`
		} `json:"sets"`
		Next *struct {
			SetID   string `json:"set_id"`
			DueOn   string `json:"due_on"`
			Overdue bool   `json:"overdue"`
		} `json:"next_deadline"`
		Flags []string `json:"flags"`
		Menu  []struct {
			Label string `json:"label"`
		} `json:"menu"`
	}
	k.decode(k.want(k.do(coretest.Staff, "GET", "/api/matters/"+matter+"/bar", matter, nil), http.StatusOK), &api)
	if len(api.Sets) != 1 || api.Sets[0].ID != setID || api.Sets[0].Total != total || api.Sets[0].Done != total || !api.Sets[0].Overdue {
		t.Fatalf("bar sets: %+v", api.Sets)
	}
	if api.Next == nil || api.Next.SetID != setID || api.Next.DueOn != past || !api.Next.Overdue {
		t.Fatalf("next deadline: %+v", api.Next)
	}
	if len(api.Flags) == 0 || len(api.Menu) < 6 || api.Menu[0].Label != "Interrogatories" || api.Menu[len(api.Menu)-1].Label != "Open discovery" {
		t.Fatalf("flags %v menu %+v", api.Flags, api.Menu)
	}

	// The matter tab keeps the full list with the same summary on top.
	tab := k.want(k.do(coretest.Staff, "GET", "/matter?matter_id="+matter, matter, nil), http.StatusOK).Body
	for _, want := range []string{"At a glance", "ROGs / RFP", "Every set on this matter", "set-row", "<strong>Overdue</strong>", "Start a set from a document"} {
		if !strings.Contains(tab, want) {
			t.Errorf("the matter tab lacks %q", want)
		}
	}

	// A served set leaves the bar.
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/review-done", matter, nil), http.StatusOK)
	k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/attorney-approve", matter, nil), http.StatusOK)
	k.want(k.do(coretest.Staff, "POST", "/api/sets/"+setID+"/serve", matter, nil), http.StatusOK)
	bar = k.want(k.do(coretest.Staff, "GET", "/matter/bar?matter_id="+matter, matter, nil), http.StatusOK).Body
	if !strings.Contains(bar, "No open sets") || strings.Contains(bar, "<strong>Overdue</strong>") {
		t.Error("a served set still shows on the info bar")
	}
}
