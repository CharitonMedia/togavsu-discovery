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
		ID   string `json:"id"`
		Kind string `json:"kind"`
	}
	list, err := listAll[rendition](ctx, s, "/api/v1/files/"+url.PathEscape(fileID)+"/renditions", nil, tok)
	if err != nil {
		return "", err
	}
	var id string
	for _, r := range list {
		if r.Kind == "markdown" {
			id = r.ID
			break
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
	st, err := s.settings(ctx)
	if err != nil {
		return err
	}
	raw := strings.TrimSpace(st["notify_on_submit"])
	// CORE-03 createNotification: kind, title, link required; exactly one of user_id,
	// audience or recipient_roles. Link must be under /modules/{id}/ or /portal/{id}/.
	body := map[string]any{
		"kind":      ID + ".client_submitted",
		"matter_id": matterID,
		"title":     "Client submitted discovery answers",
		"link":      "/modules/" + ID + "/sets/" + setID,
	}
	if raw != "" {
		var users []string
		for _, p := range strings.Split(raw, ",") {
			p = strings.TrimSpace(p)
			if p != "" {
				users = append(users, p)
			}
		}
		if len(users) >= one {
			body["user_id"] = users[zero]
		} else {
			body["audience"] = "matter_team"
		}
	} else {
		body["audience"] = "matter_team"
	}
	// Service principal (no viewer token): clients cannot createNotification.
	_ = tok
	return s.call(ctx, http.MethodPost, "/api/v1/notifications", "", body, nil)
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
	body := map[string]any{"task": task, "input": input, "matter_id": matterID}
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
