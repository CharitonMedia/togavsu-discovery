package discovery

import (
	"context"
	"net/http"
	"strconv"
	"strings"
)

// The setup checklist: one line for everything a filing can need, each Done or To do
// from the firm's data, with the page that finishes it. The firm works through it once,
// so nothing is missing on a filing deadline. Every firm user can see it; only admins
// change what it points to.

// setupLine is one line of the checklist.
type setupLine struct {
	Key     string `json:"key"`
	Section string `json:"section"`
	Name    string `json:"name"`
	About   string `json:"about"`
	Done    bool   `json:"done"`
	Detail  string `json:"detail"`
	Path    string `json:"page,omitempty"` // the page that finishes it, "" when none is here yet
	Button  string `json:"button,omitempty"`
	Href    string `json:"-"`
}

// Status is the line's status key: done, or not started.
func (l setupLine) Status() string {
	if l.Done {
		return stDone
	}
	return stNone
}

// Word is the line's status word.
func (l setupLine) Word() string {
	if l.Done {
		return "Done"
	}
	return "To do"
}

// setupStatusFunc reports a line another slice owns: firm checklists (/admin/checklists)
// and local rules (/admin/local-rules). That slice registers it from init():
//
//	func init() { registerSetupStatus("checklists", func(s *Server, ctx context.Context) (bool, string, error) { ... }) }
//
// Without one, the line reads To do.
type setupStatusFunc func(s *Server, ctx context.Context) (done bool, detail string, err error)

var setupStatus = map[string]setupStatusFunc{}

// registerSetupStatus adds the status for a checklist line another slice owns.
func registerSetupStatus(key string, fn setupStatusFunc) { setupStatus[key] = fn }

const (
	sectionFirm      = "Firm and caption"
	sectionTemplates = "Templates"
	sectionLibrary   = "Library and settings"
)

// setupSections is the order the sections show in.
var setupSections = []string{sectionFirm, sectionTemplates, sectionLibrary}

