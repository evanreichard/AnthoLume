package api

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBackupRequiresExplicitRepairOfUnsafeCatalogPath(t *testing.T) {
	f := newWebFixture(t)
	f.register("owner")
	f.exec(`INSERT INTO documents(id,filepath,storage_root_id,deleted) VALUES ('legacy','./book.epub','library',FALSE),('unsafe','./../book.epub','library',TRUE);
		DROP TABLE auto_import_rules`)
	f.rewindReactMigrations()
	require.NoError(t, f.db.Reload(t.Context()))
	var name string
	require.NoError(t, f.db.DB.QueryRow(`SELECT filepath FROM documents WHERE id='legacy'`).Scan(&name))
	require.Equal(t, "book.epub", name)

	r := f.call("GET", adminBackupEndpoint, nil, nil)
	assertProblem(t, r, 409, "invalid_backup_catalog")
	require.Equal(t, &AdminBackupPathIssue{DocumentId: "unsafe", Kind: Book}, decodeWeb[Problem](t, r).BackupPathIssue)
	require.Empty(t, r.header.Get("Content-Disposition"))
	const repair = adminBackupEndpoint + "/repair-path"
	request := AdminBackupPathRepair{DocumentId: "unsafe", Kind: Book}
	assertProblem(t, f.call("POST", repair, request, nil), 400, "invalid_request")
	request.ConfirmClear = new(true)
	require.Equal(t, 204, f.call("POST", repair, request, nil).status)
	r = f.call("GET", adminBackupEndpoint, nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	var cleared bool
	require.NoError(t, openExportedCatalog(t, r.body).QueryRow(`SELECT deleted AND filepath IS NULL AND storage_root_id IS NULL FROM documents WHERE id='unsafe'`).Scan(&cleared))
	require.True(t, cleared, "repair must clear only the file placement of the tombstone")
}

func TestRestoreRejectsTraversalAndDuplicateArchiveEntries(t *testing.T) {
	for name, entries := range map[string][]string{
		"second database": {"another.db"},
		"duplicate book":  {"documents/library/./book.epub", "documents/library/book.epub"},
		"traversal":       {"documents/library/./a/../book.epub"},
	} {
		t.Run(name, func(t *testing.T) {
			input := filepath.Join(t.TempDir(), "backup.zip")
			require.NoError(t, os.WriteFile(input, zipStoragePaths(t, adminBackupName, []byte("snapshot"), entries, []byte("payload")), 0600))
			var legacy bool
			_, err := extractRestore(t.Context(), input, t.TempDir(), &legacy)
			require.Error(t, err)
		})
	}
}

func zipStoragePaths(t *testing.T, dbName string, db []byte, entries []string, book []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	archive := zip.NewWriter(&b)
	for _, name := range append([]string{dbName}, entries...) {
		entry, err := archive.Create(name)
		require.NoError(t, err)
		data := book
		if name == dbName {
			data = db
		}
		_, err = entry.Write(data)
		require.NoError(t, err)
	}
	require.NoError(t, archive.Close())
	return b.Bytes()
}
