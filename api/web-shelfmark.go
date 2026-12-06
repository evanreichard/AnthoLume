package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"reichard.io/antholume/database"
	"reichard.io/antholume/shelfmark"
)

func (s *webAPI) shelfmarkSettings(ctx context.Context) (ShelfmarkSettings, error) {
	if s.api.shelfmark == nil {
		return ShelfmarkSettings{}, nil
	}
	row, err := s.api.db.Queries.GetShelfmarkSettings(ctx)
	if err != nil {
		return ShelfmarkSettings{}, err
	}
	state := ShelfmarkSettings{Configured: true, Enabled: row.Enabled == "true"}
	if err := json.Unmarshal([]byte(row.Sources), &state.Sources); err != nil {
		return ShelfmarkSettings{}, err
	}
	return state, nil
}

func (s *webAPI) GetShelfmarkSettings(ctx context.Context, _ GetShelfmarkSettingsRequestObject) (GetShelfmarkSettingsResponseObject, error) {
	state, err := s.shelfmarkSettings(requestContext(ctx))
	return GetShelfmarkSettings200JSONResponse(state), err
}

func (s *webAPI) SetShelfmarkSettings(ctx context.Context, r SetShelfmarkSettingsRequestObject) (SetShelfmarkSettingsResponseObject, error) {
	if s.api.shelfmark == nil {
		return nil, adminFailure(http.StatusConflict, "shelfmark_unconfigured")
	}
	sources, err := json.Marshal(r.Body.Sources)
	if err != nil {
		return nil, err
	}
	err = s.adminTransaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		q := s.api.db.Queries.WithTx(tx)
		if _, err := q.UpdateSettings(ctx, database.UpdateSettingsParams{Name: "shelfmark_enabled", Value: strconv.FormatBool(r.Body.Enabled)}); err != nil {
			return err
		}
		_, err := q.UpdateSettings(ctx, database.UpdateSettingsParams{Name: "shelfmark_sources", Value: string(sources)})
		return err
	})
	return SetShelfmarkSettings200JSONResponse{Configured: true, Enabled: r.Body.Enabled, Sources: r.Body.Sources}, err
}

func (s *webAPI) ListShelfmarkSources(ctx context.Context, _ ListShelfmarkSourcesRequestObject) (ListShelfmarkSourcesResponseObject, error) {
	if s.api.shelfmark == nil {
		return nil, adminFailure(http.StatusConflict, "shelfmark_unconfigured")
	}
	sources, err := s.api.shelfmark.Sources(requestContext(ctx))
	if err != nil {
		return nil, shelfmarkError(err, "")
	}
	out := make(ListShelfmarkSources200JSONResponse, 0, len(sources))
	for _, source := range sources {
		out = append(out, ShelfmarkSource{Name: source.Name, DisplayName: source.DisplayName})
	}
	return out, nil
}

func (s *webAPI) requireShelfmarkSettings(ctx context.Context) (ShelfmarkSettings, error) {
	state, err := s.shelfmarkSettings(ctx)
	if err != nil {
		return state, err
	}
	if !state.Configured {
		return state, adminFailure(http.StatusConflict, "shelfmark_unconfigured")
	}
	if !state.Enabled {
		return state, adminFailure(http.StatusConflict, "shelfmark_disabled")
	}
	return state, nil
}

func (s *webAPI) requireShelfmark(ctx context.Context) error {
	_, err := s.requireShelfmarkSettings(ctx)
	return err
}

func shelfmarkError(err error, notFoundCode string) error {
	if errors.Is(err, shelfmark.ErrNotFound) && notFoundCode != "" {
		return adminFailure(http.StatusNotFound, notFoundCode)
	}
	return adminFailure(http.StatusBadGateway, "shelfmark_upstream_error")
}

func shelfmarkBook(book shelfmark.Book) ShelfmarkBook {
	return ShelfmarkBook{Provider: book.Provider, Id: book.ID, Title: book.Title, Author: book.Author, Description: book.Description, Year: book.Year, HasCover: book.HasCover}
}

func shelfmarkRelease(release shelfmark.Release) ShelfmarkRelease {
	var author *string
	if release.Author != "" {
		author = new(release.Author)
	}
	return ShelfmarkRelease{Key: release.Key, Source: release.Source, Title: release.Title, Author: author, Format: release.Format,
		Size: release.Size, Language: release.Language, Indexer: release.Indexer}
}

func shelfmarkRequestedRelease(row database.ShelfmarkRelease) (ShelfmarkRelease, error) {
	at, err := time.Parse(time.RFC3339Nano, row.RequestedAt)
	if err != nil {
		return ShelfmarkRelease{}, err
	}
	release := shelfmarkRelease(shelfmark.Release{Key: row.ReleaseKey, Source: row.Source, Title: row.ReleaseTitle,
		Author: row.ReleaseAuthor, Format: row.Format, Size: row.Size, Language: row.Language, Indexer: row.Indexer})
	release.Request = &ShelfmarkRequestInfo{Username: row.Username, RequestedAt: at.UTC(), State: ShelfmarkRequestInfoState(row.State)}
	return release, nil
}

