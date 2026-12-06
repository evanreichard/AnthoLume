package shelfmark

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const releaseSearchTimeout = 300 * time.Second

type Release struct {
	Key, Source                                    string
	Title, Author, Format, Size, Language, Indexer string
	Selection                                      string `json:",omitempty"`
	payload                                        json.RawMessage
}

type ReleaseList struct {
	Book           Book
	Releases       []Release
	Partial        bool
	Recommendation *Recommendation
}

type Recommendation struct {
	ReleaseKey, Basis string
}

type verifiedRelease struct {
	release            Release
	payload            []byte
	info               json.RawMessage
	contentType        json.RawMessage
	conflictingAuthors bool
	bookTitle          string
	series             seriesMetadata
}

type upstreamRelease struct {
	Source      string          `json:"source"`
	SourceID    string          `json:"source_id"`
	ContentType json.RawMessage `json:"content_type"`
	Title       string          `json:"title"`
	Author      json.RawMessage `json:"author"`
	Format      string          `json:"format"`
	Language    string          `json:"language"`
	Size        string          `json:"size"`
	Indexer     string          `json:"indexer"`
	Extra       struct {
		Author    json.RawMessage `json:"author"`
		Info      json.RawMessage `json:"info"`
		BookTitle json.RawMessage `json:"book_title"`
		Formats   json.RawMessage `json:"formats"`
		seriesMetadata
	} `json:"extra"`
}

