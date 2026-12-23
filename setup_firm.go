package discovery

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

// The firm block: the firm's name, address, phone and email from the core's firm
// profile, and the attorneys with bar numbers, which only Discovery keeps. Templates use
// it through {{firm_block}}, {{signature_block}} and the single fields beside them.

type firmAttorney struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	BarNumber string `json:"bar_number"`
	Email     string `json:"email"`
	Phone     string `json:"phone"`
}

// firmBlock is what the firm block knows. Readable is false when the core's firm profile
// can't be read (Discovery lacks firm:read), and Reason says why in plain words.
type firmBlock struct {
	Name      string         `json:"firm_name"`
	Address   string         `json:"firm_address"`
	Phone     string         `json:"firm_phone"`
	Email     string         `json:"firm_email"`
	Readable  bool           `json:"profile_readable"`
	Reason    string         `json:"profile_reason,omitempty"`
	Attorneys []firmAttorney `json:"attorneys"`
}

// Missing lists what the firm block still needs, in plain words.
func (f firmBlock) Missing() []string {
	var out []string
	if !f.Readable {
		out = append(out, "the firm profile")
	} else {
		for _, p := range []struct{ v, name string }{{f.Name, "the firm name"}, {f.Address, "the address"}, {f.Phone, "the phone"}, {f.Email, "the email"}} {
			if strings.TrimSpace(p.v) == "" {
				out = append(out, p.name)
			}
		}
	}
	barred := false
	for _, a := range f.Attorneys {
		if strings.TrimSpace(a.BarNumber) != "" {
			barred = true
		}
	}
	if !barred {
		out = append(out, "an attorney with a bar number")
	}
	return out
}

// Done reports whether the firm block has everything a filing needs.
func (f firmBlock) Done() bool { return len(f.Missing()) == zero }

// Lines is the firm block as lines: name, address lines, phone, email.
func (f firmBlock) Lines() []string {
	var out []string
	for _, v := range []string{f.Name, f.Address, f.Phone, f.Email} {
		for _, l := range strings.Split(v, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				out = append(out, l)
			}
		}
	}
	return out
}

// attorneyLine is one attorney as a signature line: "Jordan Testwell, Bar No. 12345".
func attorneyLine(a firmAttorney) string {
	if b := strings.TrimSpace(a.BarNumber); b != "" {
		return strings.TrimSpace(a.Name) + ", Bar No. " + b
	}
	return strings.TrimSpace(a.Name)
}

// SignatureLines is each attorney with a bar number, then the firm block.
func (f firmBlock) SignatureLines() []string {
	var out []string
	for _, a := range f.Attorneys {
		out = append(out, attorneyLine(a))
	}
	return append(out, f.Lines()...)
}

// firmBlockFields is the firm block as merge fields.
func (f firmBlock) fields() map[string]string {
	first := firmAttorney{}
	if len(f.Attorneys) > zero {
		first = f.Attorneys[zero]
	}
	return map[string]string{
		"firm_block":      strings.Join(f.Lines(), "\n"),
		"firm_name":       f.Name,
		"firm_address":    f.Address,
		"firm_phone":      f.Phone,
		"firm_email":      f.Email,
		"signature_block": strings.Join(f.SignatureLines(), "\n"),
		"attorney_name":   strings.TrimSpace(first.Name),
		"bar_number":      strings.TrimSpace(first.BarNumber),
	}
}

const profileUnreadable = "Discovery can't read the core's firm profile yet. An admin approves firm read access for Discovery on the core's Modules tab."

// loadFirmBlock reads the firm profile as the viewer and the attorneys from the module.
func (s *Server) loadFirmBlock(ctx context.Context, tok string) (firmBlock, error) {
	var fb firmBlock
	p, err := s.firm(ctx, tok)
	switch {
	case err == nil:
		fb.Name, fb.Address, fb.Phone, fb.Email, fb.Readable = strings.TrimSpace(p.Name), strings.TrimSpace(p.Address), strings.TrimSpace(p.Phone), strings.TrimSpace(p.Email), true
	case isCode(err, "scope_denied") || isStatus(err, http.StatusForbidden) || isStatus(err, http.StatusNotFound) || errors.Is(err, errNoCore):
		fb.Reason = profileUnreadable
	default:
		s.logf("discovery: firm profile: %v", err)
		fb.Reason = "Discovery can't reach the core's firm profile right now."
	}
	att, err := s.loadAttorneys(ctx)
	if err != nil {
		return fb, err
	}
	fb.Attorneys = att
	return fb, nil
}

