package api

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"reichard.io/antholume/database"
)

func (f *webFixture) koWrite(document, device string, fraction float64, position string) webResponse {
	return f.call("PUT", "/api/ko/syncs/progress", map[string]any{"document": document, "device_id": device, "device": "KOReader", "percentage": fraction, "progress": position}, koHeaders())
}

func (f *webFixture) state() ReadingState {
	r := f.call("GET", "/api/v1/me/reading-state/book_a", nil, nil)
	require.Equal(f.t, 200, r.status, string(r.body))
	return decodeWeb[ReadingState](f.t, r)
}

func decodeKOTimestamp(t *testing.T, r webResponse) int64 {
	t.Helper()
	fields := decodeWeb[map[string]json.RawMessage](t, r)
	var timestamp *int64
	require.NoError(t, json.Unmarshal(fields["timestamp"], &timestamp), string(r.body))
	require.NotNil(t, timestamp, string(r.body))
	return *timestamp
}

func TestRealKOAndWebSharedHead(t *testing.T) {
	f := newWebFixture(t)
	f.readingSetup()
	f.exec("UPDATE documents SET words=10000 WHERE id='book_a'")
	f.exec(`CREATE TRIGGER legacy_clock AFTER INSERT ON document_progress BEGIN
		UPDATE document_progress SET created_at='2001-02-03T04:05:06Z' WHERE rowid=NEW.rowid;
	END`)
	const koPath = "/api/ko/syncs/progress/book_a"
	const eventPath = "/api/v1/me/reading-progress"

	headers := koHeaders()
	assertKOSyncGolden(t, koSyncHTTP(t, f, "GET", koPath, "", headers, nil), 200, `{}`)
	r := koSyncHTTP(t, f, "PUT", "/api/ko/syncs/progress", `{"document":"book_a","device_id":"ko-device","device":"KOReader","percentage":0.8,"progress":"exact KO /body/p[9].0"}`, headers, nil)
	require.Equal(t, 200, r.status, string(r.body))
	timestamp := decodeKOTimestamp(t, r)
	assertKOSyncGolden(t, r, 200, fmt.Sprintf(`{"document":"book_a","timestamp":%d}`, timestamp))
	assertKOSyncGolden(t, koSyncHTTP(t, f, "GET", koPath, "", headers, nil), 200, fmt.Sprintf(`{"document":"book_a","percentage":0.8,"progress":"exact KO /body/p[9].0","device":"KOReader","device_id":"ko-device","timestamp":%d}`, timestamp))
	head := f.state()
	require.Equal(t, "1", head.Revision)
	require.Equal(t, "exact KO /body/p[9].0", *head.Position)
	require.Equal(t, head.UpdatedAt.Unix(), timestamp)

	r = f.call("POST", eventPath, progressPayload("0", .2), nil)
	assertProblem(t, r, 409, "progress_conflict")
	require.Equal(t, "1", *decodeWeb[Problem](t, r).CurrentRevision)
	event := progressPayload("1", .1)
	event["position"] = "backwards exactly"
	r = f.call("POST", eventPath, event, nil)
	require.Equal(t, 200, r.status, string(r.body))
	receipt := decodeWeb[Receipt](t, r)
	require.Equal(t, event["event_id"], receipt.EventId)
	require.Equal(t, Progress, receipt.Kind)
	require.Equal(t, "2", *receipt.Revision)
	require.Equal(t, 200, f.call("POST", "/api/v1/me/devices", Device{Id: "web-device", Name: "Renamed later"}, nil).status)
	// Make the persisted head time distinct from the prior write and both legacy rows.
	f.exec("UPDATE reading_heads SET updated_at='2004-05-06T07:08:09Z' WHERE user_id='alice' AND document_id='book_a'")
	f.exec("UPDATE document_progress SET created_at='2099-01-01T00:00:00Z' WHERE device_id='ko-device'")
	assertKOSyncGolden(t, koSyncHTTP(t, f, "GET", koPath, "", headers, nil), 200, fmt.Sprintf(`{"document":"book_a","percentage":0.1,"progress":"backwards exactly","device":"Browser","device_id":"web-device","timestamp":%d}`, f.state().UpdatedAt.Unix()))

	// Reading backward changes the head, not the activity credit.
	require.Equal(t, 200, f.call("POST", "/api/v1/me/activity", activityPayload(), nil).status)
	require.NoError(t, f.db.CacheTempTables(context.Background()))
	var fraction, words float64
	var seconds int
	require.NoError(t, f.db.DB.QueryRow("SELECT percentage,total_time_seconds,total_words_read FROM document_user_statistics WHERE user_id='alice' AND document_id='book_a'").Scan(&fraction, &seconds, &words))
	require.Equal(t, .1, fraction)
	require.Equal(t, 30, seconds)
	require.InDelta(t, 1000, words, .000001)
}

