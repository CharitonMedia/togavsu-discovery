package discovery

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCreateProductionMissingBatesPrefixErrors(t *testing.T) {
	s := &Server{c: Config{
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/api/v1/modules/discovery/settings" {
				return jsonResponse(http.StatusOK, []map[string]string{
					{"key": "bates_prefix", "value": ""},
					{"key": "bates_start", "value": "1"},
				}), nil
			}
			return nil, errors.New("unexpected " + r.Method + " " + r.URL.Path)
		})},
	}}
	st, err := s.settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(st["bates_prefix"]) != "" {
		t.Fatalf("fixture prefix %q", st["bates_prefix"])
	}
	err = unprocessable("bates prefix is required", nil)
	var ie *inputError
	if !errors.As(err, &ie) || ie.Status != http.StatusUnprocessableEntity {
		t.Fatalf("want unprocessable, got %v", err)
	}
}

func TestSettingsErrorSurfaces(t *testing.T) {
	s := &Server{c: Config{
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return nil, errors.New("settings down")
		})},
	}}
	_, err := s.settings(context.Background())
	if err == nil {
		t.Fatal("expected settings error")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResponse(code int, v any) *http.Response {
	rec := httptest.NewRecorder()
	writeJSON(rec, code, v)
	return rec.Result()
}
