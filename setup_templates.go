package discovery

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Firm templates. Each kind is an empty slot the firm fills by uploading a DOCX; no
// template ships with the module. A document that needs a template the firm hasn't
// loaded refuses with the line to finish on the Setup screen, never with text Discovery
// wrote. The responses export is the one exception: without a firm template it uses
// Discovery's plain layout, which is formatting only (see plainResponseDOCX).

// mergeField is one field a template can use, and what Discovery puts there.
type mergeField struct {
	Name  string `json:"name"`
	About string `json:"about"`
}

// Token is the field as typed in a template.
func (f mergeField) Token() string { return "{{" + f.Name + "}}" }

// Fields every template can use: the matter, the caption and the firm block.
var matterFields = []mergeField{
	{"caption", "The case caption from the caption builder. Put it on a line by itself to get the firm's layout."},
	{"court", "The matter's court."},
	{"county", "The matter's county."},
	{"case_number", "The matter's case number."},
	{"matter", "The matter's name."},
	{"matter_number", "The firm's matter number."},
	{"client_name", "The client's name."},
	{"opposing_party", "The opposing party's name."},
	{"role", "The client's role, such as Petitioner or Defendant."},
	{"opposing_role", "The other side's role."},
	{"date", "Today's date in the firm's time zone."},
	{"firm_block", "The firm's name, address, phone and email, one per line."},
	{"firm_name", "The firm's name."},
	{"firm_address", "The firm's address."},
	{"firm_phone", "The firm's phone."},
	{"firm_email", "The firm's email."},
	{"signature_block", "Each attorney with a bar number, then the firm block."},
	{"attorney_name", "The first attorney on the firm block."},
	{"bar_number", "That attorney's bar number."},
}

// Fields for a document about one discovery set.
var setFields = []mergeField{
	{"title", "The set's title, such as First Interrogatories."},
	{"discovery", "The kind of discovery, such as Interrogatories."},
}

var (
	responseFields = []mergeField{
		{"heading", "Answers and Responses, or Supplemental Answers and Responses."},
		{"body", "Each request as served with its answer, objection and privilege note."},
		{"signature", "Attorney for, then the client's role."},
	}
	motionFields = []mergeField{
		{"body", "Count I, the blank or deficient answers, and Count II, the objections, built from the answers received checks."},
	}
	letterFields = []mergeField{
		{"body", "Each answer that was not given or is incomplete, with what is missing."},
		{"recipient", "Opposing counsel's name and address."},
		{"salutation", "Opposing counsel's name for the greeting."},
		{"via", "How the letter is sent: email and mail, or mail."},
	}
	privilegeLogFields = []mergeField{
		{"body", "Each privilege log entry: the request, the description and the basis."},
	}
)

// templateSlot is one template kind on the Setup screen.
type templateSlot struct {
	Kind   string       `json:"kind"`
	Name   string       `json:"name"`
	Use    string       `json:"use"`
	Matter bool         `json:"matter"` // filled for a matter, not a set
	Extra  []mergeField `json:"-"`
}

// Fields is every merge field the slot's template can use.
func (t templateSlot) Fields() []mergeField {
	out := append([]mergeField{}, matterFields...)
	if !t.Matter {
		out = append(out, setFields...)
	}
	return append(out, t.Extra...)
}

// Missing is the line a document without this template says.
func (t templateSlot) Missing() string {
	return "Add your " + t.lowerName() + " template on the Setup screen."
}

func (t templateSlot) lowerName() string {
	if strings.HasPrefix(t.Name, "Golden Rule") {
		return t.Name
	}
	return strings.ToLower(t.Name[:one]) + t.Name[one:]
}

var templateSlots = []templateSlot{
	{Kind: "entry_of_appearance", Name: "Entry of appearance", Use: "Filled for a matter from the Setup screen or the API.", Matter: true},
	{Kind: "notice_of_hearing", Name: "Notice of hearing", Use: "Filled for a matter from the Setup screen or the API.", Matter: true},
	{Kind: "continuance", Name: "Continuance", Use: "Filled for a matter from the Setup screen or the API.", Matter: true},
	{Kind: "motion", Name: "Motion to compel", Use: "The Motion to compel button on answers received.", Extra: motionFields},
	{Kind: "letter", Name: "Golden Rule letter", Use: "The Golden Rule letter button on answers received.", Extra: letterFields},
	{Kind: "response", Name: "Responses", Use: "Make the response. Without it, Discovery uses its plain layout.", Extra: responseFields},
	{Kind: "supplemental", Name: "Supplemental responses", Use: "Make supplemental answers. Without it, the responses template or the plain layout is used.", Extra: responseFields},
	{Kind: "privilege_log", Name: "Privilege log", Use: "The privilege log served with a production.", Extra: privilegeLogFields},
}

