package discovery

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// The submit notice reaches everyone on the notify list, one notification each.
func TestNotifyReachesWholeList(t *testing.T) {
	var mu sync.Mutex
	var got []map[string]any
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/modules/"+ID+"/settings":
			_ = json.NewEncoder(w).Encode([]map[string]string{{"key": "notify_on_submit", "value": "user-a, user-b,"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/notifications":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			got = append(got, body)
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{}`))
		default:
			http.Error(w, `{"code":"not_found"}`, http.StatusNotFound)
		}
	}))
	t.Cleanup(core.Close)
	s := &Server{c: Config{Core: core.URL, HTTP: core.Client(), Now: func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) }}}
	if err := s.notifySubmit(context.Background(), "", "m-1", "set-1"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0]["user_id"] != "user-a" || got[1]["user_id"] != "user-b" {
		t.Fatalf("notifications: %#v", got)
	}
	if got[0]["kind"] != ID+".client_submitted" || got[0]["link"] != "/modules/"+ID+"/sets/set-1" {
		t.Fatalf("notification body: %#v", got[0])
	}
}

// "Today" is the firm's day: at 03:00 UTC on January 2 it is still January 1 in Chicago.
func TestFirmNowUsesFirmTimeZone(t *testing.T) {
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/firm-profile" {
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "Example Law LLC", "time_zone": "America/Chicago"})
			return
		}
		http.Error(w, `{"code":"not_found"}`, http.StatusNotFound)
	}))
	t.Cleanup(core.Close)
	s := &Server{c: Config{Core: core.URL, HTTP: core.Client(), Now: func() time.Time { return time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC) }}}
	if got := s.firmNow(context.Background(), "").Format(time.DateOnly); got != "2026-01-01" {
		t.Fatalf("firm day %s", got)
	}
	if got := s.firmToday(context.Background(), ""); got != "January 1, 2026" {
		t.Fatalf("letter date %s", got)
	}
}
