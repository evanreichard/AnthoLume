package api

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"reichard.io/antholume/metadata"
)

type linkedCatalogFixture struct {
	identifyCatalogFixture
	resolves      atomic.Int32
	beforeResolve func(context.Context) error
}

func (f *linkedCatalogFixture) Resolve(ctx context.Context, work, edition, isbn string) (metadata.LookupMatch, error) {
	f.resolves.Add(1)
	if f.beforeResolve != nil {
		if err := f.beforeResolve(ctx); err != nil {
			return metadata.LookupMatch{}, err
		}
	}
	return f.identifyCatalogFixture.Resolve(ctx, work, edition, isbn)
}

const (
	linkedBookPath    = "/api/v1/documents/book"
	linkedPreviewPath = linkedBookPath + "/matches/hardcover?work_id=42"
)

func TestConfirmedSourceReviewChecksLinkAfterProviderIO(t *testing.T) {
	f := newWebFixture(t)
	entered, release := make(chan struct{}), make(chan struct{}, 1)
	defer close(release)
	catalog := &linkedCatalogFixture{beforeResolve: func(ctx context.Context) error {
		close(entered)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	f.api.metadataCatalogs[Hardcover] = catalog
	registerMatcherReader(t, f)
	f.exec(`INSERT INTO documents(id,title) VALUES('book','Original')`)
	f.exec(`INSERT INTO document_identifiers VALUES('book','hardcover_book','42'), ('book','openlibrary_work','OL20W')`)
	const art = "/api/v1/metadata/covers/123?provider=hardcover&document_id=book&work_id=42"
	const edit = `{"title":"Reviewed title","linked_source":{"provider":"hardcover","work_id":"42"}}`

	// Open Library is the default, but the confirmed source uses Hardcover.
	cover := f.call("GET", art, nil, nil)
	require.Equal(t, 200, cover.status, string(cover.body))
	require.Equal(t, "fixture cover", string(cover.body))
	r := f.call("PATCH", linkedBookPath, edit, nil)
	require.Equal(t, 200, r.status, string(r.body))
	saved := decodeWeb[Document](t, r)
	require.Equal(t, new("Reviewed title"), saved.Title)
	require.NotNil(t, saved.Matches)
	require.ElementsMatch(t, []DocumentMatch{{Provider: Hardcover, WorkId: "42"}, {Provider: Openlibrary, WorkId: "OL20W"}}, *saved.Matches)
	require.Zero(t, catalog.resolves.Load(), "applying a confirmed source must not re-resolve")

	req := f.newRequest("GET", linkedPreviewPath, nil, nil)
	result := make(chan int, 1)
	go func() {
		response, err := f.client.Do(req)
		if err != nil {
			t.Error(err)
			result <- 0
			return
		}
		defer response.Body.Close()
		result <- response.StatusCode
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("provider was not called")
	}
	require.Equal(t, 204, f.call("DELETE", linkedPreviewPath, nil, nil).status)
	release <- struct{}{}
	require.Equal(t, 409, <-result)
	assertProblem(t, f.call("PATCH", linkedBookPath, `{"title":"Stale title","linked_source":{"provider":"hardcover","work_id":"42"}}`, nil), 409, "book_match_changed")
	actual := decodeWeb[Document](t, f.call("GET", linkedBookPath, nil, nil))
	require.Equal(t, saved.Title, actual.Title)
	require.Equal(t, new([]DocumentMatch{{Provider: Openlibrary, WorkId: "OL20W"}}), actual.Matches)
}
