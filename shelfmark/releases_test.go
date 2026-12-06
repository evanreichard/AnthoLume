package shelfmark

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const releaseJSON = `{"source":"prowlarr","source_id":"https://source.example/file?token=fake-token","title":"The Time Machine - Ebook","format":"epub","download_url":"https://source.example/download?token=fake-token","extra":{"info_hash":"abc"},"on_behalf_of_user_id":3,"priority":42}`
const releaseResponse = `{"book":` + bookJSON + `,"releases":[` + releaseJSON + `],"errors":["source unavailable: fake-token"]}`

func TestReleaseSelectionSurvivesClientRestartWithoutLeakingCredentials(t *testing.T) {
	var gets, posts atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != testKey {
			t.Error("missing key")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /shelf/api/release-sources":
			fmt.Fprint(w, sourcesJSON)
		case "GET /shelf/api/releases":
			gets.Add(1)
			fmt.Fprint(w, releaseResponse)
		case "POST /shelf/api/releases/download":
			posts.Add(1)
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				return
			}
			if body["source_id"] != "https://source.example/file?token=fake-token" || body["content_type"] != "ebook" || body["download_url"] != "https://source.example/download?token=fake-token" {
				t.Error("selected release data changed on download")
			}
			if extra, ok := body["extra"].(map[string]any); !ok || extra["info_hash"] != "abc" {
				t.Error("source-specific data was lost")
			}
			if body["priority"] != nil || body["on_behalf_of_user_id"] != nil {
				t.Error("unexpected action parameters propagated")
			}
			fmt.Fprint(w, `{"status":"queued"}`)
		default:
			http.NotFound(w, r)
		}
	}, "/shelf")
	out, err := c.Releases(t.Context(), "hardcover", "69589", nil)
	require.NoError(t, err)
	require.True(t, out.Partial)
	require.Len(t, out.Releases, 1)
	item := out.Releases[0]
	wire, err := json.Marshal(out)
	require.NoError(t, err)
	require.NotContains(t, string(wire), "fake-token")
	sealed, err := selectionEncoding.DecodeString(item.Selection)
	require.NoError(t, err)
	require.NotEmpty(t, sealed)
	require.NotContains(t, string(sealed), "fake-token")

	restarted, err := New(c.base.String(), testKey)
	require.NoError(t, err)
	sealed[len(sealed)-1] ^= 1
	_, _, err = restarted.OpenSelection("hardcover", "69589", item.Key, selectionEncoding.EncodeToString(sealed))
	require.ErrorIs(t, err, ErrInvalidSelection)
	rotatedKey, err := New(c.base.String(), "other-key")
	require.NoError(t, err)
	_, _, err = rotatedKey.OpenSelection("hardcover", "69589", item.Key, item.Selection)
	require.ErrorIs(t, err, ErrInvalidSelection)
	_, release, err := restarted.OpenSelection("hardcover", "69589", item.Key, item.Selection)
	require.NoError(t, err)
	require.ErrorIs(t, restarted.Download(t.Context(), item), ErrInvalidSelection)
	require.NoError(t, restarted.Download(t.Context(), release))
	require.EqualValues(t, 1, gets.Load(), "download does not fetch another listing")
	require.EqualValues(t, 1, posts.Load())
}

func TestDownloadDistinguishesDefiniteRefusalFromUncertainOutcomeWithoutRetry(t *testing.T) {
	for _, tc := range []struct {
		status   int
		rejected bool
	}{
		{http.StatusForbidden, true},
		{http.StatusBadGateway, false},
		{http.StatusTemporaryRedirect, false},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			var posts atomic.Int32
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /api/release-sources":
					fmt.Fprint(w, sourcesJSON)
				case "GET /api/releases":
					fmt.Fprint(w, releaseResponse)
				case "POST /api/releases/download":
					posts.Add(1)
					w.Header().Set("Location", "/should-not-follow")
					w.WriteHeader(tc.status)
					fmt.Fprint(w, `{"error":"fake-token"}`)
				default:
					t.Errorf("unexpected upstream call: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}, "")
			out, err := c.Releases(t.Context(), "hardcover", "69589", nil)
			require.NoError(t, err)
			require.Len(t, out.Releases, 1)
			item := out.Releases[0]
			_, release, err := c.OpenSelection("hardcover", "69589", item.Key, item.Selection)
			require.NoError(t, err)
			err = c.Download(t.Context(), release)
			require.Error(t, err)
			if tc.rejected {
				require.ErrorIs(t, err, ErrRejected)
			} else {
				require.NotErrorIs(t, err, ErrRejected)
			}
			require.NotContains(t, err.Error(), "fake-token")
			require.EqualValues(t, 1, posts.Load())
		})
	}
}

