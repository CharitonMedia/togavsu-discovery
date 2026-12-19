package discovery

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func (s *Server) publishMatterFile(ctx context.Context, tok, matterID, name, mediaType string, data []byte, attorneyOnly bool) (coreFile, error) {
	up, err := s.stageUpload(ctx, tok, name, mediaType, matterID, false, data)
	if err != nil {
		return coreFile{}, err
	}
	// Publish has no status field (DisallowUnknownFields); set draft after create.
	body := map[string]any{"upload_id": up, "name": name, "matter_id": matterID}
	if attorneyOnly {
		body["attorney_only"] = true
	}
	var f coreFile
	if err = s.call(ctx, http.MethodPost, "/api/v1/files", tok, body, &f); err != nil {
		return coreFile{}, err
	}
	if f, err = s.markStatus(ctx, tok, f.ID, "draft"); err != nil {
		return coreFile{}, err
	}
	return f, nil
}

func (s *Server) trashFile(ctx context.Context, tok, fileID string) error {
	return s.call(ctx, http.MethodPost, "/api/v1/files/"+url.PathEscape(fileID)+"/trash", tok, map[string]any{}, nil)
}

func (s *Server) markdownRendition(ctx context.Context, tok, fileID string) (string, error) {
	type rendition struct {
		ID        string `json:"id"`
		Kind      string `json:"kind"`
		VersionID string `json:"file_version_id"`
		Number    int    `json:"number"`
	}
	list, err := listAll[rendition](ctx, s, "/api/v1/files/"+url.PathEscape(fileID)+"/renditions", nil, tok)
	if err != nil {
		return "", err
	}
	// The newest Markdown copy wins: the latest version's, then the highest number. Doc
	// Tender files a new copy when the source changes, and the old one stays listed.
	versionNumber := map[string]int{}
	if vs, err := s.versions(ctx, tok, fileID); err == nil {
		for _, v := range vs {
			versionNumber[v.ID] = v.Number
		}
	}
	var id string
	bestVersion, bestNumber := -one, -one
	for _, r := range list {
		if r.Kind != "markdown" {
			continue
		}
		vn := versionNumber[r.VersionID]
		if vn > bestVersion || (vn == bestVersion && r.Number > bestNumber) {
			id, bestVersion, bestNumber = r.ID, vn, r.Number
		}
	}
	if id == "" {
		return "", unprocessable("this file has no Markdown rendition from Doc Tender yet", nil)
	}
	resp, err := s.request(ctx, http.MethodGet, "/api/v1/files/"+url.PathEscape(fileID)+"/renditions/"+url.PathEscape(id), tok, nil, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (s *Server) downloadFileBytes(ctx context.Context, tok, fileID string) ([]byte, error) {
	_, b, err := s.currentVersion(ctx, tok, fileID)
	return b, err
}

func (s *Server) notifySubmit(ctx context.Context, tok, matterID, setID string) error {
	_ = tok // service principal: clients cannot createNotification
	return s.notifySet(ctx, matterID, setID, ".client_submitted", "Client submitted discovery answers")
}

// notifySet tells the notify_on_submit list (comma-separated user ids), one notification
// per person, or the matter team when the list is empty. It runs as the service
// principal, because the client who triggers it cannot create notifications.
func (s *Server) notifySet(ctx context.Context, matterID, setID, kind, title string) error {
	st, err := s.settings(ctx)
	if err != nil {
		return err
	}
	// CORE-03 createNotification: kind, title, link required; exactly one of user_id,
	// audience or recipient_roles. Link must be under /modules/{id}/ or /portal/{id}/.
	base := func() map[string]any {
		return map[string]any{"kind": ID + kind, "matter_id": matterID, "title": title, "link": "/modules/" + ID + "/sets/" + setID}
	}
	var users []string
	for _, p := range strings.Split(st["notify_on_submit"], ",") {
		if p = strings.TrimSpace(p); p != "" {
			users = append(users, p)
		}
	}
	if len(users) == zero {
		body := base()
		body["audience"] = "matter_team"
		return s.call(ctx, http.MethodPost, "/api/v1/notifications", "", body, nil)
	}
	var firstErr error
	for _, u := range users {
		body := base()
		body["user_id"] = u
		if err := s.call(ctx, http.MethodPost, "/api/v1/notifications", "", body, nil); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *Server) aiCall(ctx context.Context, tok, task, matterID string, input map[string]any) (string, error) {
	if s.c.AICall != nil {
		return s.c.AICall(ctx, tok, task, matterID, input)
	}
	var out struct {
		Output struct {
			Content string `json:"content"`
			Text    string `json:"text"`
		} `json:"output"`
		Content string `json:"content"`
		Text    string `json:"text"`
	}
	body := map[string]any{"task": task, "input": input}
	if matterID != "" { // a firm task, such as reading local rules, has no matter
		body["matter_id"] = matterID
	}
	if err := s.call(ctx, http.MethodPost, "/api/v1/ai/calls", tok, body, &out); err != nil {
		return "", err
	}
	if out.Output.Content != "" {
		return out.Output.Content, nil
	}
	if out.Output.Text != "" {
		return out.Output.Text, nil
	}
	if out.Content != "" {
		return out.Content, nil
	}
	return out.Text, nil
}
