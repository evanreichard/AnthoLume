package api

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRawDatabaseRestoreNormalizesSnapshotPageSize(t *testing.T) {
	f := newWebFixture(t)
	f.register("owner")
	f.exec(`INSERT INTO documents(id) VALUES ('archived')`)
	var liveSize int
	require.NoError(t, f.db.DB.QueryRow(`PRAGMA page_size`).Scan(&liveSize))
	name := filepath.Join(t.TempDir(), adminBackupName)
	require.NoError(t, f.api.writeVerifiedSnapshot(t.Context(), name))
	snapshot, err := sql.Open("sqlite", name)
	require.NoError(t, err)
	t.Cleanup(func() { snapshot.Close() })
	change := `PRAGMA page_size=8192; VACUUM`
	if liveSize == 8192 {
		change = `PRAGMA page_size=4096; VACUUM`
	}
	_, err = snapshot.Exec(change)
	require.NoError(t, err)
	var archivedSize int
	require.NoError(t, snapshot.QueryRow(`PRAGMA page_size`).Scan(&archivedSize))
	require.NotEqual(t, liveSize, archivedSize)
	require.NoError(t, snapshot.Close())
	payload, err := os.ReadFile(name)
	require.NoError(t, err)
	f.exec(`UPDATE documents SET id='live'`)

	const restore = "/api/v1/admin/restore"
	r := f.call("POST", restore, string(payload), map[string]string{"Content-Type": "application/octet-stream"})
	require.Equal(t, 200, r.status, string(r.body))
	candidate := decodeWeb[AdminRestore](t, r)
	require.Nil(t, candidate.LibraryPath)
	r = f.call("PATCH", restore, AdminRestoreApply{Token: candidate.Token}, nil)
	require.Equal(t, 204, r.status, string(r.body))
	var id string
	var pageSize int
	require.NoError(t, f.db.DB.QueryRow(`SELECT id,page_size FROM documents,pragma_page_size`).Scan(&id, &pageSize))
	require.Equal(t, "archived", id)
	require.Equal(t, liveSize, pageSize)
}