func TestReleasesSearchesSelectedSourcesConcurrentlyInStableOrder(t *testing.T) {
	for _, tc := range []struct {
		name     string
		selected []string
		want     []string
	}{
		{"discover", nil, []string{"first", "second"}},
		{"selected order and intersection", []string{"second", "disabled", "audio", "missing", "first", "second"}, []string{"second", "first"}},
		{"selected only", []string{"second"}, []string{"second"}},
		{"explicit empty", []string{}, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var arrived atomic.Int32
			ready := make(chan struct{})
			lastResponded := make(chan struct{})
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/release-sources" {
					fmt.Fprint(w, multipleSourcesJSON)
					return
				}
				q := r.URL.Query()
				source := q.Get("source")
				if r.URL.Path != "/api/releases" || (source != "first" && source != "second") || q.Get("provider") != "hardcover" || q.Get("book_id") != "69589" || q.Get("content_type") != "ebook" {
					t.Error("unexpected or unfiltered release search")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if arrived.Add(1) == int32(len(tc.want)) {
					close(ready)
				}
				select {
				case <-ready:
				case <-r.Context().Done():
					return
				}
				if source == tc.want[0] && len(tc.want) > 1 {
					select {
					case <-lastResponded:
					case <-r.Context().Done():
						return
					}
				}
				row := strings.Replace(releaseJSON, "prowlarr", source, 1)
				fmt.Fprint(w, `{"book":`+bookJSON+`,"releases":[`+row+`,`+row+`]}`)
				if source == tc.want[len(tc.want)-1] {
					close(lastResponded)
				}
			}, "")
			out, err := c.Releases(ctx, "hardcover", "69589", tc.selected)
			require.NoError(t, err, "all selected requests must reach the barrier concurrently")
			require.False(t, out.Partial)
			got := make([]string, 0, len(out.Releases))
			for _, release := range out.Releases {
				got = append(got, release.Source)
			}
			require.Equal(t, tc.want, got, "deduplication and ranking must preserve source order for ties")
			require.EqualValues(t, len(tc.want), arrived.Load())
		})
	}
}

func TestReleasesHandlesSourceFailuresWithoutDiscardingSuccessfulEmptySearches(t *testing.T) {
	for _, tc := range []struct {
		name, first, second string
		status, count       int
		wantError, partial  bool
	}{
		{"partial HTTP failure", "", `{"book":` + bookJSON + `,"releases":[` + strings.Replace(releaseJSON, "prowlarr", "second", 1) + `]}`, 502, 1, false, true},
		{"empty success with failure", "", `{"book":` + bookJSON + `,"releases":[]}`, 502, 0, false, true},
		{"all HTTP failed", "", "", 502, 0, true, false},
		{"upstream search errors", `{"book":` + bookJSON + `,"releases":[],"errors":["fake-token"]}`, "", 200, 0, true, false},
		{"wrong book", strings.Replace(releaseResponse, `"69589"`, `"different"`, 1), "", 200, 0, true, false},
		{"wrong source", releaseResponse, "", 200, 0, true, false},
		{"successful empty", `{"book":` + bookJSON + `,"releases":[]}`, "", 200, 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/release-sources" {
					fmt.Fprint(w, multipleSourcesJSON)
					return
				}
				if r.URL.Query().Get("source") == "second" && tc.second != "" {
					fmt.Fprint(w, tc.second)
					return
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.first)
			}, "")
			selected := []string{"first"}
			if tc.second != "" || tc.status == 502 {
				selected = append(selected, "second")
			}
			out, err := c.Releases(t.Context(), "hardcover", "69589", selected)
			if tc.wantError {
				require.Error(t, err)
				require.NotContains(t, err.Error(), "fake-token")
			} else {
				require.NoError(t, err)
				require.Len(t, out.Releases, tc.count)
				require.Equal(t, tc.partial, out.Partial)
			}
		})
	}
}

