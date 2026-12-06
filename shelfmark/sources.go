package shelfmark

import (
	"context"
	"errors"
	"strings"
)

type Source struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
}

func (c *Client) Sources(ctx context.Context) ([]Source, error) {
	var rows []struct {
		Source
		Enabled               bool     `json:"enabled"`
		SupportedContentTypes []string `json:"supported_content_types"`
	}
	if err := c.get(ctx, "/api/release-sources", nil, &rows); err != nil {
		return nil, err
	}
	if rows == nil {
		return nil, errors.New("invalid Shelfmark sources response")
	}
	sources := make([]Source, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		if !segment.MatchString(row.Name) || strings.TrimSpace(row.DisplayName) == "" || seen[row.Name] {
			return nil, errors.New("invalid Shelfmark sources response")
		}
		seen[row.Name] = true
		if !row.Enabled {
			continue
		}
		for _, contentType := range row.SupportedContentTypes {
			if contentType == "ebook" {
				sources = append(sources, row.Source)
				break
			}
		}
	}
	return sources, nil
}