func (s *webAPI) SearchShelfmark(ctx context.Context, r SearchShelfmarkRequestObject) (SearchShelfmarkResponseObject, error) {
	ctx = requestContext(ctx)
	if err := s.requireShelfmark(ctx); err != nil {
		return nil, err
	}
	query := strings.TrimSpace(r.Params.Q)
	if query == "" {
		return nil, adminFailure(http.StatusBadRequest, "invalid_request")
	}
	books, err := s.api.shelfmark.Search(ctx, query)
	if err != nil {
		return nil, shelfmarkError(err, "")
	}
	out := make(SearchShelfmark200JSONResponse, 0, len(books))
	if len(books) == 0 {
		return out, nil
	}
	keys := make([][2]string, 0, len(books))
	for _, book := range books {
		keys = append(keys, [2]string{book.Provider, book.ID})
	}
	encoded, err := json.Marshal(keys)
	if err != nil {
		return nil, err
	}
	rows, err := s.api.db.Queries.CountShelfmarkBookReleases(ctx, string(encoded))
	if err != nil {
		return nil, err
	}
	counts := make(map[[2]string]int, len(rows))
	for _, row := range rows {
		counts[[2]string{row.Provider, row.BookID}] = int(row.RequestCount)
	}
	for i, source := range books {
		book := shelfmarkBook(source)
		book.RequestCount = counts[keys[i]]
		out = append(out, book)
	}
	return out, nil
}

func (s *webAPI) GetShelfmarkCover(ctx context.Context, r GetShelfmarkCoverRequestObject) (GetShelfmarkCoverResponseObject, error) {
	request := requestContext(ctx)
	if err := s.requireShelfmark(request); err != nil {
		return nil, err
	}
	data, media, err := s.api.shelfmark.Cover(request, r.Params.Provider, r.Params.Id)
	if err != nil {
		return nil, shelfmarkError(err, "shelfmark_cover_not_found")
	}
	setCoverResponseHeaders(ginContext(ctx).Writer)
	return GetShelfmarkCover200ImageResponse{Body: bytes.NewReader(data), ContentType: media, ContentLength: int64(len(data))}, nil
}

func (s *webAPI) ListShelfmarkRequests(ctx context.Context, r ListShelfmarkRequestsRequestObject) (ListShelfmarkRequestsResponseObject, error) {
	ctx = requestContext(ctx)
	if err := s.requireShelfmark(ctx); err != nil {
		return nil, err
	}
	var offset int64
	if r.Params.Offset != nil {
		offset = int64(*r.Params.Offset)
	}
	rows, err := s.api.db.Queries.ListShelfmarkRequests(ctx, offset)
	if err != nil {
		return nil, err
	}
	out := make(ListShelfmarkRequests200JSONResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, ShelfmarkBook{Provider: row.Provider, Id: row.BookID, Title: row.BookTitle, Author: row.Author,
			Description: row.Description, Year: int(row.Year), HasCover: row.HasCover, RequestCount: int(row.RequestCount)})
	}
	return out, nil
}

func (s *webAPI) ListShelfmarkRequestedReleases(ctx context.Context, r ListShelfmarkRequestedReleasesRequestObject) (ListShelfmarkRequestedReleasesResponseObject, error) {
	ctx = requestContext(ctx)
	if err := s.requireShelfmark(ctx); err != nil {
		return nil, err
	}
	rows, err := s.api.db.Queries.ListShelfmarkRequestedReleases(ctx, database.ListShelfmarkRequestedReleasesParams{Provider: r.Params.Provider, BookID: r.Params.Id})
	if err != nil {
		return nil, err
	}
	out := make(ListShelfmarkRequestedReleases200JSONResponse, 0, len(rows))
	for _, row := range rows {
		release, err := shelfmarkRequestedRelease(row)
		if err != nil {
			return nil, err
		}
		out = append(out, release)
	}
	return out, nil
}

