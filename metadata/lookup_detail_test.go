package metadata

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenLibraryResolvesISBNToAnEditionOfRequestedWork(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/works/OL1W.json":
			fmt.Fprint(w, `{"key":"/works/OL1W","title":"Work","description":{"value":"A proper synopsis."},"covers":[1],"authors":[{"author":{"key":"/authors/OL7A"}}]}`)
		case "/authors/OL7A.json":
			fmt.Fprint(w, `{"key":"/authors/OL7A","name":" Work Author "}`)
		case "/isbn/9780765391193.json":
			http.Redirect(w, r, "/books/OL2M.json", http.StatusFound)
		case "/books/OL2M.json":
			fmt.Fprint(w, `{"key":"/books/OL2M","works":[{"key":"/works/OL1W"}],"isbn_13":["9780765391193"],"covers":[42]}`)
		case "/books/OL3M.json":
			fmt.Fprint(w, `{"key":"/books/OL3M","works":[{"key":"/works/OL4W"}],"isbn_13":["9780765391193"],"covers":[99]}`)
		default:
			t.Errorf("unexpected provider request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client := srv.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	match, err := resolveOpenLibrary(t.Context(), client, srv.URL, "OL1W", "", "9780765391193")
	require.NoError(t, err)
	require.Equal(t, new("A proper synopsis."), match.Description)
	require.Equal(t, "Work Author", match.Author)
	require.Equal(t, new("OL2M"), match.EditionID)
	require.Equal(t, new("9780765391193"), match.ISBN13)
	require.Equal(t, new(int64(42)), match.CoverID)
	match, err = resolveOpenLibrary(t.Context(), client, srv.URL, "OL1W", "OL3M", "")
	require.NoError(t, err)
	require.Equal(t, "OL1W", match.ID)
	require.Nil(t, match.EditionID)
	require.Nil(t, match.ISBN13)
	require.Nil(t, match.CoverID)
}
