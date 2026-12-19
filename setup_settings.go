package discovery

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// Deadline, reminder and notice settings on the Setup screen. They are module settings,
// changed on the core's Modules tab; Discovery shows their values with what each does,
// and an admin marks a group checked once they have looked at it.

// coreSettingsLink is the core's Modules tab, opened at Discovery's settings.
const coreSettingsLink = "/admin?tab=modules#module-" + ID

// settingGroup is one group of settings on the Setup screen.
type settingGroup struct {
	Key   string
	Name  string
	About string
	Match func(key string) bool
}

var settingGroups = []settingGroup{
	{Key: "deadlines", Name: "Deadline settings",
		About: "How Discovery counts the firm's deadline and the client's deadline for requests served on the client.",
		Match: func(k string) bool {
			switch k {
			case "response_days", "mail_service_days", "client_lead_days", "deadline_rule_text":
				return true
			}
			return strings.HasPrefix(k, "deadline_")
		}},
	{Key: "reminders", Name: "Reminder settings",
		About: "When the client gets reminders before their deadline, how, and how long the client's link lasts.",
		Match: func(k string) bool { return strings.Contains(k, "reminder") || k == "client_link_days" }},
	{Key: "notices", Name: "Notice recipients",
		About: "Who at the firm is told when a client finishes answering or asks a question.",
		Match: func(k string) bool { return strings.HasPrefix(k, "notify_") }},
}

func groupFor(key string) (settingGroup, bool) {
	for _, g := range settingGroups {
		if g.Key == key {
			return g, true
		}
	}
	return settingGroup{}, false
}

// settingRow is one setting with its label from the manifest and its current value.
type settingRow struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Value   string `json:"value"`
	Default string `json:"default"`
	Type    string `json:"type"`
}

// Shown is the value as people read it.
func (r settingRow) Shown() string {
	if strings.TrimSpace(r.Value) == "" {
		return "Not set"
	}
	return r.Value
}

// settingSpec is a setting the manifest declares.
type settingSpec struct{ Key, Label, Type, Default string }

var (
	manifestOnce sync.Once
	manifestSet  []settingSpec
)

// installableManifest is the manifest as the pinned core installs it: the parts
// package/pending.yaml holds back (such as slice A's file_items) taken out, so the
// strict parser reads it.
func installableManifest() ([]byte, error) {
	files, err := Files()
	if err != nil {
		return nil, err
	}
	ip, err := modulekit.Installable(files)
	if err != nil {
		return nil, err
	}
	return ip.Files[modulekit.ManifestFile], nil
}

// manifestSettings is the settings the module's manifest declares.
func manifestSettings() []settingSpec {
	manifestOnce.Do(func() {
		b, err := installableManifest()
		if err != nil {
			return
		}
		m, err := modulekit.ParseManifest(b)
		if err != nil {
			return
		}
		for _, st := range m.Settings {
			manifestSet = append(manifestSet, settingSpec{Key: st.Key, Label: st.Label, Type: st.Type, Default: st.Default})
		}
	})
	return manifestSet
}

// settingsView is one group's settings and when an admin last checked them.
type settingsView struct {
	Key       string       `json:"key"`
	Name      string       `json:"name"`
	About     string       `json:"about"`
	Settings  []settingRow `json:"settings"`
	CheckedAt *time.Time   `json:"checked_at,omitempty"`
	Readable  bool         `json:"readable"`
}

// Values is the group's settings by key.
func (sv settingsView) Values() map[string]string {
	out := map[string]string{}
	for _, r := range sv.Settings {
		out[r.Key] = r.Value
	}
	return out
}

// settingsViews reads each group's settings and checks.
func (s *Server) settingsViews(ctx context.Context) ([]settingsView, error) {
	current, err := s.settings(ctx)
	readable := err == nil
	if err != nil {
		s.logf("discovery: setup settings: %v", err)
		current = map[string]string{}
	}
	checks, err := s.setupChecks(ctx)
	if err != nil {
		return nil, err
	}
	var out []settingsView
	for _, g := range settingGroups {
		sv := settingsView{Key: g.Key, Name: g.Name, About: g.About, Readable: readable, Settings: []settingRow{}}
		for _, spec := range manifestSettings() {
			if !g.Match(spec.Key) {
				continue
			}
			v, ok := current[spec.Key]
			if !ok {
				v = spec.Default
			}
			sv.Settings = append(sv.Settings, settingRow{Key: spec.Key, Label: spec.Label, Value: v, Default: spec.Default, Type: spec.Type})
		}
		if at, ok := checks[g.Key]; ok {
			sv.CheckedAt = &at
		}
		out = append(out, sv)
	}
	return out, nil
}

// setupChecks is when each group was last checked.
func (s *Server) setupChecks(ctx context.Context) (map[string]time.Time, error) {
	rows, err := s.c.DB.QueryContext(ctx, `SELECT item, checked_at FROM setup_checks`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var item string
		var at time.Time
		if err := rows.Scan(&item, &at); err != nil {
			return nil, err
		}
		out[item] = at
	}
	return out, rows.Err()
}

func (s *Server) getSetupSettings(w http.ResponseWriter, r *http.Request, v viewer) {
	views, err := s.settingsViews(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": views, "change_at": coreSettingsLink})
}

// confirmSetupSettings records that an admin checked a group's current values.
func (s *Server) confirmSetupSettings(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	g, ok := groupFor(r.PathValue("group"))
	if !ok || g.Key == "notices" {
		s.fail(w, r, notFound())
		return
	}
	views, err := s.settingsViews(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var sv settingsView
	for _, x := range views {
		if x.Key == g.Key {
			sv = x
		}
	}
	if len(sv.Settings) == zero {
		s.fail(w, r, conflict(g.Name+" aren't in this version of Discovery yet, so there is nothing to check."))
		return
	}
	raw, _ := json.Marshal(sv.Values())
	_, err = s.c.DB.ExecContext(ctx, `
INSERT INTO setup_checks (item, checked_values, checked_by, checked_at) VALUES ($1,$2,$3,$4)
ON CONFLICT (item) DO UPDATE SET checked_values = EXCLUDED.checked_values, checked_by = EXCLUDED.checked_by, checked_at = EXCLUDED.checked_at`,
		g.Key, raw, setupUser(v.UserID), s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"group": g.Key, "values": sv.Values(), "message": g.Name + " marked checked"})
}

// notifyIDs is the notify list's user ids.
func notifyIDs(value string) []string {
	var out []string
	for _, p := range strings.Split(value, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// namesForIDs names user ids through the core's user directory, falling back to the id.
func (s *Server) namesForIDs(ctx context.Context, tok string, ids []string) []string {
	if len(ids) == zero {
		return nil
	}
	names := s.userNames(ctx, tok)
	out := make([]string, zero, len(ids))
	for _, id := range ids {
		if n := strings.TrimSpace(names[id]); n != "" {
			out = append(out, n)
		} else {
			out = append(out, "User "+id)
		}
	}
	return out
}