func (s *Server) loadAttorneys(ctx context.Context) ([]firmAttorney, error) {
	rows, err := s.c.DB.QueryContext(ctx, `SELECT id, name, bar_number, email, phone FROM setup_attorneys ORDER BY sort_order, name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []firmAttorney{}
	for rows.Next() {
		var a firmAttorney
		if err := rows.Scan(&a.ID, &a.Name, &a.BarNumber, &a.Email, &a.Phone); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Server) getFirmBlock(w http.ResponseWriter, r *http.Request, v viewer) {
	fb, err := s.loadFirmBlock(r.Context(), v.Token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"firm_block": fb, "done": fb.Done(), "missing": fb.Missing(), "fields": fb.fields()})
}

// attorneyInput is the body addFirmAttorney and updateFirmAttorney read.
type attorneyInput struct {
	Name      string `json:"name"`
	BarNumber string `json:"bar_number"`
	Email     string `json:"email"`
	Phone     string `json:"phone"`
}

func (in attorneyInput) clean() (attorneyInput, error) {
	in.Name, in.BarNumber, in.Email, in.Phone = strings.TrimSpace(in.Name), strings.TrimSpace(in.BarNumber), strings.TrimSpace(in.Email), strings.TrimSpace(in.Phone)
	if in.Name == "" {
		return in, unprocessable("Add the attorney's name.", map[string]any{"field": "name"})
	}
	return in, nil
}

func (s *Server) addFirmAttorney(w http.ResponseWriter, r *http.Request, v viewer) {
	var in attorneyInput
	err := bind(r, &in)
	if err == nil {
		in, err = in.clean()
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	id := s.id()
	_, err = s.c.DB.ExecContext(r.Context(), `
INSERT INTO setup_attorneys (id, name, bar_number, email, phone, sort_order, updated_by, updated_at)
VALUES ($1,$2,$3,$4,$5,(SELECT COALESCE(MAX(sort_order),0)+1 FROM setup_attorneys),$6,$7)`,
		id, in.Name, in.BarNumber, in.Email, in.Phone, setupUser(v.UserID), s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusCreated, map[string]any{"id": id, "message": "Attorney added"})
}

func (s *Server) updateFirmAttorney(w http.ResponseWriter, r *http.Request, v viewer) {
	var in attorneyInput
	err := bind(r, &in)
	if err == nil {
		in, err = in.clean()
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.c.DB.ExecContext(r.Context(), `
UPDATE setup_attorneys SET name = $2, bar_number = $3, email = $4, phone = $5, updated_by = $6, updated_at = $7 WHERE id = $1`,
		r.PathValue("id"), in.Name, in.BarNumber, in.Email, in.Phone, setupUser(v.UserID), s.now())
	if err == nil {
		err = setupOneRow(res)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"id": r.PathValue("id"), "message": "Attorney saved"})
}

func (s *Server) removeFirmAttorney(w http.ResponseWriter, r *http.Request, v viewer) {
	res, err := s.c.DB.ExecContext(r.Context(), `DELETE FROM setup_attorneys WHERE id = $1`, r.PathValue("id"))
	if err == nil {
		err = setupOneRow(res)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.done(w, r, http.StatusOK, map[string]any{"id": r.PathValue("id"), "message": "Attorney removed"})
}

// setupOneRow is notFound when a write changed no row.
func setupOneRow(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == int64(zero) {
		return notFound()
	}
	return nil
}

// setupUser is NULL for an empty string, for user columns that reference core.users.
func setupUser(v string) sql.NullString {
	return sql.NullString{String: v, Valid: v != ""}
}
