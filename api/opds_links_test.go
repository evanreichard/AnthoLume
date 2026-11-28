package api

import (
	"encoding/base64"
	"encoding/xml"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"reichard.io/antholume/opds"
)

func TestOPDSBasicAuthAndPublishedResourceLinks(t *testing.T) {
	f := newWebFixture(t)
	f.register("alice")
	f.client.Jar = nil
	book, err := os.ReadFile("../_test_files/alice.epub")
	require.NoError(t, err)
	cover := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10" fill="red"/></svg>`)
	require.NoError(t, os.WriteFile(filepath.Join(f.cfg.DataPath, "documents", "public.EPUB"), book, 0600))
	require.NoError(t, os.WriteFile(filepath.Join(f.cfg.DataPath, "covers", "public.svg"), cover, 0600))
	const id = "opaque/é+%?a=b&c=d#part"
	f.exec("INSERT INTO documents(id,title,filepath,coverfile) VALUES(?,?,?,?)", id, id, "public.EPUB", "public.svg")
	r := f.call("GET", "/api/opds", nil, nil)
	require.Equal(t, 401, r.status)
	require.Equal(t, `Basic realm="restricted", charset="UTF-8"`, r.header.Get("WWW-Authenticate"))
	require.Empty(t, r.header.Get("Retry-After"))

	headers := map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:password"))}
	r = f.call("GET", "/api/opds", nil, headers)
	require.Equal(t, 200, r.status)
	require.Contains(t, r.header.Get("Content-Type"), "application/xml")
	require.Contains(t, string(r.body), "/api/opds/search.xml")
	require.Contains(t, string(r.body), "search={searchTerms}")
	r = f.call("GET", "/api/opds/documents", nil, headers)
	require.Equal(t, 200, r.status, string(r.body))
	require.Contains(t, string(r.body), "&amp;")
	var feed opds.Feed
	require.NoError(t, xml.Unmarshal(r.body, &feed))
	require.Len(t, feed.Entries, 1)
	entry := feed.Entries[0]
	require.Equal(t, id, entry.Title)
	relations := make([]string, 0, len(entry.Links))
	for _, link := range entry.Links {
		relations = append(relations, link.Rel)
		parsed, err := url.Parse(link.Href)
		require.NoError(t, err, link.Href)
		require.False(t, parsed.IsAbs())
		require.Empty(t, parsed.Host)
		require.Empty(t, parsed.RawQuery)
		require.Empty(t, parsed.Fragment)
		result := f.call("GET", link.Href, nil, headers)
		require.Equal(t, 200, result.status, link.Href)
		switch link.Rel {
		case "http://opds-spec.org/acquisition":
			require.Equal(t, "/api/opds/documents/"+id+"/file", parsed.Path)
			require.Equal(t, "application/epub+zip", link.TypeLink)
			require.Equal(t, book, result.body)
		case "http://opds-spec.org/image":
			require.Equal(t, "/api/opds/documents/"+id+"/cover", parsed.Path)
			require.Contains(t, result.header.Get("Content-Type"), "image/svg+xml")
			require.Equal(t, cover, result.body)
			requireCoverPolicy(t, result)
		}
	}
	require.ElementsMatch(t, []string{"http://opds-spec.org/acquisition", "http://opds-spec.org/image"}, relations)
}