func slotFor(kind string) (templateSlot, bool) {
	for _, t := range templateSlots {
		if t.Kind == kind {
			return t, true
		}
	}
	return templateSlot{}, false
}

// errTemplateMissing marks a refusal for a template the firm hasn't loaded.
type templateMissingError struct{ inputError }

// missingTemplate is the refusal for a document whose template the firm hasn't loaded:
// "Add your motion to compel template on the Setup screen."
func missingTemplate(kind string) error {
	t, ok := slotFor(kind)
	msg := "Add this template on the Setup screen."
	if ok {
		msg = t.Missing()
	}
	return &templateMissingError{inputError{Status: http.StatusUnprocessableEntity, Code: "template_missing", Msg: msg,
		Extra: map[string]any{"template": kind, "setup_page": Prefix + "/admin/setup/templates"}}}
}

func (e *templateMissingError) Unwrap() error { return &e.inputError }

// isTemplateMissing reports a missing-template refusal.
func isTemplateMissing(err error) bool {
	var tm *templateMissingError
	return errors.As(err, &tm)
}

// firmTemplate is a template the firm uploaded.
type firmTemplate struct {
	Kind       string    `json:"kind"`
	FileID     string    `json:"file_id"`
	FileName   string    `json:"file_name"`
	Fields     []string  `json:"fields"`
	UploadedBy string    `json:"uploaded_by,omitempty"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// activeTemplates is every slot's current template, by kind.
func (s *Server) activeTemplates(ctx context.Context) (map[string]firmTemplate, error) {
	rows, err := s.c.DB.QueryContext(ctx, `SELECT kind, file_id, file_name, fields, COALESCE(uploaded_by,''), updated_at FROM templates WHERE active AND origin = 'firm'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]firmTemplate{}
	for rows.Next() {
		var t firmTemplate
		var fields []string
		if err := rows.Scan(&t.Kind, &t.FileID, &t.FileName, &fields, &t.UploadedBy, &t.UpdatedAt); err != nil {
			return nil, err
		}
		t.Fields = fields
		out[t.Kind] = t
	}
	return out, rows.Err()
}

// templateReady reports whether the firm has loaded the template of kind. A button that
// makes a document from a template checks this first, the same lookup the document
// itself uses (loadTemplate), and names missingTemplate(kind) when it's false.
func (s *Server) templateReady(ctx context.Context, kind string) (bool, error) {
	if s.c.TemplateText != nil {
		text, err := s.c.TemplateText(kind)
		return err == nil && strings.TrimSpace(text) != "", nil
	}
	var n int
	err := s.c.DB.QueryRowContext(ctx, `SELECT count(*) FROM templates WHERE kind = $1 AND active AND origin = 'firm'`, kind).Scan(&n)
	return n > zero, err
}

// templateBody is a loaded template: a DOCX, or text (a build 1 library file or the
// test seam).
type templateBody struct {
	Kind string
	DOCX []byte
	Text string
}

func isZip(b []byte) bool { return bytes.HasPrefix(b, []byte("PK")) }

// loadTemplate loads the firm's template of kind, or refuses with missingTemplate.
func (s *Server) loadTemplate(ctx context.Context, tok, kind string) (templateBody, error) {
	if s.c.TemplateText != nil {
		text, err := s.c.TemplateText(kind)
		if err != nil {
			return templateBody{}, err
		}
		if strings.TrimSpace(text) == "" {
			return templateBody{}, missingTemplate(kind)
		}
		if isZip([]byte(text)) {
			return templateBody{Kind: kind, DOCX: []byte(text)}, nil
		}
		return templateBody{Kind: kind, Text: text}, nil
	}
	var fileID string
	err := s.c.DB.QueryRowContext(ctx, `SELECT file_id FROM templates WHERE kind = $1 AND active AND origin = 'firm' ORDER BY updated_at DESC LIMIT 1`, kind).Scan(&fileID)
	if err == sql.ErrNoRows {
		return templateBody{}, missingTemplate(kind)
	}
	if err != nil {
		return templateBody{}, err
	}
	b, err := s.downloadFileBytes(ctx, tok, fileID)
	if err != nil {
		return templateBody{}, errors.Join(errors.New("discovery: could not download the "+kind+" template from the firm library"), err)
	}
	if len(bytes.TrimSpace(b)) == zero {
		return templateBody{}, unprocessable("The "+kind+" template in the firm library is empty. Replace it on the Setup screen.", map[string]any{"template": kind})
	}
	if isZip(b) {
		return templateBody{Kind: kind, DOCX: b}, nil
	}
	return templateBody{Kind: kind, Text: string(b)}, nil
}

