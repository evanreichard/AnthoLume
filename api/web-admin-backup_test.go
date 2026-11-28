package api

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const adminBackupEndpoint = "/api/v1/admin/backup"

func TestFailedFullBackupLeavesNoExportAndAllowsRetry(t *testing.T) {
	f := newWebFixture(t)
	f.register("owner")
	covers := filepath.Join(f.cfg.DataPath, "covers")
	require.NoError(t, os.Remove(covers))
	r := f.call("GET", adminBackupEndpoint+"?full=true", nil, nil)
	assertProblem(t, r, 500, "storage_error")
	require.Empty(t, r.header.Get("Content-Disposition"))
	temporary, err := filepath.Glob(filepath.Join(f.cfg.ConfigPath, ".backup-export-*"))
	require.NoError(t, err)
	require.Empty(t, temporary)
	require.NoError(t, os.Mkdir(covers, 0700))
	require.Equal(t, 200, f.call("GET", adminBackupEndpoint+"?full=true", nil, nil).status)
}

func TestDatabaseBackupOmitsHardcoverCredentials(t *testing.T) {
	f := newWebFixture(t)
	f.register("owner")
	const marker = "synthetic Hardcover ciphertext in the live database"
	f.exec(`INSERT INTO hardcover_links SELECT account_id, ? FROM account_identities WHERE user_id='owner'`, []byte(marker))
	r := f.call("GET", adminBackupEndpoint, nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	require.NotContains(t, string(r.body), marker)
	var links int
	require.NoError(t, openExportedCatalog(t, r.body).QueryRow(`SELECT count(*) FROM hardcover_links`).Scan(&links))
	require.Zero(t, links)
	require.Equal(t, 1, f.count("hardcover_links"))
}

func openExportedCatalog(t *testing.T, data []byte) *sql.DB {
	t.Helper()
	name := filepath.Join(t.TempDir(), adminBackupName)
	require.NoError(t, os.WriteFile(name, data, 0600))
	catalog, err := sql.Open("sqlite", snapshotURI(name))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, catalog.Close()) })
	return catalog
}