func verifyRelease(raw json.RawMessage) (verifiedRelease, bool) {
	var row upstreamRelease
	if json.Unmarshal(raw, &row) != nil || !segment.MatchString(row.Source) || strings.TrimSpace(row.SourceID) == "" || len(row.SourceID) > 4096 || strings.TrimSpace(row.Title) == "" || !row.hasEPUB() {
		return verifiedRelease{}, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return verifiedRelease{}, false
	}
	// Keep Shelfmark's release fields, not action parameters such as priority or user overrides.
	payload := map[string]json.RawMessage{"content_type": json.RawMessage(`"ebook"`), "format": json.RawMessage(`"epub"`)}
	for _, key := range []string{"source", "source_id", "title", "language", "size", "size_bytes", "download_url", "info_url", "protocol", "indexer", "seeders", "peers", "extra"} {
		if value, ok := fields[key]; ok {
			payload[key] = value
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return verifiedRelease{}, false
	}
	author, extraAuthor := metadataString(row.Author), metadataString(row.Extra.Author)
	conflict := author != "" && extraAuthor != "" && authorName(author) != authorName(extraAuthor)
	if author == "" {
		author = extraAuthor
	}
	key := sha256.Sum256([]byte(row.Source + "\x00" + row.SourceID))
	return verifiedRelease{release: Release{
		Key: hex.EncodeToString(key[:]), Source: row.Source,
		Title: row.Title, Author: author, Format: "epub", Size: row.Size, Language: row.Language, Indexer: row.Indexer,
	}, payload: body, info: row.Extra.Info, contentType: row.ContentType, conflictingAuthors: conflict,
		bookTitle: metadataString(row.Extra.BookTitle), series: row.Extra.seriesMetadata}, true
}

func (r upstreamRelease) hasEPUB() bool {
	if strings.EqualFold(strings.TrimSpace(r.Format), "epub") {
		return true
	}
	var formats []string
	if json.Unmarshal(r.Extra.Formats, &formats) == nil {
		for _, format := range formats {
			if strings.EqualFold(strings.TrimSpace(format), "epub") {
				return true
			}
		}
	}
	return false
}

func metadataString(raw json.RawMessage) string {
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return strings.TrimSpace(value)
}

type upstreamReleaseList struct {
	Book     metadataBook      `json:"book"`
	Releases []json.RawMessage `json:"releases"`
	Errors   []json.RawMessage `json:"errors"`
}

func (c *Client) sourceReleases(ctx context.Context, provider, id, source string) (upstreamReleaseList, error) {
	var result upstreamReleaseList
	params := url.Values{"provider": {provider}, "book_id": {id}, "content_type": {"ebook"}, "source": {source}}
	if err := c.get(ctx, "/api/releases", params, &result); err != nil {
		return result, err
	}
	if result.Book.Provider != provider || result.Book.ID != id || strings.TrimSpace(result.Book.Title) == "" || result.Releases == nil {
		return result, errors.New("invalid Shelfmark releases response")
	}
	for _, raw := range result.Releases {
		var row struct {
			Source string `json:"source"`
		}
		if json.Unmarshal(raw, &row) != nil || row.Source != source {
			return result, errors.New("invalid Shelfmark release source attribution")
		}
	}
	if len(result.Errors) > 0 && len(result.Releases) == 0 {
		return result, errors.New("Shelfmark source search failed")
	}
	return result, nil
}

// Releases searches in discovery order for nil sources, or in the caller's selected order otherwise.
func (c *Client) Releases(ctx context.Context, provider, id string, sources []string) (ReleaseList, error) {
	if !validBookKey(provider, id) {
		return ReleaseList{}, errors.New("invalid Shelfmark book identifier")
	}
	if err := ctx.Err(); err != nil {
		return ReleaseList{}, err
	}
	out := ReleaseList{Book: Book{Provider: provider, ID: id}, Releases: make([]Release, 0)}
	if sources != nil && len(sources) == 0 {
		return out, nil
	}
	for _, source := range sources {
		if !segment.MatchString(source) {
			return ReleaseList{}, errors.New("invalid Shelfmark source name")
		}
	}
	available, err := c.Sources(ctx)
	if err != nil {
		return ReleaseList{}, err
	}
	if sources == nil {
		sources = make([]string, 0, len(available))
		for _, source := range available {
			sources = append(sources, source.Name)
		}
	}
	enabled := make(map[string]bool, len(available))
	for _, source := range available {
		enabled[source.Name] = true
	}
	selected := make([]string, 0, len(sources))
	for _, source := range sources {
		if enabled[source] {
			selected = append(selected, source)
			delete(enabled, source)
		}
	}
	if len(selected) == 0 {
		return out, nil
	}
	results := make([]upstreamReleaseList, len(selected))
	errs := make([]error, len(selected))
	var searches sync.WaitGroup
	for i, source := range selected {
		searches.Go(func() {
			results[i], errs[i] = c.sourceReleases(ctx, provider, id, source)
		})
	}
	searches.Wait()
	if err := ctx.Err(); err != nil {
		return ReleaseList{}, err
	}
	var merged upstreamReleaseList
	succeeded := false
	for i, result := range results {
		if errs[i] != nil {
			out.Partial = true
			continue
		}
		if !succeeded {
			merged.Book = result.Book
			succeeded = true
		}
		merged.Releases = append(merged.Releases, result.Releases...)
		out.Partial = out.Partial || len(result.Errors) > 0
	}
	if !succeeded {
		return ReleaseList{}, errors.New("all Shelfmark source searches failed")
	}
	out.Book = c.normalize(merged.Book)
	match := newReleaseMatcher(merged.Book)
	type assessment struct {
		score int
		basis string
	}
	matches := make(map[string]assessment)
	for _, raw := range merged.Releases {
		if err := ctx.Err(); err != nil {
			return ReleaseList{}, err
		}
		item, ok := verifyRelease(raw)
		if _, seen := matches[item.release.Key]; !ok || seen {
			continue
		}
		selection, err := c.sealSelection(out.Book, item)
		if err != nil {
			out.Partial = true
			continue
		}
		isbn := match.isbnEvidence(item)
		matches[item.release.Key] = assessment{score: match.score(item, isbn), basis: match.approvalBasis(item, isbn)}
		item.release.Selection = selection
		out.Releases = append(out.Releases, item.release)
	}
	sort.SliceStable(out.Releases, func(i, j int) bool {
		return matches[out.Releases[i].Key].score > matches[out.Releases[j].Key].score
	})
	for i, release := range out.Releases {
		if basis := matches[release.Key].basis; basis != "" {
			out.Recommendation = &Recommendation{ReleaseKey: release.Key, Basis: basis}
			copy(out.Releases[1:i+1], out.Releases[:i])
			out.Releases[0] = release
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return ReleaseList{}, err
	}
	return out, nil
}

func (c *Client) Download(ctx context.Context, release Release) error {
	item, ok := verifyRelease(release.payload)
	if !ok {
		return ErrInvalidSelection
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %w", ErrRejected, err)
	}
	res, err := c.do(ctx, http.MethodPost, c.endpoint("/api/releases/download", nil), item.payload, true)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var response struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	if err := decode(res.Body, &response); err == nil {
		switch res.StatusCode {
		case http.StatusOK:
			if response.Status == "queued" {
				return nil
			}
		case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
			if response.Error != "" {
				return fmt.Errorf("%w (HTTP %d)", ErrRejected, res.StatusCode)
			}
		case http.StatusInternalServerError:
			if response.Error == "Release is already in the download queue" {
				return ErrRejected
			}
		}
	}
	return fmt.Errorf("uncertain Shelfmark download outcome (HTTP %d)", res.StatusCode)
}
