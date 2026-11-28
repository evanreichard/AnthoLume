package hardcover

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"reichard.io/antholume/metadata"
)

const testCatalogToken = "synthetic-SENSITIVE-catalog-credential"

type catalogRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

func testCatalog(t *testing.T, handle func(http.ResponseWriter, catalogRequest)) *Catalog {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer "+testCatalogToken, r.Header.Get("Authorization"))
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/v1/graphql", r.URL.RequestURI())
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.NotContains(t, string(raw), testCatalogToken)
		var req catalogRequest
		if assert.NoError(t, json.Unmarshal(raw, &req)) {
			handle(w, req)
		}
	}))
	t.Cleanup(srv.Close)
	c := NewCatalog(testCatalogToken)
	c.endpoint = srv.URL + "/v1/graphql"
	return c
}

const workRow = `{"id":42,"title":"Verified Work","description":"Work synopsis","release_year":2017,"contributions":[{"author":{"name":"Verified Author"}}]}`
const editionRow = `{"id":99,"isbn_10":"080442957X","isbn_13":"9780804429573","release_date":"2018-01-01","publisher":{"name":"Edition Publisher"},"book":` + workRow + `}`
const otherEditionRow = `{"id":100,"isbn_10":null,"isbn_13":"9780804429993","book":{"id":123,"title":"Wrong book"}}`

func TestCatalogLooksUpAndVerifiesExactEdition(t *testing.T) {
	const isbn = "9780804429573"
	c := testCatalog(t, func(w http.ResponseWriter, r catalogRequest) {
		assert.Contains(t, r.Query, "editions(where: $where")
		where, ok := r.Variables["where"].(map[string]any)
		if !assert.True(t, ok) {
			http.Error(w, "invalid query", http.StatusBadRequest)
			return
		}
		assert.Contains(t, where, "isbn_13")
		if len(where) == 1 {
			assert.Equal(t, catalogEqual(isbn), where["isbn_13"])
			fmt.Fprint(w, `{"data":{"editions":[`+otherEditionRow+`,`+editionRow+`]}}`)
			return
		}
		assert.Contains(t, where, "book_id")
		assert.Contains(t, where, "id")
		fmt.Fprint(w, `{"data":{"editions":[`+editionRow+`]}}`)
	})
	matches, err := c.Lookup(t.Context(), "978-0-8044-2957-3")
	require.NoError(t, err)
	require.Len(t, matches, 1)
	match := matches[0]
	require.Equal(t, "42", match.ID)
	require.Equal(t, new("99"), match.EditionID)
	require.Equal(t, new(isbn), match.ISBN13)
	require.Equal(t, new("080442957X"), match.ISBN10)
	preview, err := c.Resolve(t.Context(), match.ID, *match.EditionID, isbn)
	require.NoError(t, err)
	require.Equal(t, match, preview)
	require.Equal(t, new("Edition Publisher"), preview.Publisher)
	for _, ids := range [][3]string{{"123", "99", isbn}, {"42", "100", isbn}, {"42", "99", "9780804429993"}} {
		_, err := c.Resolve(t.Context(), ids[0], ids[1], ids[2])
		require.ErrorIs(t, err, metadata.ErrInvalidLookupMatch, "%v", ids)
	}
}

func TestCatalogDoesNotExposeProviderErrorsOrFollowRedirects(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("catalog followed a redirect")
	}))
	defer target.Close()
	for _, status := range []int{http.StatusOK, http.StatusTemporaryRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			c := testCatalog(t, func(w http.ResponseWriter, r catalogRequest) {
				assert.Equal(t, "Book", r.Variables["q"])
				w.Header().Set("Location", target.URL)
				w.WriteHeader(status)
				fmt.Fprintf(w, `{"data":{"search":{"results":{"hits":[]}}},"errors":[{"message":%q}]}`, testCatalogToken)
			})
			matches, err := c.Lookup(t.Context(), "Book")
			require.Nil(t, matches)
			require.ErrorIs(t, err, ErrProvider)
			require.NotContains(t, err.Error(), testCatalogToken)
		})
	}
}
