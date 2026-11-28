package hardcover

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"reichard.io/antholume/matcherquota"
	"reichard.io/antholume/metadata"
)

type coverTransport func(*http.Request) (*http.Response, error)

func (transport coverTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return transport(r)
}

func TestResolvedCatalogCoverUsesOnlyVerifiedAssetWithoutCredentials(t *testing.T) {
	const asset = "https://assets.hardcover.app/edition/77/cover"
	var queries atomic.Int32
	c := testCatalog(t, func(w http.ResponseWriter, r catalogRequest) {
		queries.Add(1)
		assert.Contains(t, r.Query, "query AnthoLumeCatalogEditions")
		fmt.Fprintf(w, `{"data":{"editions":[{"id":77,"image":{"id":12,"url":%q},"book":{"id":42,"title":"Book","image":{"id":13,"url":"https://assets.hardcover.app/work"}}}]}}`, asset)
	})
	var art bytes.Buffer
	require.NoError(t, jpeg.Encode(&art, image.NewGray(image.Rect(0, 0, 8, 12)), nil))
	var requests int
	c.assets.Transport = coverTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		assert.Equal(t, asset, r.URL.String())
		assert.Empty(t, r.Header.Get("Authorization"))
		assert.Empty(t, r.Header.Get("Cookie"))
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(art.Bytes()))}, nil
	})
	match, err := c.Resolve(t.Context(), "42", "77", "")
	require.NoError(t, err)
	require.Equal(t, new(int64(12)), match.CoverID)
	require.Equal(t, asset, match.CoverURL)
	for _, invalid := range []string{"", "http://assets.hardcover.app/image", "https://assets.hardcover.app.evil.example/image", "https://user@assets.hardcover.app/image"} {
		unusable := match
		unusable.CoverURL = invalid
		_, err := c.CoverFromMatch(t.Context(), unusable)
		require.ErrorIs(t, err, metadata.ErrLookupCoverMissing)
	}
	require.Zero(t, requests)
	got, err := c.CoverFromMatch(t.Context(), match)
	require.NoError(t, err)
	require.Equal(t, art.Bytes(), got)
	require.Equal(t, 1, requests)
	require.EqualValues(t, 1, queries.Load())
}

func TestCatalogCoverRejectsRedirectsAndReportsRateLimits(t *testing.T) {
	const asset = "https://assets.hardcover.app/cover"
	for _, tc := range []struct {
		status int
		want   error
	}{
		{http.StatusFound, metadata.ErrLookupCoverMissing},
		{http.StatusTooManyRequests, matcherquota.ErrLimited},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			c := testCatalog(t, func(w http.ResponseWriter, r catalogRequest) {
				assert.EqualValues(t, 12, r.Variables["id"])
				fmt.Fprintf(w, `{"data":{"images":[{"id":12,"url":%q}]}}`, asset)
			})
			calls := 0
			c.assets.Transport = coverTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				assert.Equal(t, asset, r.URL.String())
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"https://other.example/cover"}}, Body: http.NoBody}, nil
			})
			got, err := c.Cover(t.Context(), 12)
			require.ErrorIs(t, err, tc.want)
			require.Nil(t, got)
			require.Equal(t, 1, calls)
		})
	}
}