func (s *webAPI) ListShelfmarkReleases(ctx context.Context, r ListShelfmarkReleasesRequestObject) (ListShelfmarkReleasesResponseObject, error) {
	ctx = requestContext(ctx)
	state, err := s.requireShelfmarkSettings(ctx)
	if err != nil {
		return nil, err
	}
	var sources []string
	if state.Sources != nil {
		sources = *state.Sources
	}
	list, err := s.api.shelfmark.Releases(ctx, r.Params.Provider, r.Params.Id, sources)
	if err != nil {
		return nil, shelfmarkError(err, "shelfmark_book_not_found")
	}
	out := ListShelfmarkReleases200JSONResponse{Releases: make([]ShelfmarkRelease, 0, len(list.Releases)), Partial: list.Partial}
	if match := list.Recommendation; match != nil {
		out.Recommendation = &ShelfmarkRecommendation{
			ReleaseKey: match.ReleaseKey,
			Basis:      ShelfmarkRecommendationBasis(match.Basis),
		}
	}
	if len(list.Releases) == 0 {
		return out, nil
	}
	keys := make([]string, 0, len(list.Releases))
	for _, release := range list.Releases {
		keys = append(keys, release.Key)
	}
	encoded, err := json.Marshal(keys)
	if err != nil {
		return nil, err
	}
	rows, err := s.api.db.Queries.FindShelfmarkReleaseRequests(ctx, string(encoded))
	if err != nil {
		return nil, err
	}
	requests := make(map[string]*ShelfmarkRequestInfo, len(rows))
	for _, row := range rows {
		release, err := shelfmarkRequestedRelease(row)
		if err != nil {
			return nil, err
		}
		requests[release.Key] = release.Request
	}
	for _, item := range list.Releases {
		release := shelfmarkRelease(item)
		release.Request = requests[item.Key]
		if release.Request == nil {
			release.Selection = &item.Selection
		}
		out.Releases = append(out.Releases, release)
	}
	return out, nil
}

func (s *webAPI) CreateShelfmarkRequest(ctx context.Context, r CreateShelfmarkRequestRequestObject) (CreateShelfmarkRequestResponseObject, error) {
	username := webUser(ctx).UserName
	ctx = requestContext(ctx)
	if err := s.requireShelfmark(ctx); err != nil {
		return nil, err
	}
	queries := s.api.db.Queries
	key := r.Body.ReleaseKey
	book, release, err := s.api.shelfmark.OpenSelection(r.Body.Provider, r.Body.Id, key, r.Body.Selection)
	if err != nil {
		return nil, adminFailure(http.StatusBadRequest, "shelfmark_invalid_selection")
	}
	s.api.shelfmarkSubmissions.RLock()
	defer s.api.shelfmarkSubmissions.RUnlock()
	if s.api.shelfmarkStopped {
		return nil, adminFailure(http.StatusServiceUnavailable, "server_busy")
	}
	row, err := s.claimShelfmarkRelease(ctx, database.ClaimShelfmarkReleaseParams{
		Source: release.Source, ReleaseKey: release.Key, ReleaseTitle: release.Title, ReleaseAuthor: release.Author,
		Format: release.Format, Size: release.Size, Language: release.Language, Indexer: release.Indexer,
		Provider: book.Provider, BookID: book.ID, BookTitle: book.Title, Author: book.Author, Description: book.Description,
		Year: int64(book.Year), HasCover: book.HasCover, Username: username, RequestedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z"),
	})
	if errors.Is(err, sql.ErrNoRows) {
		row, err = queries.GetShelfmarkRelease(ctx, key)
		if err == nil {
			return s.shelfmarkReleaseResponse(ctx, book, row)
		}
	}
	if err != nil {
		return nil, err
	}

	dispatch := context.WithoutCancel(ctx)
	err = s.api.shelfmark.Download(dispatch, release)
	var state ShelfmarkRequestInfoState
	switch {
	case errors.Is(err, shelfmark.ErrRejected):
		state = ShelfmarkRejected
	case err == nil:
		state = ShelfmarkQueued
	default:
		return s.shelfmarkReleaseResponse(ctx, book, row)
	}
	row.State = string(state)
	// Known Outcome - Wait for the database connection rather than discarding Shelfmark's acknowledgement.
	if err := queries.SetShelfmarkReleaseState(dispatch, database.SetShelfmarkReleaseStateParams{ReleaseKey: key, State: row.State}); err != nil {
		return nil, err
	}
	return s.shelfmarkReleaseResponse(ctx, book, row)
}

func (s *webAPI) claimShelfmarkRelease(ctx context.Context, params database.ClaimShelfmarkReleaseParams) (database.ShelfmarkRelease, error) {
	// Claim Ownership - A browser disconnect must not leave a committed claim without a download.
	claim, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	tx, err := s.api.db.DB.BeginTx(claim, nil)
	if err != nil {
		return database.ShelfmarkRelease{}, err
	}
	defer tx.Rollback()
	row, err := s.api.db.Queries.WithTx(tx).ClaimShelfmarkRelease(claim, params)
	if err != nil {
		return row, err
	}
	return row, tx.Commit()
}

func (s *webAPI) shelfmarkReleaseResponse(ctx context.Context, book shelfmark.Book, row database.ShelfmarkRelease) (CreateShelfmarkRequestResponseObject, error) {
	release, err := shelfmarkRequestedRelease(row)
	if err != nil {
		return nil, err
	}
	count, err := s.api.db.Queries.CountShelfmarkBookRequests(ctx, database.CountShelfmarkBookRequestsParams{Provider: book.Provider, BookID: book.ID})
	return CreateShelfmarkRequest200JSONResponse{Release: release, RequestCount: int(count)}, err
}
