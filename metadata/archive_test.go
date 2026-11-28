package metadata

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type archiveEntry struct {
	name string
	data string
}

func writeTestArchive(t *testing.T, entries []archiveEntry) string {
	t.Helper()
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	for _, entry := range entries {
		w, err := z.Create(entry.name)
		require.NoError(t, err)
		_, err = io.WriteString(w, entry.data)
		require.NoError(t, err)
	}
	require.NoError(t, z.Close())
	path := filepath.Join(t.TempDir(), "book")
	require.NoError(t, os.WriteFile(path, data.Bytes(), 0600))
	return path
}

func testEPUBEntries() []archiveEntry {
	return []archiveEntry{
		{"META-INF/container.xml", `<container><rootfiles><rootfile full-path="content.opf"/></rootfiles></container>`},
		{"content.opf", `<?xml version="1.0" encoding="iso-8859-1"?><package><metadata><title>Test book</title><creator>Ren` + "\xe9" + `</creator></metadata><manifest><item id="chapter" href="chapter.xhtml"/></manifest><spine><itemref idref="chapter"/></spine></package>`},
		{"chapter.xhtml", `<html><body>one two three</body></html>`},
		{"mimetype", "application/epub+zip"},
	}
}

func TestEPUBReadsDeclaredCharsetWithMimetypeAtEnd(t *testing.T) {
	info, err := GetMetadata(writeTestArchive(t, testEPUBEntries()))
	require.NoError(t, err)
	require.Equal(t, TYPE_EPUB, info.Type)
	require.Equal(t, new("Test book"), info.Title)
	require.Equal(t, new("René"), info.Author)
	require.Equal(t, new(int64(3)), info.WordCount)
}

func TestMalformedEPUBRejectsMissingPackage(t *testing.T) {
	entries := testEPUBEntries()
	entries[1].name = "other.opf"
	_, err := GetMetadata(writeTestArchive(t, entries))
	require.ErrorIs(t, err, ErrInvalidDocument)
}

func TestArchiveBombLimits(t *testing.T) {
	entries := append(testEPUBEntries(), archiveEntry{"bomb", strings.Repeat("0", 2<<20)})
	_, err := GetMetadata(writeTestArchive(t, entries))
	require.ErrorIs(t, err, ErrArchiveTooLarge)

	entries = make([]archiveEntry, maxArchiveEntries+1)
	for i := range entries {
		entries[i] = archiveEntry{fmt.Sprintf("entry-%d", i), ""}
	}
	path := writeTestArchive(t, entries)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	pos := bytes.LastIndex(data, []byte("PK\x05\x06"))
	require.NotEqual(t, -1, pos)
	// A ZIP's declared entry count must not hide an oversized directory.
	binary.LittleEndian.PutUint16(data[pos+10:pos+12], 1)
	require.NoError(t, os.WriteFile(path, data, 0600))
	_, err = GetMetadata(path)
	require.ErrorIs(t, err, ErrArchiveTooLarge)
}
