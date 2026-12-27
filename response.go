package discovery

import (
	"context"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"
)

// The response page (slice G): the response working copy, edits read back from it, and
// imports of prior responses and supplements. Every action here is also a JSON endpoint.

// responseStep is one step on the response page, with its status.
type responseStep struct {
	Label  string
	Status string
	Word   string
	Note   string
}

// responseRow is one request on the response page: what the response will say, and what
// the last read of the working copy did with it.
type responseRow struct {
	responseItem
	SourceWord string
	Result     string
	ResultWord string
	ResultNote string
}

// ResultStatus is the status key the read-back result is drawn with.
func (r responseRow) ResultStatus() string { return resultStatus(r.Result) }

func resultStatus(res string) string {
	switch res {
	case readSaved:
		return stDone
	case readKept, readUnread:
		return stAttention
	}
	return stNone
}

var responseSourceWords = map[string]string{
	"firm":           "Firm answer",
	"client":         "Client's answer",
	"not_applicable": "Client said not applicable",
	"files":          "Documents produced",
	"none":           "No answer yet",
}

var resultWords = map[string]string{
	readSaved:  "Edited in the document",
	readKept:   "Kept the newer firm answer",
	readUnread: "Couldn't read back",
}

// matterFile is one matter document offered for an import.
type matterFile struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Added string `json:"added"`
}

// responseView is the response page's data and getResponse's answer.
type responseView struct {
	SetID             string           `json:"set_id"`
	Title             string           `json:"title"`
	Status            string           `json:"status"`
	StatusWord        string           `json:"status_word"`
	Served            bool             `json:"served"`
	ServedAt          *time.Time       `json:"served_at,omitempty"`
	PartyRole         string           `json:"party_role"`
	Copy              *workingCopy     `json:"working_copy"`
	EditorPath        string           `json:"editor_path,omitempty"`
	Supplement        *workingCopy     `json:"supplemental_copy"`
	SupplementAnswers []copyAnswer     `json:"supplemental_read_back"`
	SupplementUnread  []string         `json:"supplemental_couldnt_read_back"`
	Answers           []copyAnswer     `json:"read_back"`
	Unread            []string         `json:"couldnt_read_back"`
	Items             []responseRow    `json:"preview"`
	Imports           []responseImport `json:"imports"`
	Files             []matterFile     `json:"matter_files"`
	HasSupplements    bool             `json:"has_supplements"`
	// ParseBlocked is why the set's requests still need correction before the
	// response is finalized ("empty", "partial" or ""), ParseMissed the numbers
	// a partial split left untaken, and ResponsesEmpty true when every request
	// still carries only a placeholder response (C01).
	ParseBlocked   string   `json:"parse_blocked,omitempty"`
	ParseMissed    []string `json:"parse_missed,omitempty"`
	ResponsesEmpty bool     `json:"responses_empty,omitempty"`

	CanServe bool `json:"can_serve"`

	// Page only.
	Actions           []action              `json:"-"`
	Steps             []responseStep        `json:"-"`
	SupplementResults []supplementResultRow `json:"-"`
	Back              string                `json:"-"`
	Ret               string                `json:"-"`
	ReadAt            string                `json:"-"`
	PDFAt             string                `json:"-"`
	VerAt             string                `json:"-"`
	SupplementVerAt   string                `json:"-"`
	SupplementReadAt  string                `json:"-"`
	Upload            string                `json:"-"`
}

// supplementResultRow is one supplemental working copy read-back result shown on the page.
type supplementResultRow struct {
	Number string
	Status string
	Word   string
	Note   string
}

// Response status keys, in order.
const (
	respNone   = "none"
	respCopy   = "working_copy"
	respPDF    = "final_pdf"
	respServed = "served"
)

var respWords = map[string]string{
	respNone:   "No working copy yet",
	respCopy:   "Working copy in the matter",
	respPDF:    "Final PDF made",
	respServed: "Served",
}

