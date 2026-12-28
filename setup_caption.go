package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The caption builder. A caption is built from the matter: its court and county, case
// number, and the parties with their roles. The firm picks a layout once and every
// document uses it through the {{caption}} merge field: in a DOCX template a paragraph
// holding only {{caption}} becomes the caption itself.

const (
	captionBox      = "box"
	captionCentered = "centered"
)

// captionSettings is the layout the firm saved. Saved is false until an admin saves one;
// the defaults below are formatting only.
type captionSettings struct {
	Layout     string    `json:"layout"`
	Heading    string    `json:"heading"`
	CaseLabel  string    `json:"case_label"`
	UpperNames bool      `json:"upper_names"`
	Saved      bool      `json:"saved"`
	UpdatedAt  time.Time `json:"updated_at,omitzero"`
}

func defaultCaption() captionSettings {
	return captionSettings{Layout: captionBox, Heading: "{{court}}", CaseLabel: "Case No.", UpperNames: true}
}

// captionLayouts are the layouts a firm can pick, with what each looks like.
var captionLayouts = []struct{ Key, Name, About string }{
	{captionBox, "Box on the left", "The parties on the left, closed by a line, with the case number to the right."},
	{captionCentered, "Centered", "The parties centered one under the other, with the case number below."},
}

// captionInput is the matter data a caption is built from.
type captionInput struct {
	Court, County, CaseNumber  string
	ClientNames, OpposingNames []string
	ClientRole                 string // Petitioner, Plaintiff, Respondent or Defendant; "" when unknown
}

// caption is a built caption, ready to draw as text, Word markup or a page preview.
type caption struct {
	Layout     string
	Heading    []string
	Top        []string
	TopRole    string
	Bottom     []string
	BottomRole string
	CaseLine   string
}

const (
	blankClientName   = "[Client name: add the client to the matter]"
	blankOpposingName = "[Opposing party: add them to the matter]"
)

// buildCaption lays out a caption. The client goes on top as petitioner or plaintiff and
// below as respondent or defendant; an unknown role keeps the client on top with the
// role left for the attorney.
func buildCaption(cs captionSettings, in captionInput) caption {
	if cs.Layout != captionCentered {
		cs.Layout = captionBox
	}
	names := func(list []string, blank string) []string {
		var out []string
		for _, n := range list {
			if n = strings.TrimSpace(n); n != "" {
				if cs.UpperNames {
					n = strings.ToUpper(n)
				}
				out = append(out, n)
			}
		}
		if len(out) == zero {
			out = []string{blank}
		}
		return out
	}
	client, opposing := names(in.ClientNames, blankClientName), names(in.OpposingNames, blankOpposingName)
	role, opp := in.ClientRole, opposingRole(in.ClientRole)
	if role == "" || opp == "" {
		role, opp = blankRole, blankOpposing
	}
	c := caption{Layout: cs.Layout}
	heading := cs.Heading
	if strings.TrimSpace(heading) == "" {
		heading = "{{court}}"
	}
	heading = strings.NewReplacer("{{court}}", strings.TrimSpace(in.Court), "{{county}}", strings.TrimSpace(in.County)).Replace(heading)
	for _, l := range strings.Split(heading, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			c.Heading = append(c.Heading, l)
		}
	}
	if role == "Respondent" || role == "Defendant" {
		c.Top, c.TopRole, c.Bottom, c.BottomRole = opposing, opp, client, role
	} else {
		c.Top, c.TopRole, c.Bottom, c.BottomRole = client, role, opposing, opp
	}
	if cn := strings.TrimSpace(in.CaseNumber); cn != "" {
		c.CaseLine = strings.TrimSpace(strings.TrimSpace(cs.CaseLabel) + " " + cn)
	} else {
		c.CaseLine = strings.TrimSpace(cs.CaseLabel + " [Case number: add it to the matter]")
	}
	return c
}

// partyLines is one side: each name with a comma, then the role.
func partyLines(names []string, role, end string) []string {
	var out []string
	for _, n := range names {
		out = append(out, n+",")
	}
	return append(out, "        "+role+end)
}

// Left is the parties' lines: top side, "v.", bottom side.
func (c caption) Left() []string {
	out := partyLines(c.Top, c.TopRole, ",")
	out = append(out, "", "v.", "")
	return append(out, partyLines(c.Bottom, c.BottomRole, ".")...)
}

