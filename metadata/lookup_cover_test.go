package metadata

import (
	"bytes"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"reichard.io/antholume/matcherquota"
)

type coverTransport func(*http.Request) (*http.Response, error)

func (f coverTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLookupCoverFallsBackForBadArtworkButNotRateLimits(t *testing.T) {
	var medium bytes.Buffer
	require.NoError(t, jpeg.Encode(&medium, image.NewGray(image.Rect(0, 0, 20, 20)), nil))
	const largePath, mediumPath = "/b/id/42-L.jpg?default=false", "/b/id/42-M.jpg?default=false"
	for _, tc := range []struct {
		name    string
		status  int
		paths   []string
		want    []byte
		wantErr error
	}{
		{"truncated large falls back", 200, []string{largePath, mediumPath}, medium.Bytes(), nil},
		{"rate limited does not fall back", 429, []string{largePath}, nil, matcherquota.ErrLimited},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			upstream := &http.Client{Transport: coverTransport(func(r *http.Request) (*http.Response, error) {
				paths = append(paths, r.URL.RequestURI())
				if len(paths) == 1 {
					return &http.Response{StatusCode: tc.status, Body: io.NopCloser(bytes.NewReader(medium.Bytes()[:medium.Len()-2]))}, nil
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(medium.Bytes()))}, nil
			})}
			cover, err := lookupOpenLibraryCover(t.Context(), upstream, "https://covers.openlibrary.invalid", 42)
			require.ErrorIs(t, err, tc.wantErr)
			require.Equal(t, tc.want, cover)
			require.Equal(t, tc.paths, paths)
		})
	}
}
