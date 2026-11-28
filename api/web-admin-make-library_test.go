package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMakeLibrarySwapsRootsWithoutLosingFilesOrBookLinks(t *testing.T) {
	f := newWebFixture(t)
	f.register("owner")
	old := filepath.Join(f.cfg.DataPath, "documents")
	incoming := t.TempDir()
	for dir, contents := range map[string]string{old: "old contents", incoming: "new contents"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "same.epub"), []byte(contents), 0600))
	}
	r := f.call("PUT", "/api/v1/admin/storage-roots", AdminStorageRootInput{Id: "incoming", Label: "Incoming", Path: incoming}, nil)
	require.Equal(t, 204, r.status, string(r.body))
	f.exec(`INSERT INTO documents(id,filepath,storage_root_id) VALUES('old-book','same.epub',NULL),('new-book','same.epub','incoming');
		INSERT INTO reading_heads(user_id,document_id,position,fraction) VALUES('owner','new-book','position',0.25);
		INSERT INTO auto_import_rules(id,name,root_id,enabled,watch,interval_minutes,reference) VALUES('abc','Test rule','incoming',1,0,15,1)`)
	const endpoint = "/api/v1/admin/storage-roots/make-library"
	r = f.call("GET", endpoint+"?id=incoming", nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	plan := decodeWeb[MakeLibraryPlan](t, r)
	require.Equal(t, 1, plan.Incoming)
	require.Equal(t, 1, plan.Outgoing)
	require.Equal(t, 1, plan.PausedRules)
	stale := plan
	stale.Incoming++
	assertProblem(t, f.call("POST", endpoint, stale, nil), 409, "library_plan_changed")
	r = f.call("POST", endpoint, plan, nil)
	require.Equal(t, 204, r.status, string(r.body))
	for id, contents := range map[string]string{"old-book": "old contents", "new-book": "new contents"} {
		r = f.call("GET", "/api/v1/documents/"+id+"/file", nil, nil)
		require.Equal(t, 200, r.status, string(r.body))
		require.Equal(t, contents, string(r.body))
	}
	var position, root string
	require.NoError(t, f.db.DB.QueryRow(`SELECT h.position,d.storage_root_id FROM reading_heads h JOIN documents d ON d.id=h.document_id WHERE d.id='new-book'`).Scan(&position, &root))
	require.Equal(t, "position", position)
	require.Equal(t, libraryRoot, root)
	var enabled bool
	require.NoError(t, f.db.DB.QueryRow(`SELECT enabled FROM auto_import_rules WHERE id='abc'`).Scan(&enabled))
	require.False(t, enabled)
}