// Lines is the caption as plain text, for text templates and the preview's copy.
func (c caption) Lines() []string {
	out := append([]string{}, c.Heading...)
	if len(out) > zero {
		out = append(out, "")
	}
	out = append(out, c.Left()...)
	return append(out, "", c.CaseLine)
}

// Text is Lines joined.
func (c caption) Text() string { return strings.Join(c.Lines(), "\n") }

// IsBox reports the box layout, for the page preview.
func (c caption) IsBox() bool { return c.Layout != captionCentered }

// XML is the caption as Word markup: the heading centered and bold, then a two-column
// table (box) or centered lines.
func (c caption) XML() string {
	var b strings.Builder
	for _, h := range c.Heading {
		b.WriteString(docxParaRun(docxRun(h, true), "center"))
	}
	if len(c.Heading) > zero {
		b.WriteString(docxPara("", ""))
	}
	if c.Layout == captionCentered {
		for _, l := range c.Left() {
			b.WriteString(docxPara(strings.TrimSpace(l), "center"))
		}
		b.WriteString(docxPara("", ""))
		b.WriteString(docxPara(c.CaseLine, "center"))
		b.WriteString(docxPara("", ""))
		return b.String()
	}
	b.WriteString(`<w:tbl><w:tblPr><w:tblW w:w="5000" w:type="pct"/><w:tblLayout w:type="fixed"/></w:tblPr>`)
	b.WriteString(`<w:tblGrid><w:gridCol w:w="4680"/><w:gridCol w:w="4680"/></w:tblGrid><w:tr>`)
	b.WriteString(`<w:tc><w:tcPr><w:tcW w:w="4680" w:type="dxa"/><w:tcBorders><w:right w:val="single" w:sz="8" w:space="0" w:color="000000"/><w:bottom w:val="single" w:sz="8" w:space="0" w:color="000000"/></w:tcBorders></w:tcPr>`)
	for _, l := range c.Left() {
		b.WriteString(docxPara(l, ""))
	}
	b.WriteString(`</w:tc><w:tc><w:tcPr><w:tcW w:w="4680" w:type="dxa"/><w:vAlign w:val="center"/></w:tcPr>`)
	b.WriteString(`<w:p><w:pPr><w:spacing w:after="0"/><w:ind w:left="360"/></w:pPr>` + docxRun(c.CaseLine, false) + `</w:p>`)
	b.WriteString(`</w:tc></w:tr></w:tbl>`)
	b.WriteString(docxPara("", ""))
	return b.String()
}

// loadCaptionSettings reads the saved layout, or the defaults with Saved false.
func (s *Server) loadCaptionSettings(ctx context.Context) (captionSettings, error) {
	cs := defaultCaption()
	var at time.Time
	err := s.c.DB.QueryRowContext(ctx, `SELECT layout, heading, case_label, upper_names, updated_at FROM setup_caption WHERE id = 'firm'`).
		Scan(&cs.Layout, &cs.Heading, &cs.CaseLabel, &cs.UpperNames, &at)
	if err == sql.ErrNoRows {
		return defaultCaption(), nil
	}
	if err != nil {
		return cs, err
	}
	cs.Saved, cs.UpdatedAt = true, at
	return cs, nil
}

