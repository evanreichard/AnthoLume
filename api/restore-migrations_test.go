package api

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	dbmigrations "reichard.io/antholume/database/migrations"
)

func TestStartupRestoreMigratesReleasedFullBackup(t *testing.T) {
	name, source := copyPreReactBackup(t)
	_, err := source.Exec(`CREATE TABLE custom_metadata (note TEXT); INSERT INTO custom_metadata VALUES ('keep me')`)
	require.NoError(t, err)
	require.NoError(t, source.Close())
	original, err := os.ReadFile(name)
	require.NoError(t, err)
	book := []byte("original book bytes")
	payload := zipStoragePaths(t, "my library.db", original, []string{"documents/old.epub"}, book)

	f := newWebFixture(t)
	require.NoError(t, f.api.RestoreFreshInstance(t.Context(), bytes.NewReader(payload)))
	var position, path, root string
	require.NoError(t, f.db.DB.QueryRow(`SELECT h.position,d.filepath,d.storage_root_id FROM reading_heads h JOIN documents d ON d.id=h.document_id WHERE h.user_id='old-owner'`).Scan(&position, &path, &root))
	require.Equal(t, "old position", position)
	require.Equal(t, libraryRoot, root)
	require.Equal(t, "old.epub", path)
	data, err := os.ReadFile(filepath.Join(f.cfg.DataPath, "documents", path))
	require.NoError(t, err)
	require.Equal(t, book, data)
	var note string
	require.NoError(t, f.db.DB.QueryRow(`SELECT note FROM custom_metadata`).Scan(&note))
	require.Equal(t, "keep me", note)
	require.ErrorContains(t, f.api.RestoreFreshInstance(t.Context(), bytes.NewReader(payload)), "requires a fresh database")
}

func TestRestoreCannotStageFailedMigration(t *testing.T) {
	f := newWebFixture(t)
	f.register("owner")
	name, snapshot := copyPreReactBackup(t)
	_, err := snapshot.Exec(`ALTER TABLE documents RENAME TO missing_documents`)
	require.NoError(t, err)
	require.NoError(t, snapshot.Close())
	payload, err := os.ReadFile(name)
	require.NoError(t, err)
	r := f.call("POST", "/api/v1/admin/restore", string(payload), map[string]string{"Content-Type": "application/octet-stream"})
	assertProblem(t, r, 400, "incompatible_restore_database")
	_, err = os.Stat(filepath.Join(f.api.adminBackupDir(), "restore-ready"))
	require.ErrorIs(t, err, os.ErrNotExist)
	stillSignedIn := f.bootstrap().User
	require.NotNil(t, stillSignedIn)
	require.Equal(t, "owner", stillSignedIn.Id)
}

func copyPreReactBackup(t *testing.T) (string, *sql.DB) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "pre-react.db"))
	require.NoError(t, err)
	name := filepath.Join(t.TempDir(), adminBackupName)
	require.NoError(t, os.WriteFile(name, data, 0600))
	db, err := sql.Open("sqlite", name)
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return name, db
}

func upgradeTestBackupTo(t *testing.T, db *sql.DB, version int64) {
	t.Helper()
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, os.DirFS("../database/migrations"))
	require.NoError(t, err)
	ctx := dbmigrations.WithRestoreStorageDataPath(context.Background(), t.TempDir())
	_, err = provider.UpTo(ctx, version)
	require.NoError(t, err)
}
