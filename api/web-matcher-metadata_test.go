package api

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"reichard.io/antholume/matcherquota"
	"reichard.io/antholume/metadata"
)

type matcherMetadataCatalog struct {
	matcherEngineCatalog
	cover func(context.Context) ([]byte, error)
}

func (c matcherMetadataCatalog) CoverFromMatch(ctx context.Context, match metadata.LookupMatch) ([]byte, error) {
	if match.CoverURL != matcherCoverURL {
		return nil, errors.New("unexpected resolved cover URL")
	}
	return c.cover(ctx)
}

const hardcoverMatchPath = "/api/v1/documents/book/matches/hardcover"

func TestMatcherFillsVerifiedMetadataAndUnlinksWithoutUndoingEdits(t *testing.T) {
	f := newWebFixture(t)
	registerMatcherReader(t, f)
	f.exec(`INSERT INTO documents(id,description,coverfile) VALUES ('book','My Synopsis','missing.png')`)
	var art bytes.Buffer
	require.NoError(t, png.Encode(&art, image.NewRGBA(image.Rect(0, 0, 12, 16))))
	var resolutions, covers atomic.Int32
	f.api.metadataCatalogs[Hardcover] = matcherMetadataCatalog{matcherEngineCatalog: matcherEngineCatalog{resolve: func(_ context.Context, work, edition, isbn string) (metadata.LookupMatch, error) {
		resolutions.Add(1)
		if work != "42" || edition != "99" || isbn != "9780765391193" {
			return metadata.LookupMatch{}, metadata.ErrInvalidLookupMatch
		}
		return metadata.LookupMatch{ID: work, EditionID: &edition, ISBN10: new("0765391198"), ISBN13: &isbn,
			Title: "Provider Title", Author: "Provider Author", Description: new("Provider Synopsis"), CoverID: new(int64(7)), CoverURL: matcherCoverURL}, nil
	}}, cover: func(ctx context.Context) ([]byte, error) {
		covers.Add(1)
		// An edit made while the provider is serving artwork must survive fill-missing.
		if _, err := f.db.DB.ExecContext(ctx, `UPDATE documents SET title='My Title' WHERE id='book'`); err != nil {
			return nil, err
		}
		return art.Bytes(), nil
	}}
	body := BookMatcherWork{WorkId: "42", MetadataMode: new(FillMissing), EditionId: new("99"), Isbn: new("9780765391193")}
	r := f.call("PUT", hardcoverMatchPath, body, nil)
	require.Equal(t, 200, r.status, string(r.body))
	require.ElementsMatch(t, []BookMatcherChangedField{BookMatcherChangedFieldAuthor, BookMatcherChangedFieldIsbn10, BookMatcherChangedFieldIsbn13, BookMatcherChangedFieldCover}, decodeWeb[BookMatcherConfirmation](t, r).ChangedFields)
	book := decodeWeb[Document](t, f.call("GET", linkedBookPath, nil, nil))
	require.Equal(t, new("My Title"), book.Title)
	require.Equal(t, new("My Synopsis"), book.Description)
	require.Equal(t, new("Provider Author"), book.Author)
	require.Equal(t, new("0765391198"), book.Isbn10)
	require.Equal(t, new("9780765391193"), book.Isbn13)
	require.Equal(t, new([]DocumentMatch{{Provider: Hardcover, WorkId: "42"}}), book.Matches)
	cover := f.call("GET", linkedBookPath+"/cover", nil, nil)
	require.Equal(t, 200, cover.status)
	require.Equal(t, art.Bytes(), cover.body)

	f.exec(`UPDATE documents SET author='Later Manual Edit' WHERE id='book'`)
	r = f.call("PUT", hardcoverMatchPath, body, nil)
	require.Equal(t, 200, r.status)
	require.JSONEq(t, `{"changed_fields":[]}`, string(r.body))
	require.EqualValues(t, 1, resolutions.Load())
	require.EqualValues(t, 1, covers.Load())
	assertProblem(t, f.call("DELETE", hardcoverMatchPath+"?work_id=43", nil, nil), 409, "book_match_changed")
	require.Equal(t, 204, f.call("DELETE", hardcoverMatchPath+"?work_id=42", nil, nil).status)
	book = decodeWeb[Document](t, f.call("GET", linkedBookPath, nil, nil))
	require.Equal(t, new("Later Manual Edit"), book.Author)
	require.True(t, book.CoverAvailable)
	require.Equal(t, new([]DocumentMatch{}), book.Matches)
}

