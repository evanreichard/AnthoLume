package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAdminCanRemapReferencedBooksAfterSourceMoves(t *testing.T) {
	f := newWebFixture(t)
	f.register("owner")
	parent := t.TempDir()
	original, moved := filepath.Join(parent, "original"), filepath.Join(parent, "moved")
	require.NoError(t, os.Mkdir(original, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(original, "book.epub"), []byte("referenced book"), 0600))
	setRoot := func(path string) {
		t.Helper()
		r := f.call("PUT", "/api/v1/admin/storage-roots", AdminStorageRootInput{Id: "external", Label: "External", Path: path}, nil)
		require.Equal(t, 204, r.status, string(r.body))
	}
	setRoot(original)
	f.exec(`INSERT INTO documents(id,filepath,storage_root_id) VALUES('reference','book.epub','external')`)
	require.NoError(t, os.Rename(original, moved))
	const fileURL = "/api/v1/documents/reference/file"
	assertProblem(t, f.call("GET", fileURL, nil, nil), 404, "not_found")
	setRoot(moved)
	r := f.call("GET", fileURL, nil, nil)
	require.Equal(t, 200, r.status)
	require.Equal(t, "referenced book", string(r.body))
}
