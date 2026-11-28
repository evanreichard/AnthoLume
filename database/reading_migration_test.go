package database

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"reichard.io/antholume/config"
)

func openPreReactDatabase(t *testing.T, cfg *config.Config) *DBManager {
	t.Helper()
	fixture, err := os.ReadFile(filepath.Join("..", "api", "testdata", "pre-react.db"))
	require.NoError(t, err)
	path := filepath.Join(cfg.ConfigPath, cfg.DBName+".db")
	require.NoError(t, os.WriteFile(path, fixture, 0600))
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	require.NoError(t, db.Ping())
	mgr := &DBManager{DB: db, cfg: cfg}
	t.Cleanup(func() { require.NoError(t, mgr.DB.Close()) })
	return mgr
}

func TestStartupUpgradePreservesReadingHistoryAndLegacyPlacement(t *testing.T) {
	dir := t.TempDir()
	db := openPreReactDatabase(t, &config.Config{DBType: "sqlite", DBName: "populated", ConfigPath: dir, DataPath: filepath.Join(dir, "data")})
	external := filepath.Join(dir, "external-library")
	_, err := db.DB.Exec(`INSERT INTO users(id,pass,auth_hash) VALUES('alice','synthetic','hash');
		INSERT INTO documents(id,title,basepath,filepath) VALUES('book','Untouched title',?,'./original.epub');
		INSERT INTO devices(id,user_id,device_name) VALUES('device-b','alice','B'),('device-a','alice','A');
		INSERT INTO document_progress(user_id,document_id,device_id,percentage,progress,created_at) VALUES
		('alice','book','device-b',.99,'earlier position','2026-01-01T00:00:00Z'),
		('alice','book','device-a',.1,'latest position','2026-01-02T00:00:00Z');
		INSERT INTO activity(user_id,document_id,device_id,start_time,duration,start_percentage,end_percentage)
		VALUES('alice','book','device-a','2026-01-01T00:00:00Z',10,.1,.2)`, external)
	require.NoError(t, err)
	history := func() string {
		t.Helper()
		var value string
		require.NoError(t, db.DB.QueryRow(`SELECT json_group_array(json_array(device_id,percentage,progress,created_at))
			FROM (SELECT * FROM document_progress WHERE user_id='alice' AND document_id='book' ORDER BY device_id)`).Scan(&value))
		return value
	}
	before := history()
	require.NoError(t, db.Reload(t.Context()))
	require.Equal(t, before, history())
	var revision, duration int
	var position, device, path, legacyPath string
	var fraction float64
	require.NoError(t, db.DB.QueryRow(`SELECT h.revision,h.position,h.fraction,h.device_id,d.filepath,r.legacy_path
		FROM reading_heads h JOIN documents d ON d.id=h.document_id JOIN storage_roots r ON r.id=d.storage_root_id
		WHERE h.user_id='alice' AND d.id='book'`).Scan(&revision, &position, &fraction, &device, &path, &legacyPath))
	require.Zero(t, revision)
	require.Equal(t, "latest position", position)
	require.Equal(t, .1, fraction)
	require.Equal(t, "device-a", device)
	require.Equal(t, "original.epub", path)
	require.Equal(t, external, legacyPath)
	require.NoError(t, db.DB.QueryRow(`SELECT duration FROM activity WHERE user_id='alice' AND document_id='book'`).Scan(&duration))
	require.Equal(t, 10, duration)

	provider, err := migrationProvider(db.DB)
	require.NoError(t, err)
	_, err = provider.DownTo(t.Context(), 20240510123707)
	require.ErrorContains(t, err, "downgrade is unsafe")
}

func TestTombstoningDocumentRemovesReadingState(t *testing.T) {
	db := NewMgr(&config.Config{DBType: "memory"})
	defer db.DB.Close()
	_, err := db.DB.Exec(`INSERT INTO users(id,pass,auth_hash) VALUES('a','p','h'); INSERT INTO documents(id) VALUES('d');
		INSERT INTO reading_heads(user_id,document_id,revision,position) VALUES('a','d',0,'x');
		INSERT INTO reading_receipts(user_id,event_id,document_id,kind,payload_version,payload,digest,observed_at,status,code)
		VALUES('a','e','d','activity',1,'{}','digest','2026-01-01T00:00:00Z',200,'');`)
	require.NoError(t, err)
	_, err = db.DB.Exec(`UPDATE documents SET deleted=1 WHERE id='d'`)
	require.NoError(t, err)
	var heads, receipts int
	require.NoError(t, db.DB.QueryRow(`SELECT (SELECT count(*) FROM reading_heads), (SELECT count(*) FROM reading_receipts)`).Scan(&heads, &receipts))
	require.Zero(t, heads)
	require.Zero(t, receipts)
}