// captionInputFor reads the matter's court, county, case number and parties as the
// viewer. A read that fails leaves its part for the attorney to fill.
func (s *Server) captionInputFor(ctx context.Context, tok string, m coreMatter, role string) captionInput {
	in := captionInput{Court: m.Court, CaseNumber: m.CaseNumber, ClientRole: role}
	if in.ClientRole == "" {
		in.ClientRole = partyRoleFromPosition(m.ClientPosition)
	}
	if m.CountyID != nil && *m.CountyID != "" {
		var county struct {
			Name string `json:"name"`
		}
		if err := s.call(ctx, http.MethodGet, "/api/v1/counties/"+url.PathEscape(*m.CountyID), tok, nil, &county); err == nil {
			in.County = strings.TrimSpace(county.Name)
		} else {
			s.logf("discovery: caption county: %v", err)
		}
	}
	if m.ID == "" {
		return in
	}
	parties, err := listAll[coreParty](ctx, s, "/api/v1/matter-parties", url.Values{"matter_id": {m.ID}}, tok)
	if err != nil {
		s.logf("discovery: caption parties for %s: %v", m.ID, err)
		return in
	}
	// Primary parties first, so the main client and opposing party lead each side.
	for _, primary := range []bool{true, false} {
		for _, p := range parties {
			if p.Primary != primary {
				continue
			}
			role := strings.ToLower(strings.TrimSpace(p.Role))
			if role != "client" && role != "opposing party" {
				continue
			}
			var ct coreContact
			if err := s.call(ctx, http.MethodGet, "/api/v1/contacts/"+url.PathEscape(p.ContactID), tok, nil, &ct); err != nil {
				s.logf("discovery: caption contact: %v", err)
				continue
			}
			name := strings.TrimSpace(ct.FullName)
			if name == "" {
				name = strings.TrimSpace(ct.GivenName + " " + ct.FamilyName)
			}
			if role == "client" {
				in.ClientNames = append(in.ClientNames, name)
			} else {
				in.OpposingNames = append(in.OpposingNames, name)
			}
		}
	}
	return in
}

// captionFor is the matter's caption in the firm's layout.
func (s *Server) captionFor(ctx context.Context, tok string, m coreMatter, role string) (caption, error) {
	cs, err := s.loadCaptionSettings(ctx)
	if err != nil {
		return caption{}, err
	}
	return buildCaption(cs, s.captionInputFor(ctx, tok, m, role)), nil
}

func (s *Server) getCaptionSettings(w http.ResponseWriter, r *http.Request, v viewer) {
	cs, err := s.loadCaptionSettings(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"caption": cs, "layouts": captionLayouts})
}

// captionInputBody is the body saveCaptionSettings reads.
type captionInputBody struct {
	Layout     string        `json:"layout"`
	Heading    string        `json:"heading"`
	CaseLabel  string        `json:"case_label"`
	UpperNames captionSwitch `json:"upper_names"`
}

func (s *Server) saveCaptionSettings(w http.ResponseWriter, r *http.Request, v viewer) {
	var in captionInputBody
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if in.Layout != captionBox && in.Layout != captionCentered {
		s.fail(w, r, unprocessable("Pick a caption layout: box or centered.", map[string]any{"field": "layout"}))
		return
	}
	upper := in.UpperNames != "false" && in.UpperNames != "0" && in.UpperNames != "off"
	_, err := s.c.DB.ExecContext(r.Context(), `
INSERT INTO setup_caption (id, layout, heading, case_label, upper_names, updated_by, updated_at)
VALUES ('firm',$1,$2,$3,$4,$5,$6)
ON CONFLICT (id) DO UPDATE SET layout = EXCLUDED.layout, heading = EXCLUDED.heading, case_label = EXCLUDED.case_label,
  upper_names = EXCLUDED.upper_names, updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at`,
		in.Layout, strings.TrimSpace(in.Heading), strings.TrimSpace(in.CaseLabel), upper, setupUser(v.UserID), s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"layout": in.Layout, "message": "Caption layout saved"})
}

// previewCaption is the caption for one matter in the saved layout, or in a layout
// named by ?layout= to compare before saving.
func (s *Server) previewCaption(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	m, err := s.requireMatter(ctx, v.Token, r.PathValue("matter_id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cs, err := s.loadCaptionSettings(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if l := r.URL.Query().Get("layout"); l == captionBox || l == captionCentered {
		cs.Layout = l
	}
	c := buildCaption(cs, s.captionInputFor(ctx, v.Token, m, ""))
	writeJSON(w, http.StatusOK, map[string]any{"layout": c.Layout, "heading": c.Heading, "top": c.Top, "top_role": c.TopRole,
		"bottom": c.Bottom, "bottom_role": c.BottomRole, "case_line": c.CaseLine, "text": c.Text()})
}

// captionSwitch accepts the JSON boolean returned by GET and legacy form values.
type captionSwitch string

func (v *captionSwitch) UnmarshalJSON(raw []byte) error {
	switch string(raw) {
	case "true", "false":
		*v = captionSwitch(raw)
		return nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return err
	}
	*v = captionSwitch(text)
	return nil
}