func TestReadingAtomicRollbackAndConcurrentCAS(t *testing.T) {
	f := newWebFixture(t)
	f.readingSetup()
	const path = "/api/v1/me/reading-progress"
	f.exec(`CREATE TRIGGER fail_receipt BEFORE INSERT ON reading_receipts BEGIN SELECT RAISE(ABORT,'SELECT private path /tmp/secret'); END`)
	assertProblem(t, f.call("POST", path, progressPayload("0", .5), nil), 500, "storage_error")
	assertProblem(t, f.call("POST", "/api/v1/me/activity", activityPayload(), nil), 500, "storage_error")
	for _, table := range []string{"reading_heads", "reading_receipts", "document_progress", "activity"} {
		require.Zero(t, f.count(table), table)
	}
	f.exec("DROP TRIGGER fail_receipt")

	var wg sync.WaitGroup
	var statuses [2]int
	for i := range statuses {
		wg.Go(func() { statuses[i] = f.call("POST", path, progressPayload("0", .5), nil).status })
	}
	wg.Wait()
	require.ElementsMatch(t, []int{200, 409}, statuses[:])
	require.Equal(t, "1", f.state().Revision)
	require.Equal(t, 1, f.count("document_progress"))
}

func TestReadingRetryAfterLostResponseAndDatabaseReopen(t *testing.T) {
	f := newWebFixture(t)
	f.readingSetup()
	const path = "/api/v1/me/reading-progress"
	event := progressPayload("0", .4)
	response, err := f.client.Do(f.newRequest("POST", path, event, map[string]string{"X-Test-Drop-Response": "yes"}))
	if response != nil {
		response.Body.Close()
	}
	require.Error(t, err)
	require.Equal(t, "1", f.state().Revision)

	stale := progressPayload("0", .3)
	r := f.call("POST", path, stale, nil)
	assertProblem(t, r, 409, "progress_conflict")
	require.Equal(t, new("1"), decodeWeb[Problem](t, r).CurrentRevision)

	f.server.Close()
	require.NoError(t, f.api.Stop())
	require.NoError(t, f.db.DB.Close())
	f.db = database.NewMgr(f.cfg)
	f.start()

	require.Equal(t, 200, f.koWrite("book_a", "ko", .9, "newer head").status)
	r = f.call("POST", path, event, nil)
	require.Equal(t, 200, r.status, string(r.body))
	receipt := decodeWeb[Receipt](t, r)
	require.Equal(t, event["event_id"], receipt.EventId)
	require.Equal(t, "1", *receipt.Revision)
	event["fraction"] = .5
	assertProblem(t, f.call("POST", path, event, nil), 409, "idempotency_conflict")
	r = f.call("POST", path, stale, nil)
	assertProblem(t, r, 409, "progress_conflict")
	require.Equal(t, new("1"), decodeWeb[Problem](t, r).CurrentRevision)
	head := f.state()
	require.Equal(t, "2", head.Revision)
	require.Equal(t, "newer head", *head.Position)
	require.Equal(t, 2, f.count("reading_receipts"))
}

func TestSyncNinjaActivityCreditAndCursor(t *testing.T) {
	f := newWebFixture(t)
	f.register("alice")
	f.exec(`INSERT INTO documents(id,deleted) VALUES('removed',1)`)
	r := f.call("POST", "/api/ko/activity", `{"device_id":"reader","device":"KOReader","activity":[
		{"document":"book","start_time":1767225600,"duration":20,"page":2,"pages":10},
		{"document":"removed","start_time":1767225660,"duration":30,"page":10,"pages":10}]}`, nil)
	require.Equal(t, 200, r.status, string(r.body))
	require.JSONEq(t, `{"added":2}`, string(r.body))
	for id, want := range map[string][2]float64{"book": {.2, .3}, "removed": {.9, 1}} {
		var start, end float64
		require.NoError(t, f.db.DB.QueryRow(`SELECT start_percentage,end_percentage FROM activity WHERE document_id=?`, id).Scan(&start, &end))
		require.Equal(t, want, [2]float64{start, end}, id)
	}
	r = f.call("POST", "/api/ko/syncs/activity", `{"device_id":"reader","device":"KOReader"}`, nil)
	require.Equal(t, 200, r.status, string(r.body))
	require.JSONEq(t, `{"last_sync":1767225660}`, string(r.body))
	assertProblem(t, f.call("GET", "/api/v1/documents/removed", nil, nil), 404, "not_found")
}