// buildResponseView gathers everything the page and getResponse show.
func (s *Server) buildResponseView(ctx context.Context, v viewer, set setRow, m coreMatter, ctxTok string) (responseView, error) {
	loc := s.firmNow(ctx, v.Token).Location()
	rv := responseView{SetID: set.ID, Title: set.Title, Served: set.ServedAt.Valid, ServedAt: timePtr(set.ServedAt)}
	rv.PartyRole = set.PartyRole
	if rv.PartyRole == "" {
		rv.PartyRole = partyRoleFromPosition(m.ClientPosition)
	}
	c, ok, err := s.latestCopy(ctx, set.ID, copyResponse)
	if err != nil {
		return rv, err
	}
	results := map[string]copyAnswer{}
	if ok {
		rv.Copy = &c
		rv.EditorPath = "/files/" + url.PathEscape(c.FileID) + "/edit"
		if rv.Answers, err = s.copyAnswers(ctx, c.ID); err != nil {
			return rv, err
		}
		for _, a := range rv.Answers {
			results[a.QuestionID] = a
			if a.Result == readUnread {
				rv.Unread = append(rv.Unread, a.Number)
			}
		}
		rv.ReadAt = timeText(c.LastReadAt, loc)
		rv.PDFAt = timeText(c.FinalPDFAt, loc)
		rv.VerAt = timeText(c.VersionAt, loc)
	}
	if sc, ok, err := s.latestCopy(ctx, set.ID, copySupplemental); err != nil {
		return rv, err
	} else if ok {
		rv.Supplement = &sc
		rv.SupplementVerAt = timeText(sc.VersionAt, loc)
		rv.SupplementReadAt = timeText(sc.LastReadAt, loc)
		if rv.SupplementAnswers, err = s.copyAnswers(ctx, sc.ID); err != nil {
			return rv, err
		}
		for _, a := range rv.SupplementAnswers {
			if a.Result == readUnread {
				rv.SupplementUnread = append(rv.SupplementUnread, a.Number)
			}
			if a.Result != readUnchanged {
				rv.SupplementResults = append(rv.SupplementResults, supplementResultRow{
					Number: a.Number,
					Status: resultStatus(a.Result),
					Word:   resultWords[a.Result],
					Note:   a.Message,
				})
			}
		}
	}
	if rv.Answers == nil {
		rv.Answers = []copyAnswer{}
	}
	if rv.Unread == nil {
		rv.Unread = []string{}
	}
	if rv.SupplementAnswers == nil {
		rv.SupplementAnswers = []copyAnswer{}
	}
	if rv.SupplementUnread == nil {
		rv.SupplementUnread = []string{}
	}
	switch {
	case rv.Served:
		rv.Status = respServed
	case rv.Copy != nil && rv.Copy.FinalPDFFileID != "" && (rv.Copy.FinalPDFVersionID == "" || rv.Copy.FinalPDFVersionID == rv.Copy.VersionID):
		rv.Status = respPDF
	case rv.Copy != nil:
		rv.Status = respCopy
	default:
		rv.Status = respNone
	}
	rv.StatusWord = respWords[rv.Status]

	_, claims, err := s.previewClaims(ctx, set)
	if err != nil {
		return rv, err
	}
	noObjections, err := s.noObjections(ctx, set.ID)
	if err != nil {
		return rv, err
	}
	items, err := s.responseItems(ctx, set, rv.PartyRole, "", claims, noObjections)
	if err != nil {
		return rv, err
	}
	for _, it := range items {
		row := responseRow{responseItem: it, SourceWord: responseSourceWords[it.Source]}
		if a, ok := results[it.QuestionID]; ok && a.Result != readUnchanged {
			row.Result, row.ResultWord, row.ResultNote = a.Result, resultWords[a.Result], a.Message
		}
		rv.Items = append(rv.Items, row)
	}
	if rv.Items == nil {
		rv.Items = []responseRow{}
	}
	rv.ParseBlocked = set.parseBlocked()
	rv.ParseMissed = set.ParseMissed
	rv.ResponsesEmpty = rv.ParseBlocked == "" && len(items) > zero && !hasPopulatedResponse(items)
	if rv.Imports, err = s.listImports(ctx, set.ID); err != nil {
		return rv, err
	}
	var n int
	if err := s.c.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM supplements WHERE set_id = $1`, set.ID).Scan(&n); err != nil {
		return rv, err
	}
	rv.HasSupplements = n > zero
	rv.Files = s.importableFiles(ctx, v.Token, set.MatterID)
	switch set.Status {
	case "attorney_approved", "firm_reviewed", "submitted":
		rv.CanServe = true
	}
	rv.Steps = responseSteps(rv)
	return rv, nil
}

// BadgeStatus is the status key the response's state is drawn with.
func (rv responseView) BadgeStatus() string {
	switch rv.Status {
	case respServed:
		return stDone
	case respCopy, respPDF:
		return stProgress
	}
	return stNone
}

// responseActions is every step the page offers, as secondary buttons, without the one
// the header already offers.
func responseActions(rv responseView, primary action) []action {
	ret := "/sets/" + rv.SetID + "/response"
	msg := func(m string) string { return ret + "?message=" + url.QueryEscape(m) }
	var out []action
	add := func(a action) {
		if primary.API != "" && a.API == primary.API {
			return
		}
		out = append(out, a)
	}
	// C01: building a working copy is offered only once the requests parsed cleanly
	// or were marked reviewed.
	if rv.ParseBlocked == "" {
		made := "Make the response"
		if rv.Copy != nil {
			made = "Make a new working copy"
		}
		add(action{Label: made, API: "sets/" + rv.SetID + "/export", Return: msg("The working copy is in the matter.")})
	}
	if rv.Copy != nil {
		add(action{Label: "Read the document again", API: "sets/" + rv.SetID + "/response/read-back", Return: msg("The working copy was read again.")})
		// C01: the final PDF is offered only once the requests parsed completely and
		// at least one response is populated; the notice above the steps says what
		// still stands.
		if rv.ParseBlocked == "" && !rv.ResponsesEmpty {
			label := "Make final PDF"
			if rv.Copy.FinalPDFFileID != "" {
				label = "Make a new final PDF"
			}
			add(action{Label: label, API: "sets/" + rv.SetID + "/final-pdf", Return: msg("The final PDF is in the matter."), Fields: map[string]string{"file_id": rv.Copy.FileID}})
		}
	}
	if rv.CanServe {
		add(action{Label: "Mark served", API: "sets/" + rv.SetID + "/serve", Return: msg("The set is marked served.")})
	}
	if rv.Served && rv.HasSupplements {
		add(action{Label: "Make supplemental answers", API: "sets/" + rv.SetID + "/export-supplemental", Return: msg("The supplemental answers are in the matter.")})
	}
	return out
}

// previewClaims reads the set's privilege claims without taking an exhibit number.
func (s *Server) previewClaims(ctx context.Context, set setRow) (string, []setClaim, error) {
	rows, err := s.c.DB.QueryContext(ctx, `
SELECT p.question_id, q.number, p.description, p.basis
  FROM privilege_entries p JOIN questions q ON q.id = p.question_id
 WHERE p.set_id = $1 ORDER BY q.sort_order, p.created_at`, set.ID)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	var claims []setClaim
	for rows.Next() {
		var c setClaim
		if err := rows.Scan(&c.QuestionID, &c.Number, &c.Description, &c.Basis); err != nil {
			return "", nil, err
		}
		claims = append(claims, c)
	}
	return "", claims, rows.Err()
}

// responseSteps is the four steps with where the set stands on each.
func responseSteps(rv responseView) []responseStep {
	made, pdf := rv.Copy != nil, rv.Copy != nil && rv.Copy.FinalPDFFileID != ""
	step := func(label string, done, current bool, note string) responseStep {
		st := stNone
		switch {
		case done:
			st = stDone
		case current:
			st = stProgress
		}
		return responseStep{Label: label, Status: st, Word: statusWord(st), Note: note}
	}
	editNote := "Edits you save in the editor come back here as firm answers."
	if len(rv.Unread) > zero {
		editNote = "Some answers couldn't be read back. See the list below."
	}
	return []responseStep{
		step("Make the response", made, !made, ""),
		step("Edit the working copy", pdf || rv.Served, made && !pdf && !rv.Served, editNote),
		step("Make the final PDF", pdf || rv.Served, made && !pdf && !rv.Served, ""),
		step("Mark served", rv.Served, pdf && !rv.Served, ""),
	}
}

func timeText(t *time.Time, loc *time.Location) string {
	if t == nil {
		return ""
	}
	return t.In(loc).Format("Jan 2, 2006 3:04 PM")
}

// importableFiles is the matter's DOCX files and PDFs, newest first. A list the core
// can't give reads as none, and the upload still works.
func (s *Server) importableFiles(ctx context.Context, tok, matterID string) []matterFile {
	all, err := listAll[coreFile](ctx, s, "/api/v1/files", url.Values{"matter_id": {matterID}}, tok)
	if err != nil {
		return []matterFile{}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].CreatedAt > all[j].CreatedAt })
	out := []matterFile{}
	for _, f := range all {
		if f.TrashedAt != nil || f.Library || f.matter() != matterID {
			continue
		}
		ext := strings.ToLower(strings.TrimPrefix(f.Extension, "."))
		if ext == "" {
			ext = strings.ToLower(strings.TrimPrefix(path.Ext(f.Name), "."))
		}
		if ext != "docx" && ext != "pdf" {
			continue
		}
		added := f.CreatedAt
		if i := strings.IndexByte(added, 'T'); i > zero {
			added = added[:i]
		}
		out = append(out, matterFile{ID: f.ID, Name: f.Name, Added: added})
	}
	return out
}

// responsePage draws /sets/{id}/response.
func (s *Server) responsePage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m, err := s.requireMatter(ctx, v.Token, set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ctxTok := contextToken(r)
	rv, err := s.buildResponseView(ctx, v, set, m, ctxTok)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rv.Back = pageLink(ctxTok, "/sets/"+set.ID)
	rv.Ret = "/sets/" + set.ID + "/response"
	rv.Upload = Prefix + "/api/sets/" + set.ID + "/response/imports/upload?" + url.Values{"context": {ctxTok}}.Encode()
	var actions []action
	a, ok := responseNextAction(rv)
	if ok {
		actions = append(actions, a)
	}
	rv.Actions = responseActions(rv, a)
	s.page(w, r, v, "response", pageHead{Title: "Response", Subtitle: set.Title + " | " + matterLine(m), Nav: "sets", Actions: actions}, &m, rv)
}

// responseNextAction is the page's one primary step.
func responseNextAction(rv responseView) (action, bool) {
	ret := "/sets/" + rv.SetID + "/response"
	switch rv.Status {
	case respNone:
		// C01: a flagged parse offers the correction step; a clean set makes the
		// working copy.
		switch rv.ParseBlocked {
		case "empty":
			return action{Label: "Fix the requests", Kind: "primary", Href: "/sets/" + rv.SetID + "?tab=requests"}, true
		case "partial":
			return action{Label: "Mark requests reviewed", Kind: "primary", API: "sets/" + rv.SetID + "/requests-reviewed", Return: ret}, true
		}
		return action{Label: "Make the response", Kind: "primary", API: "sets/" + rv.SetID + "/export", Return: ret + "?message=" + url.QueryEscape("The working copy is in the matter.")}, true
	case respCopy:
		// C01: a set whose requests did not parse completely or whose responses are
		// all placeholders is not finalized; the notice above the steps says what
		// still stands.
		if rv.ParseBlocked != "" || rv.ResponsesEmpty {
			return action{}, false
		}
		return action{Label: "Make final PDF", Kind: "primary", API: "sets/" + rv.SetID + "/final-pdf", Return: ret + "?message=" + url.QueryEscape("The final PDF is in the matter."),
			Fields: map[string]string{"file_id": rv.Copy.FileID}}, true
	case respPDF:
		if !rv.CanServe {
			return action{}, false
		}
		return action{Label: "Mark served", Kind: "primary", API: "sets/" + rv.SetID + "/serve", Return: ret + "?message=" + url.QueryEscape("The set is marked served.")}, true
	case respServed:
		if rv.HasSupplements {
			return action{Label: "Make supplemental answers", Kind: "primary", API: "sets/" + rv.SetID + "/export-supplemental", Return: ret + "?message=" + url.QueryEscape("The supplemental answers are in the matter.")}, true
		}
	}
	return action{}, false
}

// getResponse is the response page as JSON.
func (s *Server) getResponse(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m, err := s.requireMatter(ctx, v.Token, set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rv, err := s.buildResponseView(ctx, v, set, m, contextToken(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rv)
}

// readBackInput is the body readBackResponse reads.
type readBackInput struct {
	Kind string `json:"kind" enum:"response,supplemental"`
}

// readBackResponse reads the working copy again now, whatever version was read last.
func (s *Server) readBackResponse(w http.ResponseWriter, r *http.Request, v viewer) {
	var in readBackInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	kind := in.Kind
	if kind == "" {
		kind = copyResponse
	}
	if kind != copyResponse && kind != copySupplemental {
		s.fail(w, r, unprocessable("kind is response or supplemental", nil))
		return
	}
	c, ok, err := s.latestCopy(ctx, set.ID, kind)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !ok {
		s.fail(w, r, conflict("make the response first; there is no working copy to read"))
		return
	}
	sum, err := s.readBackCopy(ctx, v.Token, c.ID, true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, sum)
}

// noteFinalPDF records the final PDF made from a working copy version, so the response
// page can show it. If a newer version of the working copy was already read back, the
// older conversion does not reinstate final-PDF readiness.
func (s *Server) noteFinalPDF(ctx context.Context, setID, sourceID, srcVerID string, srcVerNum int, pdfID string) {
	if s.c.DB == nil || pdfID == "" {
		return
	}
	now := s.now()
	if _, err := s.c.DB.ExecContext(ctx, `
UPDATE response_copies
   SET final_pdf_file_id = $3, final_pdf_at = $4, final_pdf_version_id = $5, updated_at = $4
 WHERE set_id = $1 AND file_id = $2
   AND ($6 = 0 OR version_number <= $6)`,
		setID, sourceID, pdfID, now, srcVerID, srcVerNum); err != nil {
		s.logf("discovery: note final PDF: %v", err)
	}
}

// importInput is the body previewResponseImport reads.
type importInput struct {
	FileID string `json:"file_id"`
}

// previewResponseImport reads a matter file and stores the match preview.
func (s *Server) previewResponseImport(w http.ResponseWriter, r *http.Request, v viewer) {
	var in importInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if strings.TrimSpace(in.FileID) == "" {
		s.fail(w, r, unprocessable("Pick a document to import.", nil))
		return
	}
	f, err := s.requireFileOnMatter(ctx, v.Token, set.MatterID, in.FileID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.finishImport(w, r, v, set, f)
}

// uploadResponseImport publishes an uploaded DOCX or PDF on the matter (for every firm
// user, as a draft) and previews it.
func (s *Server) uploadResponseImport(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	mb, err := s.intSetting(ctx, "upload_max_mb")
	if err != nil || mb < one {
		mb = fallbackUploadMB
	}
	name, media, data, err := readImportUpload(w, r, int64(mb)<<megabyteShift)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ext := strings.ToLower(path.Ext(name))
	if ext != ".docx" && ext != ".pdf" {
		s.fail(w, r, unprocessable("Pick a DOCX or a PDF.", nil))
		return
	}
	f, err := s.publishMatterFile(ctx, v.Token, set.MatterID, name, media, data, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if f.Name == "" {
		f.Name = name
	}
	if f.Extension == "" {
		f.Extension = ext
	}
	s.finishImport(w, r, v, set, f)
}

// finishImport starts the preview and answers with it, or goes to its page.
func (s *Server) finishImport(w http.ResponseWriter, r *http.Request, v viewer, set setRow, f coreFile) {
	ri, err := s.startImport(r.Context(), v, set, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if wantsPage(r) != "" {
		u := Prefix + "/sets/" + set.ID + "/response/imports/" + ri.ID + "?" + url.Values{"context": {contextToken(r)}}.Encode()
		http.Redirect(w, r, u, http.StatusSeeOther)
		return
	}
	writeJSON(w, http.StatusCreated, ri)
}

// readImportUpload reads the upload: the "file" part of a multipart form (parsed whole,
// so the page's return field is read too), or the raw body named by ?name=.
func readImportUpload(w http.ResponseWriter, r *http.Request, limit int64) (name, media string, data []byte, err error) {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct == "multipart/form-data" {
		if err := parseForm(r); err != nil {
			return "", "", nil, unprocessable("the form could not be read", nil)
		}
		file, hdr, err := r.FormFile("file")
		if err != nil {
			return "", "", nil, unprocessable("Pick a file to upload.", nil)
		}
		defer file.Close()
		if data, err = io.ReadAll(file); err != nil {
			return "", "", nil, err
		}
		name = hdr.Filename
		media, _, _ = mime.ParseMediaType(hdr.Header.Get("Content-Type"))
	} else {
		name, media = r.URL.Query().Get("name"), ct
		if data, err = io.ReadAll(r.Body); err != nil {
			return "", "", nil, err
		}
	}
	name = path.Base(strings.TrimSpace(strings.ReplaceAll(name, "\\", "/")))
	if name == "" || name == "." || name == "/" {
		return "", "", nil, unprocessable("the file needs a name", nil)
	}
	if len(data) == zero {
		return "", "", nil, unprocessable("the file is empty", nil)
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".docx":
		media = docxMedia
	case ".pdf":
		media = "application/pdf"
	}
	return name, media, data, nil
}

// getResponseImport is one import preview.
func (s *Server) getResponseImport(w http.ResponseWriter, r *http.Request, v viewer) {
	set, err := s.requireSet(r.Context(), v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ri, err := s.loadImport(r.Context(), set.ID, r.PathValue("iid"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, ri)
}

// loadImportInput is the body loadResponseImport reads.
type loadImportInput struct {
	QuestionIDs []string `json:"question_ids"`
	All         bool     `json:"all"`
}

// loadResponseImport loads the matches staff checked (or, with all, every one that
// differs) and marks the import loaded.
func (s *Server) loadResponseImport(w http.ResponseWriter, r *http.Request, v viewer) {
	var in loadImportInput
	if err := bind(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ri, err := s.loadImport(ctx, set.ID, r.PathValue("iid"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pick := map[string]bool{}
	for _, id := range in.QuestionIDs {
		pick[id] = true
	}
	n, err := s.loadImportAnswers(ctx, v, set, ri, pick, in.All)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ri, err = s.loadImport(ctx, set.ID, ri.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"loaded": n, "import": ri})
}

// discardResponseImport drops a preview without loading anything.
func (s *Server) discardResponseImport(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.c.DB.ExecContext(ctx, `UPDATE response_imports SET status = 'discarded' WHERE id = $1 AND set_id = $2 AND status = 'preview'`,
		r.PathValue("iid"), set.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == int64(zero) {
		s.fail(w, r, conflict("only an import waiting to load can be discarded"))
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"discarded": true})
}

// importRow is one match on the import page.
type importRow struct {
	importMatch
	Check bool
}

// importPage draws one import preview.
func (s *Server) importPage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m, err := s.requireMatter(ctx, v.Token, set.MatterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ri, err := s.loadImport(ctx, set.ID, r.PathValue("iid"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ctxTok := contextToken(r)
	rows := make([]importRow, zero, len(ri.Matches))
	for _, mt := range ri.Matches {
		rows = append(rows, importRow{importMatch: mt, Check: mt.Differs && !mt.Loaded})
	}
	where := "firm answers"
	if ri.Target == importSupplements {
		where = "supplements"
	}
	s.page(w, r, v, "response-import", pageHead{Title: "Check the import", Subtitle: set.Title + " | " + matterLine(m), Nav: "sets"}, &m, map[string]any{
		"SetID": set.ID, "Import": ri, "Rows": rows, "Where": where,
		"Back": pageLink(ctxTok, "/sets/"+set.ID+"/response"),
		"Ret":  "/sets/" + set.ID + "/response",
	})
}
