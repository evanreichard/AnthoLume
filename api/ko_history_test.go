package api

import (
	"testing"

	"github.com/stretchr/testify/require"
	"reichard.io/antholume/database"
)

func TestRealKOHTTPDeterministicHistoricalTie(t *testing.T) {
	f := newWebFixture(t)
	f.readingSetup()
	f.exec(`INSERT INTO devices(id,user_id,device_name) VALUES('device-b','alice','B'),('device-a','alice','A');
		INSERT INTO document_progress(user_id,document_id,device_id,percentage,progress,created_at) VALUES
		('alice','book_a','device-b',0.95,'B historical','2026-01-01T00:00:00Z'),
		('alice','book_a','device-a',0.15,'A historical exact','2026-01-01T00:00:00Z');
		DROP TABLE auto_import_rules`)
	f.rewindReactMigrations()
	f.server.Close()
	require.NoError(t, f.api.Stop())
	require.NoError(t, f.db.DB.Close())
	f.db = database.NewMgr(f.cfg)
	f.start()
	// A later rename must not change the legacy device name captured during migration.
	f.exec(`UPDATE devices SET device_name='Renamed' WHERE id='device-a' AND user_id='alice'`)
	r := koSyncHTTP(t, f, "GET", "/api/ko/syncs/progress/book_a", "", koHeaders(), nil)
	assertKOSyncGolden(t, r, 200, `{"document":"book_a","percentage":0.15,"progress":"A historical exact","device":"A","device_id":"device-a","timestamp":1767225600}`)
	head := f.state()
	require.Equal(t, "0", head.Revision)
	require.Equal(t, "A historical exact", *head.Position)
}