// hasField reports whether the template uses the named merge field.
func (t templateBody) hasField(name string) bool {
	if t.DOCX != nil {
		fields, err := docxFields(t.DOCX)
		if err != nil {
			return false
		}
		for _, f := range fields {
			if f == name {
				return true
			}
		}
		return false
	}
	for _, m := range mergeFieldRE.FindAllStringSubmatch(t.Text, -one) {
		if m[one] == name {
			return true
		}
	}
	return false
}

// render fills the template. values are the merge fields; blocks are fields drawn as
// Word markup on a line by themselves (the caption); extra paragraphs go at the end.
// It returns the DOCX and its text.
func (t templateBody) render(values, blocks map[string]string, extra []string) ([]byte, string, error) {
	if t.DOCX != nil {
		out, err := fillDOCX(t.DOCX, values, blocks, extra)
		if err != nil {
			return nil, "", err
		}
		return out, docxPlainText(out), nil
	}
	// A text template: the body last, so text inside it is never read as a field.
	body, hasBody := values["body"]
	rest := map[string]string{}
	for k, v := range values {
		if k != "body" {
			rest[k] = v
		}
	}
	text, _ := fillValue(t.Text, rest)
	if hasBody {
		text = strings.ReplaceAll(text, "{{body}}", body)
	}
	return buildDOCX(append(strings.Split(text, "\n"), extra...)), text, nil
}

// mergeValues is every field a template can use for a matter: the matter, the caption
// and the firm block. role is the client's caption role ("" reads the matter's client
// position). The caption is returned too, for its Word markup.
func (s *Server) mergeValues(ctx context.Context, tok string, m coreMatter, role string) (map[string]string, caption, error) {
	fb, err := s.loadFirmBlock(ctx, tok)
	if err != nil {
		return nil, caption{}, err
	}
	cs, err := s.loadCaptionSettings(ctx)
	if err != nil {
		return nil, caption{}, err
	}
	in := s.captionInputFor(ctx, tok, m, role)
	c := buildCaption(cs, in)
	vals := fb.fields()
	r, opp := in.ClientRole, opposingRole(in.ClientRole)
	if r == "" || opp == "" {
		r, opp = blankRole, blankOpposing
	}
	for k, v := range map[string]string{
		"caption":        c.Text(),
		"court":          strings.TrimSpace(m.Court),
		"county":         in.County,
		"case_number":    m.CaseNumber,
		"matter":         m.Name,
		"matter_number":  m.Number,
		"client_name":    strings.Join(in.ClientNames, " and "),
		"opposing_party": strings.Join(in.OpposingNames, " and "),
		"role":           r,
		"opposing_role":  opp,
		"date":           s.firmToday(ctx, tok),
	} {
		vals[k] = v
	}
	return vals, c, nil
}

// Endpoints.

// templateView is a slot as the Setup screen and listTemplates show it.
type templateView struct {
	templateSlot
	Loaded   bool          `json:"loaded"`
	Template *firmTemplate `json:"template,omitempty"`
	List     []mergeField  `json:"fields"`
	Unknown  []string      `json:"unknown_fields,omitempty"`
}

// UnknownTokens are the unknown fields as typed: {{made_up}}.
func (tv templateView) UnknownTokens() []string { return wrapFields(tv.Unknown) }

// unknownFields are fields a template uses that Discovery doesn't fill for its slot.
func unknownFields(t templateSlot, used []string) []string {
	known := map[string]bool{}
	for _, f := range t.Fields() {
		known[f.Name] = true
	}
	var out []string
	for _, u := range used {
		if !known[u] {
			out = append(out, u)
		}
	}
	return out
}

func (s *Server) templateViews(ctx context.Context) ([]templateView, error) {
	active, err := s.activeTemplates(ctx)
	if err != nil {
		return nil, err
	}
	var out []templateView
	for _, t := range templateSlots {
		tv := templateView{templateSlot: t, List: t.Fields()}
		if ft, ok := active[t.Kind]; ok {
			tv.Loaded, tv.Template, tv.Unknown = true, &ft, unknownFields(t, ft.Fields)
		}
		out = append(out, tv)
	}
	return out, nil
}

