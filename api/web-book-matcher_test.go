package api

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"reichard.io/antholume/matcherquota"
	"reichard.io/antholume/metadata"
)

const bookMatcherLookupPath = "/api/v1/metadata/lookups"
const matcherDocumentsPath = "/api/v1/documents?page_size=1&sort=title"
const metadataProvidersPath = "/api/v1/metadata/providers"

func registerMatcherReader(t *testing.T, f *webFixture) {
	t.Helper()
	f.register("reader")
	f.exec("UPDATE users SET admin=0 WHERE id='reader'")
}

func TestBookMatcherStreamsOutcomesWhileServingPaginatedCatalog(t *testing.T) {
	f := newWebFixture(t)
	release := make(chan struct{}, 1)
	defer close(release)
	f.api.metadataCatalogs[Openlibrary] = matcherEngineCatalog{lookup: func(ctx context.Context, books []metadata.MatcherInput, emit func(string, []metadata.LookupMatch, error) error) error {
		if len(books) != 2 || books[0].ID != "book" || books[1].ID != "pending" {
			t.Errorf("unexpected lookup batch: %+v", books)
			return nil
		}
		if err := emit(books[0].ID, []metadata.LookupMatch{{ID: "OL200W", Title: books[0].Title, Author: books[0].Author}}, nil); err != nil {
			return err
		}
		select {
		case <-release:
			return emit(books[1].ID, nil, matcherquota.ErrLimited)
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	const lookup = `{"provider":"openlibrary","document_ids":["book","pending","linked","missing"]}`
	assertProblem(t, f.call("POST", bookMatcherLookupPath, lookup, nil), 401, "unauthenticated")
	registerMatcherReader(t, f)
	assertProblem(t, f.call("POST", bookMatcherLookupPath, lookup, map[string]string{"X-CSRF-Token": "wrong"}), 403, "csrf_failed")
	f.exec(`INSERT INTO documents(id,title,author) VALUES ('book','First','Author'), ('linked','Second',NULL), ('pending','Third',NULL)`)
	f.exec(`INSERT INTO document_identifiers VALUES ('linked','openlibrary_work','OL100W'), ('book','openlibrary_edition','OL1M')`)

	response, err := f.client.Do(f.newRequest("POST", bookMatcherLookupPath, lookup, nil))
	require.NoError(t, err)
	defer response.Body.Close()
	require.Equal(t, http.StatusOK, response.StatusCode)
	require.Equal(t, "application/x-ndjson", response.Header.Get("Content-Type"))
	require.Equal(t, "private, no-store", response.Header.Get("Cache-Control"))
	reader := bufio.NewReader(response.Body)
	assertLine := func(want string) {
		t.Helper()
		line, err := reader.ReadString('\n')
		require.NoError(t, err)
		require.JSONEq(t, want, line)
	}
	assertLine(`{"document_id":"linked","match":{"work_id":"OL100W","url":"https://openlibrary.org/works/OL100W"}}`)
	assertLine(`{"document_id":"missing","error":"not_found"}`)
	assertLine(`{"document_id":"book","candidates":[{"work_id":"OL200W","title":"First","author":"Author","url":"https://openlibrary.org/works/OL200W"}]}`)

	// The stream is still waiting on the provider. Another request can read the catalog.
	first := f.call("GET", matcherDocumentsPath+"&include=matches", nil, nil)
	require.Equal(t, 200, first.status, string(first.body))
	firstPage := decodeWeb[DocumentPage](t, first)
	require.Equal(t, 3, firstPage.Total)
	require.Len(t, firstPage.Items, 1)
	require.Equal(t, "book", firstPage.Items[0].Id)
	require.Equal(t, new([]DocumentMatch{}), firstPage.Items[0].Matches)
	second := f.call("GET", matcherDocumentsPath+"&include=matches&page=2", nil, nil)
	require.Equal(t, 200, second.status, string(second.body))
	secondPage := decodeWeb[DocumentPage](t, second)
	require.Len(t, secondPage.Items, 1)
	require.Equal(t, "linked", secondPage.Items[0].Id)
	require.Equal(t, new([]DocumentMatch{{Provider: Openlibrary, WorkId: "OL100W"}}), secondPage.Items[0].Matches)

	release <- struct{}{}
	assertLine(`{"document_id":"pending","error":"rate_limited"}`)
	_, err = reader.ReadByte()
	require.ErrorIs(t, err, io.EOF)
	require.Equal(t, 2, f.count("document_identifiers"))
}
