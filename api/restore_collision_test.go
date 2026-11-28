package api

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRestoreCollisionPublishesOnlyWithCatalog(t *testing.T) {
	f := newWebFixture(t)
	owner := f.register("owner").User
	stage := t.TempDir()
	library := filepath.Join(f.cfg.DataPath, "documents")
	f.exec(`INSERT INTO documents(id,filepath,storage_root_id) VALUES('archived','first.epub','library')`)
	require.NoError(t, f.api.writeVerifiedSnapshot(t.Context(), filepath.Join(stage, adminBackupName)))
	f.exec(`UPDATE documents SET id='live' WHERE id='archived'`)

	books := filepath.Join(stage, "documents", libraryRoot)
	// The first book collides, then installation of z/ fails because z is a live file.
	require.NoError(t, os.MkdirAll(filepath.Join(books, "z"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(books, "first.epub"), []byte("snapshot"), 0600))
	live := filepath.Join(library, "first.epub")
	require.NoError(t, os.WriteFile(live, []byte("original"), 0600))
	obstruction := filepath.Join(library, "z")
	require.NoError(t, os.WriteFile(obstruction, nil, 0600))
	require.Error(t, f.api.applyStagedRestore(t.Context(), stage, library))
	entries, err := os.ReadDir(library)
	require.NoError(t, err)
	require.Len(t, entries, 2, "failed restore left files in the live library")
	require.FileExists(t, obstruction)
	require.NoError(t, os.Remove(obstruction))
	require.NoError(t, os.Remove(filepath.Join(books, "z")))

	// Publication Failure - Block the live catalog write after the collision copy is installed.
	f.exec(`PRAGMA busy_timeout=0`)
	writer, err := sql.Open("sqlite", filepath.Join(f.cfg.ConfigPath, f.cfg.DBName+".db")+"?_txlock=immediate")
	require.NoError(t, err)
	defer writer.Close()
	lock, err := writer.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer lock.Rollback()
	require.ErrorContains(t, f.api.applyStagedRestore(t.Context(), stage, library), "database is locked")
	require.NoError(t, lock.Rollback())
	entries, err = os.ReadDir(library)
	require.NoError(t, err)
	require.Len(t, entries, 1, "failed catalog publication left files in the live library")
	require.FileExists(t, live)

	var id string
	require.NoError(t, f.db.DB.QueryRow(`SELECT id FROM documents`).Scan(&id))
	require.Equal(t, "live", id)
	stillSignedIn := f.bootstrap().User
	require.NotNil(t, stillSignedIn)
	require.Equal(t, owner.ReadingGeneration, stillSignedIn.ReadingGeneration)

	require.NoError(t, f.api.applyStagedRestore(t.Context(), stage, library))
	var path string
	require.NoError(t, f.db.DB.QueryRow(`SELECT id,filepath FROM documents`).Scan(&id, &path))
	require.Equal(t, "archived", id)
	require.NotEqual(t, "first.epub", path)
	restored, err := os.ReadFile(filepath.Join(library, path))
	require.NoError(t, err)
	require.Equal(t, "snapshot", string(restored))
	original, err := os.ReadFile(live)
	require.NoError(t, err)
	require.Equal(t, "original", string(original))
}
