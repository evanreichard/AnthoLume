package api

import (
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
)

func TestWebLibrarySearchAndExternalFileBoundary(t *testing.T) {
	f := newWebFixture(t)
	f.register("alice")
	external := t.TempDir()
	book, err := os.ReadFile("../_test_files/alice.epub")
	require.NoError(t, err)
	original := filepath.Join(external, "original.epub")
	require.NoError(t, os.WriteFile(original, book, 0600))
	f.exec(`INSERT INTO storage_roots(id,label,path,managed) VALUES('external','External',?,0)`, external)
	f.exec(`INSERT INTO documents(id,title,storage_root_id,filepath,deleted) VALUES
		('opaque-book','Literal %_ Title','external','original.epub',false),
		('other','Other','external','original.epub',false),
		('deleted','Removed %_ Title','external','original.epub',true)`)
	r := f.call("GET", "/api/v1/documents?page_size=1&q=%25_", nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	page := decodeWeb[DocumentPage](t, r)
	require.Equal(t, 1, page.Total)
	require.Len(t, page.Items, 1)
	doc := page.Items[0]
	require.Equal(t, "opaque-book", doc.Id)
	require.True(t, doc.FileAvailable)
	require.Equal(t, int64(len(book)), *doc.FileSizeBytes)
	require.NotContains(t, string(r.body), external)
	require.NotContains(t, string(r.body), "filepath")
	assertProblem(t, f.call("GET", "/api/v1/documents/deleted", nil, nil), 404, "not_found")

	const file = "/api/v1/documents/opaque-book/file"
	r = f.call("GET", file, nil, nil)
	require.Equal(t, 200, r.status)
	require.Equal(t, book, r.body)
	require.Equal(t, "application/epub+zip", r.header.Get("Content-Type"))
	require.Equal(t, "private, no-store", r.header.Get("Cache-Control"))
	require.Contains(t, r.header.Get("Content-Disposition"), "attachment")
	r = f.call("GET", file, nil, map[string]string{"Range": "bytes=4-15"})
	require.Equal(t, 206, r.status)
	require.Equal(t, book[4:16], r.body)
	require.Contains(t, r.header.Get("Content-Range"), "bytes 4-15/")

	// There are real files at both escaped paths, so a 404 proves rejection, not just absence.
	require.NoError(t, os.WriteFile(filepath.Join(f.cfg.DataPath, "secret.epub"), book, 0600))
	require.NoError(t, os.Symlink(original, filepath.Join(f.cfg.DataPath, "documents", "escape.epub")))
	f.exec(`INSERT INTO documents(id,filepath) VALUES('traversal','../secret.epub'),('symlink','escape.epub')`)
	for _, id := range []string{"traversal", "symlink"} {
		assertProblem(t, f.call("GET", "/api/v1/documents/"+id+"/file", nil, nil), 404, "not_found")
	}
}

type overlayAssets struct {
	primary  fs.FS
	fallback fs.FS
}

func (o overlayAssets) Open(name string) (fs.File, error) {
	f, err := o.primary.Open(name)
	if err == nil {
		return f, nil
	}
	return o.fallback.Open(name)
}

func TestAppShellBoundaryAndRetirementBootstrap(t *testing.T) {
	f := newWebFixture(t)
	const shell = `<!doctype html><html><body>compiled fixture</body></html>`
	assets := overlayAssets{fstest.MapFS{
		shellPathsFile:                      {Data: []byte(`["/","/read/local"]`)},
		"assets/app/index.html":             {Data: []byte(shell)},
		"assets/app/sw.js":                  {Data: []byte("// compiled worker")},
		"assets/app/manifest.json":          {Data: []byte(`{"start_url":"/","scope":"/"}`)},
		"assets/app/assets/app-abcdefgh.js": {Data: []byte("// hashed chunk")},
	}, os.DirFS("..")}
	require.NoError(t, CheckAppAssets(assets))
	f.server.Close()
	require.NoError(t, f.api.Stop())
	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)
	f.cfg.PublicOrigin = "http://" + server.Listener.Addr().String()
	app, err := NewAPI(f.db, f.cfg, assets)
	require.NoError(t, err)
	server.Config.Handler = app.Handler()
	server.Start()
	f.server, f.api = server, app

	for _, path := range []string{"/read/local?id=local-book", "/?antholume-retirement=legacy-v1"} {
		r := f.call("GET", path, nil, nil)
		require.Equal(t, 200, r.status, path)
		require.Equal(t, shell, string(r.body))
		require.Equal(t, "no-cache", r.header.Get("Cache-Control"))
		require.Equal(t, "DENY", r.header.Get("X-Frame-Options"))
		require.Contains(t, r.header.Get("Content-Security-Policy"), "object-src 'none'")
	}
	for _, path := range []string{"/read/typo", "/read%2flocal", "/logout", "/assets/app/index.html", "/api/v1/unknown"} {
		r := f.call("GET", path, nil, nil)
		require.Equal(t, 404, r.status, path)
		require.NotContains(t, string(r.body), shell)
	}
	require.Equal(t, 404, f.call("POST", "/login", nil, nil).status)
	r := f.call("GET", "/sw.js", nil, nil)
	require.Equal(t, 200, r.status)
	require.Equal(t, "// compiled worker", string(r.body))
	require.Equal(t, "no-cache", r.header.Get("Cache-Control"))
	require.Equal(t, "/", r.header.Get("Service-Worker-Allowed"))
	r = f.call("GET", "/assets/app/assets/app-abcdefgh.js", nil, nil)
	require.Equal(t, 200, r.status)
	require.Contains(t, r.header.Get("Cache-Control"), "immutable")
}
