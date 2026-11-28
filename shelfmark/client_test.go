package shelfmark

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const testKey = "test-key-not-a-secret"

func testClient(t *testing.T, handler http.HandlerFunc, prefix string) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := New(srv.URL+prefix, testKey)
	require.NoError(t, err)
	return c
}

const bookJSON = `{"provider":"hardcover","provider_id":"69589","title":"The Time Machine","authors":["H. G. Wells"],"publish_year":1895,"description":"Description","cover_url":"https://assets.hardcover.app/cover.jpg"}`

func TestMetadataSearchAndBookValidateProviderIdentity(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != testKey {
			t.Error("missing key")
		}
		switch r.URL.Path {
		case "/shelf/api/metadata/search":
			if r.URL.Query().Get("query") != "Wells & friends" {
				t.Error("query encoding lost input")
			}
			fmt.Fprint(w, `{"books":[`+bookJSON+`,{"provider":"bad/id","provider_id":"1","title":"Unsafe"}]}`)
		case "/shelf/api/metadata/book/hardcover/123":
			fmt.Fprint(w, bookJSON)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}, "/shelf/")
	rows, err := c.Search(t.Context(), " Wells & friends ")
	require.NoError(t, err)
	require.Equal(t, []Book{{Provider: "hardcover", ID: "69589", Title: "The Time Machine", Author: "H. G. Wells", Description: "Description", Year: 1895, HasCover: true}}, rows)
	_, err = c.Book(t.Context(), "hardcover", "123")
	require.ErrorContains(t, err, "did not match")
}

func TestCoverFetchUsesOnlyVerifiedPublishedAssetWithoutKey(t *testing.T) {
	const external = "https://assets.hardcover.app/cover.jpg"
	const path = "/shelf/api/covers/hardcover_69589?url="
	for _, tc := range []struct {
		name, url string
		fetch     bool
	}{
		{"published proxy URL", path + base64.URLEncoding.EncodeToString([]byte(external)), true},
		{"loopback proxy URL", path + base64.URLEncoding.EncodeToString([]byte("https://127.0.0.1/secret")), false},
		{"lookalike host", "https://assets.hardcover.app.evil.example/image", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/shelf/api/metadata/book/hardcover/69589" {
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				fmt.Fprint(w, strings.Replace(bookJSON, external, tc.url, 1))
			}, "/shelf")
			fetched := false
			c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == c.base.Host {
					return http.DefaultTransport.RoundTrip(r)
				}
				fetched = true
				if r.URL.String() != external || r.Header.Get("X-Api-Key") != "" || r.Header.Get("Authorization") != "" {
					t.Error("unsafe asset request")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("\xff\xd8\xffJPEG"))}, nil
			})
			_, kind, err := c.Cover(t.Context(), "hardcover", "69589")
			if tc.fetch {
				require.NoError(t, err)
				require.Equal(t, "image/jpeg", kind)
			} else {
				require.ErrorIs(t, err, ErrNotFound)
			}
			require.Equal(t, tc.fetch, fetched)
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