func TestReleasesCancellationStopsEverySource(t *testing.T) {
	safety, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	ctx, cancel := context.WithCancel(safety)
	defer cancel()
	var arrived atomic.Int32
	stopped := make(chan struct{}, 2)
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/release-sources" {
			fmt.Fprint(w, multipleSourcesJSON)
			return
		}
		if arrived.Add(1) == 2 {
			cancel()
		}
		<-r.Context().Done()
		stopped <- struct{}{}
	}, "")
	_, err := c.Releases(ctx, "hardcover", "69589", nil)
	require.ErrorIs(t, err, context.Canceled)
	for range 2 {
		select {
		case <-stopped:
		case <-safety.Done():
			t.Fatal("upstream source request did not stop after cancellation")
		}
	}
}

func TestReleasesEPUBGatePrecedesRecommendationAndSelection(t *testing.T) {
	rows := []string{
		`{"source":"prowlarr","source_id":"pdf","title":"The Time Machine","author":"H. G. Wells","format":"pdf"}`,
		`{"source":"prowlarr","source_id":"unknown","title":"The Time Machine.epub"}`,
		`{"source":"prowlarr","source_id":"azw3","title":"The Time Machine","format":"azw3"}`,
		`{"source":"prowlarr","source_id":"other-formats","title":"The Time Machine","extra":{"formats":["pdf","azw3"]}}`,
		`{"source":"prowlarr","source_id":"uppercase","title":"Unrelated book","format":"EPUB"}`,
		`{"source":"prowlarr","source_id":"multi","title":"The Time Machine","author":"H. G. Wells","format":"pdf","extra":{"formats":["pdf","EPUB"]}}`,
	}
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/release-sources":
			fmt.Fprint(w, sourcesJSON)
		case "/api/releases":
			fmt.Fprint(w, `{"book":`+bookJSON+`,"releases":[`+strings.Join(rows, ",")+`]}`)
		default:
			t.Error("unexpected upstream request")
		}
	}, "")
	out, err := c.Releases(t.Context(), "hardcover", "69589", nil)
	require.NoError(t, err)
	require.Len(t, out.Releases, 2)
	require.NotNil(t, out.Recommendation)
	require.Equal(t, out.Releases[0].Key, out.Recommendation.ReleaseKey)
	require.Equal(t, "The Time Machine", out.Releases[0].Title)
	for _, release := range out.Releases {
		require.Equal(t, "epub", release.Format)
		_, opened, err := c.OpenSelection("hardcover", "69589", release.Key, release.Selection)
		require.NoError(t, err)
		var payload map[string]any
		require.NoError(t, json.Unmarshal(opened.payload, &payload))
		require.Equal(t, "epub", payload["format"])
	}

	// Legacy Tokens - Mint authenticated pre-policy selections to exercise enforcement without relying on listing filters.
	for _, raw := range rows[:4] {
		legacy := verifiedRelease{release: Release{Key: strings.Repeat("a", 64), Format: "pdf"}, payload: []byte(raw)}
		token, err := c.sealSelection(out.Book, legacy)
		require.NoError(t, err)
		_, _, err = c.OpenSelection("hardcover", "69589", legacy.release.Key, token)
		require.ErrorIs(t, err, ErrInvalidSelection)
		legacy.release.payload = legacy.payload
		require.ErrorIs(t, c.Download(t.Context(), legacy.release), ErrInvalidSelection)
	}
}
