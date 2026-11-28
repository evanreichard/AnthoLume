package shelfmark

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReleaseApprovalRequiresMatchingBookAndEbookEvidence(t *testing.T) {
	matcher := newReleaseMatcher(metadataBook{Title: "Dune", Authors: []string{"Frank Herbert"}, ISBN13: "9780804429573", Language: "en"})
	const sameISBN = `{"ISBN-10":["0-8044-2957-X"]}`
	for _, tc := range []struct {
		name, title, author, format, language, info, want string
	}{
		{"filename byline", "Frank Herbert — Dune [EPUB]", "", "", "en", "", "title_author"},
		{"equivalent structured ISBN", "Dune", "", "pdf", "en", sameISBN, "isbn"},
		{"no byline", "Dune", "", "epub", "en", "", ""},
		{"study guide with matching ISBN", "Study Guide to Dune", "Frank Herbert", "epub", "en", sameISBN, ""},
		{"conflicting byline with matching ISBN", "Frank Herbert - Dune", "Another Author", "epub", "en", sameISBN, ""},
		{"conflicting ISBN", "Dune", "Frank Herbert", "epub", "en", `{"ISBN-13":["9780140328721"]}`, ""},
		{"conflicting language", "Dune", "Frank Herbert", "epub", "fr", "", ""},
		{"audiobook", "Dune", "Frank Herbert", "mp3", "en", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := verifiedRelease{
				release: Release{Title: tc.title, Author: tc.author, Format: tc.format, Language: tc.language},
				info:    json.RawMessage(tc.info),
			}
			require.Equal(t, tc.want, matcher.approvalBasis(item, matcher.isbnEvidence(item)))
		})
	}
}