// setupLines builds the checklist from the firm's data.
func (s *Server) setupLines(ctx context.Context, tok string) ([]setupLine, error) {
	var out []setupLine

	fb, err := s.loadFirmBlock(ctx, tok)
	if err != nil {
		return nil, err
	}
	firm := setupLine{Key: "firm_block", Section: sectionFirm, Name: "Firm block", Path: "/admin/setup/firm",
		About: "The firm's name, address, phone and email, and each attorney with a bar number, for every signature."}
	if fb.Done() {
		firm.Done, firm.Button = true, "Review the firm block"
		firm.Detail = fb.Name + ", " + countWords(len(fb.Attorneys), "attorney", "attorneys") + "."
	} else {
		firm.Button = "Finish the firm block"
		firm.Detail = "Still needs " + joinWords(fb.Missing()) + "."
	}
	out = append(out, firm)

	cs, err := s.loadCaptionSettings(ctx)
	if err != nil {
		return nil, err
	}
	capLine := setupLine{Key: "caption", Section: sectionFirm, Name: "Caption builder", Path: "/admin/setup/caption",
		About: "The layout every caption uses, built from the matter's court, county, case number and parties."}
	if cs.Saved {
		capLine.Done, capLine.Button, capLine.Detail = true, "Review the caption", layoutName(cs.Layout)+" layout saved."
	} else {
		capLine.Button, capLine.Detail = "Choose a caption layout", "No layout saved yet."
	}
	out = append(out, capLine)

	views, err := s.templateViews(ctx)
	if err != nil {
		return nil, err
	}
	for _, tv := range views {
		l := setupLine{Key: "template_" + tv.Kind, Section: sectionTemplates, Name: tv.Name + " template", About: tv.Use,
			Path: "/admin/setup/templates"}
		if tv.Loaded {
			l.Done, l.Button, l.Detail = true, "Review the template", tv.Template.FileName+" is loaded."
		} else {
			l.Button, l.Detail = "Upload the template", "No template loaded. Upload the firm's DOCX."
		}
		out = append(out, l)
	}

	objs, err := s.loadObjections(ctx)
	if err != nil {
		return nil, err
	}
	ol := setupLine{Key: "objections", Section: sectionLibrary, Name: "Objection library", Path: "/admin/setup/objections",
		About: "The objections staff pick during review, each with the wording that goes into the response."}
	if len(objs) > zero {
		ol.Done, ol.Button, ol.Detail = true, "Review the objections", countWords(len(objs), "objection", "objections")+" in the library."
	} else {
		ol.Button, ol.Detail = "Add objections", "The library is empty."
	}
	out = append(out, ol)

	settings, err := s.settingsViews(ctx)
	if err != nil {
		return nil, err
	}
	for _, sv := range settings {
		if sv.Key == "notices" {
			continue
		}
		l := setupLine{Key: sv.Key, Section: sectionLibrary, Name: sv.Name, About: sv.About, Path: "/admin/setup/settings"}
		switch {
		case len(sv.Settings) == zero:
			l.Path, l.Detail = "", "Comes with a later Discovery update."
		case sv.CheckedAt != nil:
			l.Done, l.Button, l.Detail = true, "Review the settings", "Checked "+sv.CheckedAt.Format("Jan 2, 2006")+"."
		default:
			l.Button, l.Detail = "Check the settings", "Not checked yet."
		}
		out = append(out, l)
	}

	for _, x := range []struct{ key, name, path, about string }{
		{"checklists", "Firm checklists", "/admin/checklists", "The firm's checklists, which staff put on a matter like served requests."},
		{"local_rules", "Local rules", "/admin/local-rules", "Each court's local rules, shown beside the matter for the attorney."},
	} {
		l := setupLine{Key: x.key, Section: sectionLibrary, Name: x.name, About: x.about}
		if _, ok := s.pageRoute(x.path); ok {
			l.Path, l.Button = x.path, "Open "+strings.ToLower(x.name)
			l.Detail = "Not added yet."
		} else {
			l.Detail = "Comes with a later Discovery update."
		}
		if fn, ok := setupStatus[x.key]; ok {
			done, detail, err := fn(s, ctx)
			if err != nil {
				return nil, err
			}
			l.Done = done
			if detail != "" {
				l.Detail = detail
			}
		}
		out = append(out, l)
	}

	for _, sv := range settings {
		if sv.Key != "notices" {
			continue
		}
		l := setupLine{Key: "notices", Section: sectionLibrary, Name: sv.Name, About: sv.About, Path: "/admin/setup/settings"}
		ids := notifyIDs(sv.Values()["notify_on_submit"])
		if len(ids) > zero {
			l.Done, l.Button = true, "Review who gets notices"
			l.Detail = joinWords(s.setupUserNames(ctx, tok, ids)) + "."
		} else {
			l.Button, l.Detail = "Pick who gets notices", "No one is on the list, so notices go to the matter team."
		}
		out = append(out, l)
	}
	return out, nil
}

func layoutName(key string) string {
	for _, l := range captionLayouts {
		if l.Key == key {
			return l.Name
		}
	}
	return key
}

// countWords is "1 attorney" or "3 attorneys".
func countWords(n int, single, many string) string {
	if n == one {
		return "1 " + single
	}
	return strconv.Itoa(n) + " " + many
}

// joinWords is "a", "a and b", or "a, b and c".
func joinWords(list []string) string {
	switch len(list) {
	case zero:
		return ""
	case one:
		return list[zero]
	}
	return strings.Join(list[:len(list)-one], ", ") + " and " + list[len(list)-one]
}

// setupSection is one section of lines on the page.
type setupSection struct {
	Name  string
	ID    string
	Lines []setupLine
}

func groupLines(lines []setupLine) []setupSection {
	var out []setupSection
	for i, name := range setupSections {
		sec := setupSection{Name: name, ID: "setup-section-" + strconv.Itoa(i+one)}
		for _, l := range lines {
			if l.Section == name {
				sec.Lines = append(sec.Lines, l)
			}
		}
		out = append(out, sec)
	}
	return out
}

func setupProgress(lines []setupLine) progressBar {
	p := progressBar{Max: len(lines), Label: "Setup done"}
	for _, l := range lines {
		if l.Done {
			p.Value++
		}
	}
	return p
}

func (s *Server) getSetupChecklist(w http.ResponseWriter, r *http.Request, v viewer) {
	lines, err := s.setupLines(r.Context(), v.Token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	done := zero
	for i := range lines {
		if lines[i].Path != "" {
			lines[i].Path = Prefix + lines[i].Path
		}
		if lines[i].Done {
			done++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": lines, "done": done, "total": len(lines), "can_change": v.admin()})
}
