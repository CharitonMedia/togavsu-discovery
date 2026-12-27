package discovery

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// PDFs come from the core's conversion (editor:run), never drawn by hand, so long text
// wraps the way the document does.

var errNeedsEditor = &inputError{Status: http.StatusConflict, Code: "needs_editor",
	Msg: "Making a PDF needs the editor:run permission. Ask an admin to approve it for Discovery."}

// convertToPDF asks the core for a PDF copy of a file, linked to its source.
func (s *Server) convertToPDF(ctx context.Context, tok, fileID string) (coreFile, error) {
	var out struct {
		File coreFile `json:"file"`
	}
	err := s.call(ctx, http.MethodPost, "/api/v1/files/"+url.PathEscape(fileID)+"/conversions", tok, map[string]string{"format": "pdf"}, &out)
	if isCode(err, "scope_denied") || isStatus(err, http.StatusForbidden) {
		return coreFile{}, errNeedsEditor
	}
	return out.File, err
}

// clientFormLines is the printable client form: each question in plain words with what a
// full answer needs and room to write.
func clientFormLines(set setRow) []string {
	lines := []string{set.Title, ""}
	if ins := strings.TrimSpace(set.Instructions); ins != "" {
		lines = append(lines, "Instructions", ins, "")
	}
	if defs := strings.TrimSpace(set.Definitions); defs != "" {
		lines = append(lines, "Definitions", defs, "")
	}
	for _, q := range set.Questions {
		text := strings.TrimSpace(q.PlainText)
		if text == "" {
			text = strings.TrimSpace(q.ExactText)
		}
		lines = append(lines, "Question "+q.Number, text)
		if text != strings.TrimSpace(q.ExactText) {
			lines = append(lines, "As written: "+strings.TrimSpace(q.ExactText))
		}
		if hint := strings.TrimSpace(q.ValidationHint); hint != "" {
			lines = append(lines, "A full answer includes: "+hint)
		}
		lines = append(lines, "Your answer:", "", "", "", "")
	}
	// One paragraph per line, so sub-parts keep their own lines.
	return strings.Split(strings.Join(lines, "\n"), "\n")
}

// clientFormPDF publishes the client form as DOCX on the matter and converts it to PDF.
func (s *Server) clientFormPDF(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	set, err := s.requireSet(ctx, v.Token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if set.Direction != "requests_received" {
		s.fail(w, r, conflict("the client form is for requests received"))
		return
	}
	// C01: an empty or unreviewed partial parse never produces a client form PDF.
	if err := requestsGuard(set); err != nil {
		s.fail(w, r, err)
		return
	}
	// Staff and attorneys have the same access (PRD-2 section 1): the form is a draft every
	// firm user can open.
	src, err := s.publishMatterFile(ctx, v.Token, set.MatterID, set.Title+"-client-form.docx", docxMedia, buildDOCX(clientFormLines(set)), false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pdf, err := s.convertToPDF(ctx, v.Token, src.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusCreated, map[string]any{"file_id": pdf.ID, "source_file_id": src.ID})
}

// finalPDFInput is the body finalPDF reads.
type finalPDFInput struct {
	FileID string `json:"file_id"`
}

// finalPDF makes a PDF of an export on the set's matter through the core conversion.
func (s *Server) finalPDF(w http.ResponseWriter, r *http.Request, v viewer) {
	var in finalPDFInput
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
	// C01: the final PDF goes out the door, so it is never made from an empty set,
	// from a set whose split did not read the document completely, or from a set whose
	// responses are all still unpopulated placeholders.
	if err := requestsGuard(set); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.finalizationGuard(ctx, set); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.requireFileOnMatter(ctx, v.Token, set.MatterID, in.FileID); err != nil {
		s.fail(w, r, err)
		return
	}
	var srcVerID string
	var srcVerNum int
	if vs, err := s.versions(ctx, v.Token, in.FileID); err == nil {
		for _, fv := range vs {
			if fv.Number > srcVerNum {
				srcVerID, srcVerNum = fv.ID, fv.Number
			}
		}
	}
	pdf, err := s.convertToPDF(ctx, v.Token, in.FileID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.noteFinalPDF(ctx, set.ID, in.FileID, srcVerID, srcVerNum, pdf.ID) // the response page shows the final PDF
	s.done(w, r, http.StatusCreated, map[string]any{"file_id": pdf.ID, "source_file_id": in.FileID})
}
