package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"reichard.io/antholume/shelfmark"
)

const shelfmarkRequestsPath = "/api/v1/shelfmark/requests"
const shelfmarkReleasesPath = "/api/v1/shelfmark/releases"
const shelfmarkTestBook = `{"provider":"hardcover","provider_id":"69589","title":"The Time Machine","authors":["H. G. Wells"],"publish_year":1895}`

func testShelfmark(t *testing.T, f *webFixture, handle http.HandlerFunc) {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "test-shelfmark-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		handle(w, r)
	}))
	t.Cleanup(upstream.Close)
	var err error
	f.api.shelfmark, err = shelfmark.New(upstream.URL, "test-shelfmark-key")
	require.NoError(t, err)
}

func shelfmarkDownloadBody(release ShelfmarkRelease) map[string]string {
	return map[string]string{"provider": "hardcover", "id": "69589", "release_key": release.Key, "selection": *release.Selection}
}

func TestShelfmarkSharedRequestSurvivesDisconnectAndAppearsInHistory(t *testing.T) {
	f := newWebFixture(t)
	const query = "?provider=hardcover&id=69589"
	assertProblem(t, f.call("GET", shelfmarkReleasesPath+query, nil, nil), 401, "unauthenticated")
	entered, finish := make(chan struct{}), make(chan struct{})
	var posts atomic.Int32
	release := sync.OnceFunc(func() { close(finish) })
	testShelfmark(t, f, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/releases":
			q := r.URL.Query()
			if q.Get("content_type") != "ebook" || q.Get("provider") != "hardcover" || q.Get("book_id") != "69589" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"book":`+shelfmarkTestBook+`,"releases":[
				{"source":"prowlarr","source_id":"companion","title":"The Time Machine Companion","author":"H. G. Wells","format":"epub"},
				{"source":"prowlarr","source_id":"secret-source-one","title":"The Time Machine","author":"H. G. Wells","format":"epub"}
			],"errors":["another source was unavailable"]}`)
		case "POST /api/releases/download":
			if posts.Add(1) != 1 {
				t.Error("duplicate submission reached Shelfmark")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var payload map[string]any
			if json.NewDecoder(r.Body).Decode(&payload) != nil || payload["source_id"] != "secret-source-one" || payload["content_type"] != "ebook" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			close(entered)
			<-finish
			fmt.Fprint(w, `{"status":"queued"}`)
		default:
			http.NotFound(w, r)
		}
	})
	t.Cleanup(release)
	f.register("alex")
	other := *f
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	other.client = &http.Client{Jar: jar, Timeout: f.client.Timeout}
	other.register("sam")
	assertProblem(t, other.call("PUT", "/api/v1/admin/shelfmark", map[string]bool{"enabled": false}, nil), 403, "forbidden")
	listing := f.call("GET", shelfmarkReleasesPath+query, nil, nil)
	require.Equal(t, 200, listing.status, string(listing.body))
	require.NotContains(t, string(listing.body), "secret-source-one")
	list := decodeWeb[ShelfmarkReleaseList](t, listing)
	require.True(t, list.Partial)
	require.Len(t, list.Releases, 2)
	file := list.Releases[0]
	require.Equal(t, "The Time Machine", file.Title)
	require.NotNil(t, file.Selection)
	require.Equal(t, &ShelfmarkRecommendation{ReleaseKey: file.Key, Basis: ShelfmarkMatchTitleAuthor}, list.Recommendation)
	payload := shelfmarkDownloadBody(file)
	payload["id"] = "another-book"
	assertProblem(t, f.call("POST", shelfmarkRequestsPath, payload, nil), 400, "shelfmark_invalid_selection")
	require.Zero(t, posts.Load())
	payload["id"] = "69589"

	ctx, disconnect := context.WithCancel(t.Context())
	defer disconnect()
	req := f.newRequest("POST", shelfmarkRequestsPath, payload, nil).WithContext(ctx)
	returned := make(chan error, 1)
	go func() {
		r, err := f.client.Do(req)
		if r != nil {
			r.Body.Close()
		}
		returned <- err
	}()
	select {
	case <-entered:
	case <-time.After(4 * time.Second):
		t.Fatal("request did not reach Shelfmark")
	}
	disconnect()
	require.ErrorIs(t, <-returned, context.Canceled)
	duplicate := other.call("POST", shelfmarkRequestsPath, payload, nil)
	require.Equal(t, 200, duplicate.status, string(duplicate.body))
	claim := decodeWeb[ShelfmarkDownloadResult](t, duplicate).Release
	require.NotNil(t, claim.Request)
	require.Equal(t, "alex", claim.Request.Username)
	require.Equal(t, ShelfmarkUnconfirmed, claim.Request.State)

	stopped := make(chan error, 1)
	go func() { stopped <- f.api.Stop() }()
	select {
	case <-stopped:
		t.Fatal("shutdown did not wait for acknowledgement")
	case <-time.After(100 * time.Millisecond):
	}
	release()
	require.NoError(t, <-stopped)
	stored, err := f.db.Queries.GetShelfmarkRelease(t.Context(), file.Key)
	require.NoError(t, err)
	require.Equal(t, string(ShelfmarkQueued), stored.State)
	require.EqualValues(t, 1, posts.Load())

	f.server.Close()
	upstream := f.api.shelfmark
	require.NoError(t, f.db.Reload(t.Context()))
	f.start()
	f.api.shelfmark = upstream
	history := f.call("GET", shelfmarkRequestsPath, nil, nil)
	require.Equal(t, 200, history.status, string(history.body))
	books := decodeWeb[[]ShelfmarkBook](t, history)
	require.Len(t, books, 1)
	require.Equal(t, "The Time Machine", books[0].Title)
	require.Equal(t, 1, books[0].RequestCount)
	details := f.call("GET", shelfmarkRequestsPath+"/releases"+query, nil, nil)
	require.Equal(t, 200, details.status, string(details.body))
	claim.Request.State = ShelfmarkQueued
	require.Equal(t, []ShelfmarkRelease{claim}, decodeWeb[[]ShelfmarkRelease](t, details))
	duplicate = f.call("POST", shelfmarkRequestsPath, payload, nil)
	require.Equal(t, 200, duplicate.status, string(duplicate.body))
	require.Equal(t, claim, decodeWeb[ShelfmarkDownloadResult](t, duplicate).Release)
	require.EqualValues(t, 1, posts.Load())

	disabled := f.call("PUT", "/api/v1/admin/shelfmark", map[string]bool{"enabled": false}, nil)
	require.Equal(t, 200, disabled.status, string(disabled.body))
	assertProblem(t, f.call("POST", shelfmarkRequestsPath, payload, nil), 409, "shelfmark_disabled")
}
