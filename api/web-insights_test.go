package api

import (
	"net/http"
	"net/http/cookiejar"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestInsightsAndLibraryReadAcknowledgedAccountData(t *testing.T) {
	f := newWebFixture(t)
	f.readingSetup()
	const summary = "/api/v1/me/insights"
	const journal = summary + "/activity"
	const library = "/api/v1/documents?sort=read&page_size=1"
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	other := *f
	other.client = &http.Client{Jar: jar, Timeout: 10 * time.Second}
	assertProblem(t, other.call("GET", journal, nil, nil), 401, "unauthenticated")
	other.register("bob")

	f.exec("UPDATE users SET timezone='America/New_York' WHERE id='alice'")
	zone, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	yesterday := civilDay(time.Now().In(zone)).AddDate(0, 0, -1)
	started := time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 23, 30, 0, 0, zone)
	event := activityPayload()
	event["start_time"] = started.UTC().Format(time.RFC3339)
	original := f.call("POST", "/api/v1/me/activity", event, nil)
	require.Equal(t, 200, original.status, string(original.body))
	ack := decodeWeb[Receipt](t, original)
	require.Equal(t, event["event_id"], ack.EventId)
	require.Equal(t, Activity, ack.Kind)
	require.Nil(t, ack.Revision)
	r := f.call("POST", "/api/v1/me/activity", event, nil)
	require.Equal(t, 200, r.status, string(r.body))
	require.JSONEq(t, string(original.body), string(r.body))

	r = f.call("GET", summary, nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	require.Contains(t, r.header.Get("Cache-Control"), "no-store")
	result := decodeWeb[Insights](t, r)
	require.Equal(t, "America/New_York", result.Timezone)
	require.EqualValues(t, 30, result.SecondsRead)
	require.Equal(t, 1, result.CurrentStreak)
	require.Len(t, result.Days, 30)
	require.Equal(t, yesterday.Format(time.DateOnly), result.Days[28].Date.Format(time.DateOnly))
	require.EqualValues(t, 30, result.Days[28].SecondsRead)
	r = f.call("GET", journal+"?day="+yesterday.Format(time.DateOnly)+"&document=book_a", nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	items := decodeWeb[InsightActivityPage](t, r).Items
	require.Len(t, items, 1)
	require.True(t, started.Equal(items[0].StartedAt))
	r = other.call("GET", journal, nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	require.Empty(t, decodeWeb[InsightActivityPage](t, r).Items)

	progress := progressPayload("0", .37)
	progress["document_id"] = "book-b"
	require.Equal(t, 200, f.call("POST", "/api/v1/me/reading-progress", progress, nil).status)
	r = f.call("GET", summary+"/progress", nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	heads := decodeWeb[InsightProgressPage](t, r).Items
	require.Len(t, heads, 1)
	require.Equal(t, "book-b", heads[0].DocumentId)
	require.Equal(t, .37, *heads[0].Fraction)
	first := decodeWeb[DocumentPage](t, f.call("GET", library, nil, nil))
	require.Len(t, first.Items, 1)
	require.Equal(t, "book-b", first.Items[0].Id)
	require.NotNil(t, first.Items[0].LastReadAt)
	private := decodeWeb[DocumentPage](t, other.call("GET", library, nil, nil))
	require.Len(t, private.Items, 1)
	require.Equal(t, "book_a", private.Items[0].Id)
	require.Nil(t, private.Items[0].LastReadAt)

	r = f.call("GET", "/api/v1/insights/rankings?period=all&metric=time", nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	require.Equal(t, []InsightRank{{User: "alice", Value: 30}}, decodeWeb[InsightRankings](t, r).Items)
}
