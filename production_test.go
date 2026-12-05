package discovery

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu-discovery/internal/modkit"
)

func TestConcurrentProductionsSamePrefixNoOverlap(t *testing.T) {
	db := openEventDB(t)
	s := &Server{c: Config{
		DB:   db,
		Core: "http://core.test",
		Now:  func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) },
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/api/v1/modules/discovery/settings" {
				return jsonResponse(http.StatusOK, []map[string]string{
					{"key": "bates_prefix", "value": "EX"},
					{"key": "bates_start", "value": "1"},
				}), nil
			}
			return jsonResponse(http.StatusNotFound, map[string]string{"code": "not_found"}), nil
		})},
	}}
	suf := modkit.RandomHex()[:8]
	userID := "u-" + suf
	matterID := "m-" + suf
	f1, f2 := "file-a-"+suf, "file-b-"+suf
	if _, err := db.Exec(`INSERT INTO core.users (id) VALUES ($1)`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO core.matters (id) VALUES ($1)`, matterID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{f1, f2} {
		if _, err := db.Exec(`INSERT INTO core.files (id) VALUES ($1)`, id); err != nil {
			t.Fatal(err)
		}
	}
	fileIDs := []string{f1, f2}
	type result struct {
		first, last int
		err         error
	}
	results := make([]result, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i].first, results[i].last, results[i].err = allocateOnePageProduction(t, s, matterID, userID, "EX", fileIDs[i])
		}(i)
	}
	wg.Wait()
	for i, r := range results {
		if r.err != nil {
			t.Fatalf("goroutine %d: %v", i, r.err)
		}
	}
	if results[0].first == results[1].first {
		t.Fatalf("overlapping starts: %#v", results)
	}
	a, b := results[0], results[1]
	if a.first <= b.last && b.first <= a.last {
		t.Fatalf("ranges overlap: %#v", results)
	}
}

func allocateOnePageProduction(t *testing.T, s *Server, matterID, userID, prefix, fileID string) (first, last int, err error) {
	t.Helper()
	ctx := context.Background()
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, batesLockKey(matterID, prefix)); err != nil {
		return 0, 0, err
	}
	start, err := s.nextBatesStartTx(ctx, tx, matterID, prefix)
	if err != nil {
		return 0, 0, err
	}
	first, last = start, start
	if err := s.refuseBatesOverlapTx(ctx, tx, matterID, prefix, first, last); err != nil {
		return 0, 0, err
	}
	pid, itemID := s.id(), s.id()
	now := s.now()
	if _, err := tx.ExecContext(ctx, `
INSERT INTO productions (id, matter_id, name, bates_prefix, bates_start, created_by, created_at, status)
VALUES ($1,$2,'race',$3,$4,$5,$6,'active')`, pid, matterID, prefix, start, userID, now); err != nil {
		return 0, 0, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO production_items (id, production_id, file_id, position, bates_number, bates_first, bates_last, stamped_file_id)
VALUES ($1,$2,$3,0,$4,$5,$6,NULL)`, itemID, pid, fileID, formatBatesNumber(prefix, first), first, last); err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return first, last, nil
}