func TestMatcherDoesNotSaveISBNWithoutVerifiedEdition(t *testing.T) {
	f := newWebFixture(t)
	registerMatcherReader(t, f)
	f.exec(`INSERT INTO documents(id,title) VALUES ('book','Original')`)
	f.api.metadataCatalogs[Openlibrary] = matcherEngineCatalog{resolve: func(_ context.Context, work, edition, _ string) (metadata.LookupMatch, error) {
		match := metadata.LookupMatch{ID: work, Title: "Catalog Title", ISBN10: new("0306406152")}
		if edition == "OL2M" {
			match.EditionID = &edition
		}
		return match, nil
	}}
	path := linkedBookPath + "/matches/openlibrary"
	assertProblem(t, f.call("PUT", path, `{"work_id":"OL1W","metadata_mode":"replace_fields","edition_id":"OL1M"}`, nil), 400, "invalid_request")
	assertProblem(t, f.call("PUT", path, `{"work_id":"OL1W","metadata_mode":"replace_fields","edition_id":"OL2M","isbn":"0765391198"}`, nil), 400, "invalid_request")
	require.Zero(t, f.count("document_identifiers"))
	book := decodeWeb[Document](t, f.call("GET", linkedBookPath, nil, nil))
	require.Equal(t, new("Original"), book.Title)

	r := f.call("PUT", path, `{"work_id":"OL1W","metadata_mode":"replace_fields"}`, nil)
	require.Equal(t, 200, r.status, string(r.body))
	require.JSONEq(t, `{"changed_fields":["title"]}`, string(r.body))
	book = decodeWeb[Document](t, f.call("GET", linkedBookPath, nil, nil))
	require.Equal(t, new("Catalog Title"), book.Title)
	require.Nil(t, book.Isbn10, "work metadata is not edition evidence")
}

func TestMatcherAbortsMetadataAndArtworkWritesOnFailure(t *testing.T) {
	f := newWebFixture(t)
	registerMatcherReader(t, f)
	f.exec(`INSERT INTO documents(id,title) VALUES ('book','Original')`)
	var art bytes.Buffer
	require.NoError(t, png.Encode(&art, image.NewRGBA(image.Rect(0, 0, 12, 16))))
	var downloads atomic.Int32
	f.api.metadataCatalogs[Hardcover] = matcherMetadataCatalog{matcherEngineCatalog: matcherEngineCatalog{resolve: func(_ context.Context, work, _, _ string) (metadata.LookupMatch, error) {
		return metadata.LookupMatch{ID: work, Title: "Catalog Title", CoverID: new(int64(7)), CoverURL: matcherCoverURL}, nil
	}}, cover: func(ctx context.Context) ([]byte, error) {
		switch downloads.Add(1) {
		case 1:
			return nil, matcherquota.ErrLimited
		case 3:
			// Another confirmation won while this request was fetching artwork.
			if _, err := f.db.DB.ExecContext(ctx, `INSERT INTO document_identifiers VALUES ('book','hardcover_book','43')`); err != nil {
				return nil, err
			}
		}
		return art.Bytes(), nil
	}}
	confirm := func() webResponse {
		return f.call("PUT", hardcoverMatchPath, `{"work_id":"42","metadata_mode":"replace_fields"}`, nil)
	}
	assertUnchanged := func(wantMatches []DocumentMatch) {
		t.Helper()
		book := decodeWeb[Document](t, f.call("GET", linkedBookPath, nil, nil))
		require.Equal(t, new("Original"), book.Title)
		require.False(t, book.CoverAvailable)
		require.Equal(t, &wantMatches, book.Matches)
		covers, err := os.ReadDir(filepath.Join(f.cfg.DataPath, "covers"))
		require.NoError(t, err)
		require.Empty(t, covers)
	}
	assertProblem(t, confirm(), 429, "rate_limited")
	assertUnchanged([]DocumentMatch{})
	f.exec(`CREATE TRIGGER refuse_test_link BEFORE INSERT ON document_identifiers BEGIN SELECT RAISE(ABORT, 'fixture write failure'); END`)
	r := confirm()
	require.Equal(t, 500, r.status, string(r.body))
	assertUnchanged([]DocumentMatch{})
	f.exec(`DROP TRIGGER refuse_test_link`)
	assertProblem(t, confirm(), 409, "book_match_changed")
	require.EqualValues(t, 3, downloads.Load())
	assertUnchanged([]DocumentMatch{{Provider: Hardcover, WorkId: "43"}})
}
