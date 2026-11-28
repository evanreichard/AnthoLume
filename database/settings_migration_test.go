package database

import (
	"testing"

	"github.com/stretchr/testify/require"
	"reichard.io/antholume/config"
	dbmigrations "reichard.io/antholume/database/migrations"
)

func TestSettingsMigrationKeepsNewestRowPerName(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db := openPreReactDatabase(t, &config.Config{DBType: "sqlite", DBName: "settings", ConfigPath: dir, DataPath: dir})
	provider, err := migrationProvider(db.DB)
	require.NoError(t, err)
	_, err = provider.UpTo(dbmigrations.WithRestoreStorageDataPath(ctx, dir), 20261126000004)
	require.NoError(t, err)
	_, err = db.DB.Exec(`INSERT INTO settings(id, name, value, created_at) VALUES
		(1001, 'migration_test', 'first', '2026-01-02T12:00:00Z'),
		(1002, 'other_preference', 'untouched', '2026-01-02T12:00:00Z'),
		(1003, 'migration_test', 'latest', '2026-01-01T12:00:00Z')`)
	require.NoError(t, err)

	require.NoError(t, MigrateRestore(ctx, db.DB, dir))
	var value string
	require.NoError(t, db.DB.QueryRow(`SELECT value FROM settings WHERE name='migration_test'`).Scan(&value))
	require.Equal(t, "latest", value)
	require.NoError(t, db.DB.QueryRow(`SELECT value FROM settings WHERE name='other_preference'`).Scan(&value))
	require.Equal(t, "untouched", value)
	saved, err := New(db.DB).UpdateSettings(ctx, UpdateSettingsParams{Name: "migration_test", Value: "updated"})
	require.NoError(t, err)
	require.EqualValues(t, 1003, saved.ID)
	require.Equal(t, "updated", saved.Value)
}