func TestFailProductionPublishReleasesRangeAndServeRefuses(t *testing.T) {
	db := openEventDB(t)
	suf := modkit.RandomHex()[:8]
	userID := "u-" + suf
	matterID := "m-" + suf
	srcFile := "src-" + suf
	stampedLive := "stamp-live-" + suf
	stampedDead := "stamp-dead-" + suf
	if _, err := db.Exec(`INSERT INTO core.users (id) VALUES ($1)`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO core.matters (id) VALUES ($1)`, matterID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{srcFile, stampedLive, stampedDead} {
		if _, err := db.Exec(`INSERT INTO core.files (id) VALUES ($1)`, id); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	pid := "prod-" + suf
	itemID := "item-" + suf
	if _, err := db.Exec(`
INSERT INTO productions (id, matter_id, name, bates_prefix, bates_start, created_by, created_at, status)
VALUES ($1,$2,'Half',$3,1,$4,$5,'active')`, pid, matterID, "EX", userID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO production_items (id, production_id, file_id, position, bates_number, bates_first, bates_last, stamped_file_id)
VALUES ($1,$2,$3,0,'EX0001',1,1,$4)`, itemID, pid, srcFile, stampedLive); err != nil {
		t.Fatal(err)
	}

	trashed := map[string]bool{}
	s := &Server{c: Config{
		DB:   db,
		Core: "http://core.test",
		Now:  func() time.Time { return now },
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/v1/matters/"+matterID:
				return jsonResponse(http.StatusOK, map[string]any{"id": matterID, "name": "Sample v. Placeholder"}), nil
			case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/files/"):
				id := strings.TrimPrefix(r.URL.Path, "/api/v1/files/")
				body := map[string]any{"id": id, "matter_id": matterID}
				if trashed[id] {
					body["trashed_at"] = now.Format(time.RFC3339)
				}
				return jsonResponse(http.StatusOK, body), nil
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/trash"):
				id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/files/"), "/trash")
				trashed[id] = true
				return jsonResponse(http.StatusOK, map[string]any{}), nil
			case r.Method == http.MethodGet && r.URL.Path == "/api/v1/modules/discovery/settings":
				return jsonResponse(http.StatusOK, []map[string]string{
					{"key": "bates_prefix", "value": "EX"},
					{"key": "bates_start", "value": "1"},
				}), nil
			default:
				return jsonResponse(http.StatusNotFound, map[string]string{"code": "not_found"}), nil
			}
		})},
	}}

	s.failProductionPublish(context.Background(), "tok", pid, []string{stampedLive})
	var status string
	var stamped sql.NullString
	if err := db.QueryRow(`SELECT status FROM productions WHERE id = $1`, pid).Scan(&status); err != nil || status != "failed" {
		t.Fatalf("status=%q err=%v", status, err)
	}
	if err := db.QueryRow(`SELECT stamped_file_id FROM production_items WHERE id = $1`, itemID).Scan(&stamped); err != nil {
		t.Fatal(err)
	}
	if stamped.Valid {
		t.Fatalf("stamped_file_id should be cleared, got %q", stamped.String)
	}
	if !trashed[stampedLive] {
		t.Fatal("published stamped file was not trashed")
	}
	next, err := s.nextBatesStart(context.Background(), matterID, "EX")
	if err != nil {
		t.Fatal(err)
	}
	if next != 1 {
		t.Fatalf("failed production must release range; next=%d", next)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/matters/"+matterID+"/productions/"+pid+"/serve?context=tok", nil)
	req.SetPathValue("matter_id", matterID)
	req.SetPathValue("id", pid)
	s.serveProduction(rec, req, viewer{Token: "tok", UserID: userID})
	if rec.Code != http.StatusConflict {
		t.Fatalf("serve failed production: %d %s", rec.Code, rec.Body.String())
	}

	pid2 := "prod2-" + suf
	item2 := "item2-" + suf
	if _, err := db.Exec(`
INSERT INTO productions (id, matter_id, name, bates_prefix, bates_start, created_by, created_at, status)
VALUES ($1,$2,'Missing',$3,2,$4,$5,'active')`, pid2, matterID, "EX", userID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO production_items (id, production_id, file_id, position, bates_number, bates_first, bates_last, stamped_file_id)
VALUES ($1,$2,$3,0,'EX0002',2,2,NULL)`, item2, pid2, srcFile); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/matters/"+matterID+"/productions/"+pid2+"/serve?context=tok", nil)
	req.SetPathValue("matter_id", matterID)
	req.SetPathValue("id", pid2)
	s.serveProduction(rec, req, viewer{Token: "tok", UserID: userID})
	if rec.Code != http.StatusConflict {
		t.Fatalf("serve missing stamp: %d %s", rec.Code, rec.Body.String())
	}

	pid3 := "prod3-" + suf
	item3 := "item3-" + suf
	if _, err := db.Exec(`
INSERT INTO productions (id, matter_id, name, bates_prefix, bates_start, created_by, created_at, status)
VALUES ($1,$2,'Trashed',$3,3,$4,$5,'active')`, pid3, matterID, "EX", userID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO production_items (id, production_id, file_id, position, bates_number, bates_first, bates_last, stamped_file_id)
VALUES ($1,$2,$3,0,'EX0003',3,3,$4)`, item3, pid3, srcFile, stampedDead); err != nil {
		t.Fatal(err)
	}
	trashed[stampedDead] = true
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/matters/"+matterID+"/productions/"+pid3+"/serve?context=tok", nil)
	req.SetPathValue("matter_id", matterID)
	req.SetPathValue("id", pid3)
	s.serveProduction(rec, req, viewer{Token: "tok", UserID: userID})
	if rec.Code != http.StatusConflict {
		t.Fatalf("serve trashed stamp: %d %s", rec.Code, rec.Body.String())
	}
}

func TestBatesPrefixTrimMakesEXAndEXSpaceOnePrefix(t *testing.T) {
	matterID := "m-trim"
	if batesLockKey(matterID, strings.TrimSpace("EX ")) != batesLockKey(matterID, "EX") {
		t.Fatal(`"EX " and "EX" must share one Bates lock after trim`)
	}
}
