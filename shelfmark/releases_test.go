package shelfmark

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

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
	out, err := c.Releases(t.Context(), "hardcover", "69589")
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
			out, err := c.Releases(t.Context(), "hardcover", "69589")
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
