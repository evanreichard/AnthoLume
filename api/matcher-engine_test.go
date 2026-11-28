package api

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"reichard.io/antholume/metadata"
)

type matcherEngineCatalog struct {
	lookup  func(context.Context, []metadata.MatcherInput, func(string, []metadata.LookupMatch, error) error) error
	resolve func(context.Context, string, string, string) (metadata.LookupMatch, error)
}

func (matcherEngineCatalog) Lookup(context.Context, string) ([]metadata.LookupMatch, error) {
	return nil, errors.New("matcher must use the batch adapter")
}

func (matcherEngineCatalog) Cover(context.Context, int64) ([]byte, error) {
	return nil, errors.New("matcher does not fetch covers by ID")
}

func (matcherEngineCatalog) CoverFromMatch(context.Context, metadata.LookupMatch) ([]byte, error) {
	return nil, errors.New("matcher test did not expect an asset request")
}

func (c matcherEngineCatalog) LookupMatcherBatch(ctx context.Context, books []metadata.MatcherInput, emit func(string, []metadata.LookupMatch, error) error) error {
	if c.lookup == nil {
		return errors.New("test did not expect batch lookup")
	}
	return c.lookup(ctx, books, emit)
}

func (c matcherEngineCatalog) Resolve(ctx context.Context, work, edition, isbn string) (metadata.LookupMatch, error) {
	return c.resolve(ctx, work, edition, isbn)
}

func TestMatcherCachesOnlySuccessfulLookupsUntilExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		catalog := matcherEngineCatalog{lookup: func(_ context.Context, books []metadata.MatcherInput, emit func(string, []metadata.LookupMatch, error) error) error {
			calls++
			if calls == 1 {
				return errors.New("upstream unavailable")
			}
			return emit(books[0].ID, nil, nil)
		}}
		api := &API{metadataCatalogs: map[MetadataProvider]catalogProvider{Openlibrary: catalog}}
		lookup := func() []BookMatcherOutcome {
			var rows []BookMatcherOutcome
			book := metadata.MatcherInput{ID: "book", Title: "Earthsea"}
			require.NoError(t, api.runMatcherLookups(t.Context(), Openlibrary, []metadata.MatcherInput{book}, func(row BookMatcherOutcome) error {
				rows = append(rows, row)
				return nil
			}))
			return rows
		}
		require.Equal(t, []BookMatcherOutcome{{DocumentId: "book", Error: new("lookup_failed")}}, lookup())
		want := []BookMatcherOutcome{{DocumentId: "book", Candidates: &[]BookMatcherCandidate{}}}
		require.Equal(t, want, lookup())
		require.Equal(t, want, lookup())
		require.Equal(t, 2, calls)
		time.Sleep(matcherCacheTTL)
		require.Equal(t, want, lookup())
		require.Equal(t, 3, calls)
	})
}