func (s *Server) listTemplates(w http.ResponseWriter, r *http.Request, v viewer) {
	views, err := s.templateViews(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": views})
}

func (s *Server) uploadTemplate(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	slot, ok := slotFor(r.PathValue("kind"))
	if !ok {
		s.fail(w, r, notFound())
		return
	}
	mb, err := s.intSetting(ctx, "upload_max_mb")
	if err != nil || mb < one {
		mb = fallbackUploadMB
	}
	name, data, err := readTemplateUpload(w, r, int64(mb)<<megabyteShift)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			err = &inputError{Status: http.StatusRequestEntityTooLarge, Code: "too_large",
				Msg: "The file is larger than the upload limit.", Extra: map[string]any{"limit_mb": mb}}
		}
		s.fail(w, r, err)
		return
	}
	fields, err := docxFields(data)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !strings.HasSuffix(strings.ToLower(name), ".docx") {
		name += ".docx"
	}
	f, err := s.publishLibrary(ctx, v.Token, name, data)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	now := s.now()
	if _, err = tx.ExecContext(ctx, `UPDATE templates SET active = false, updated_at = $2 WHERE kind = $1 AND active AND origin = 'firm'`, slot.Kind, now); err == nil {
		_, err = tx.ExecContext(ctx, `
INSERT INTO templates (id, kind, name, file_id, active, updated_at, origin, file_name, fields, uploaded_by)
VALUES ($1,$2,$3,$4,true,$5,'firm',$6,$7,$8)`, s.id(), slot.Kind, slot.Name, f.ID, now, name, fields, setupUser(v.UserID))
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	unknown := unknownFields(slot, fields)
	msg := slot.Name + " template saved"
	if len(unknown) > zero {
		msg += ". Discovery doesn't fill " + strings.Join(wrapFields(unknown), ", ") + ", so it stays as typed"
	}
	s.done(w, r, http.StatusCreated, map[string]any{"kind": slot.Kind, "file_id": f.ID, "file_name": name, "fields": fields,
		"unknown_fields": unknown, "message": msg})
}

func wrapFields(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "{{" + n + "}}"
	}
	return out
}

// readTemplateUpload reads the uploaded DOCX: a multipart form (already parsed when the
// context came in a form field) or the raw body.
func readTemplateUpload(w http.ResponseWriter, r *http.Request, limit int64) (string, []byte, error) {
	if r.MultipartForm != nil {
		fhs := r.MultipartForm.File["file"]
		if len(fhs) == zero {
			return "", nil, unprocessable("Choose a Word document to upload.", nil)
		}
		if fhs[zero].Size > limit {
			return "", nil, &http.MaxBytesError{Limit: limit}
		}
		f, err := fhs[zero].Open()
		if err != nil {
			return "", nil, err
		}
		defer f.Close()
		var buf bytes.Buffer
		if _, err := buf.ReadFrom(f); err != nil {
			return "", nil, err
		}
		if buf.Len() == zero {
			return "", nil, unprocessable("the file is empty", nil)
		}
		return fhs[zero].Filename, buf.Bytes(), nil
	}
	name, _, data, err := readUpload(w, r, limit)
	return name, data, err
}

func (s *Server) downloadTemplate(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	active, err := s.activeTemplates(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	t, ok := active[r.PathValue("kind")]
	if !ok {
		s.fail(w, r, notFound())
		return
	}
	b, err := s.downloadFileBytes(ctx, v.Token, t.FileID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", docxMedia)
	w.Header().Set("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(t.FileName, `"`, "")+`"; filename*=UTF-8''`+url.PathEscape(t.FileName))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

func (s *Server) removeTemplate(w http.ResponseWriter, r *http.Request, v viewer) {
	slot, ok := slotFor(r.PathValue("kind"))
	if !ok {
		s.fail(w, r, notFound())
		return
	}
	res, err := s.c.DB.ExecContext(r.Context(), `UPDATE templates SET active = false, updated_at = $2 WHERE kind = $1 AND active AND origin = 'firm'`, slot.Kind, s.now())
	if err == nil {
		err = setupOneRow(res)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"kind": slot.Kind, "message": slot.Name + " template removed"})
}

// draftTemplateInput is the body draftFromTemplate reads.
type draftTemplateInput struct {
	MatterID string `json:"matter_id"`
}

// draftFromTemplate fills a matter template (entry of appearance, notice of hearing,
// continuance) for a matter and files it on the matter as a draft.
func (s *Server) draftFromTemplate(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	slot, ok := slotFor(r.PathValue("kind"))
	if !ok || !slot.Matter {
		s.fail(w, r, notFound())
		return
	}
	var in draftTemplateInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if in.MatterID == "" {
		s.fail(w, r, unprocessable("Pick the matter to fill it for.", map[string]any{"field": "matter_id"}))
		return
	}
	m, err := s.requireMatter(ctx, v.Token, in.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tmpl, err := s.loadTemplate(ctx, v.Token, slot.Kind)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	vals, c, err := s.mergeValues(ctx, v.Token, m, "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	body, _, err := tmpl.render(vals, map[string]string{"caption": c.XML()}, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f, err := s.publishMatterFile(ctx, v.Token, m.ID, slot.Name+".docx", docxMedia, body, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusCreated, map[string]any{"file_id": f.ID, "kind": slot.Kind, "message": slot.Name + " filed on the matter as a draft"})
}
