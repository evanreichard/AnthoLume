package api

import (
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFullBackupRestoresOnAnotherInstanceWithLocalMappingsAndNewGeneration(t *testing.T) {
	source := newWebFixture(t)
	source.readingSetup()
	archivedSession := source.bootstrap().User
	sourceLibrary := filepath.Join(source.cfg.DataPath, "documents")
	sourceExternal := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(sourceLibrary, "book.epub"), []byte("archived book"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(sourceLibrary, "untracked.epub"), []byte("not in the catalog"), 0600))
	cover, err := os.ReadFile("../assets/icons/icon192.png")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(source.cfg.DataPath, "covers", "cover.png"), cover, 0600))
	require.NoError(t, os.WriteFile(filepath.Join(sourceExternal, "reference.epub"), []byte("source mount"), 0600))
	source.exec(`INSERT INTO storage_roots(id,label,path,managed) VALUES
		('shared','Shared',?,0),('source-only','Source only',?,0)`, sourceExternal, sourceLibrary)
	source.exec(`UPDATE documents SET filepath='book.epub',storage_root_id='library',coverfile='cover.png' WHERE id='book_a';
		INSERT INTO documents(id,filepath,storage_root_id) VALUES
		('reference','reference.epub','shared'),('unmapped','untracked.epub','source-only');
		INSERT INTO auto_import_rules(id,name,root_id,enabled,watch,interval_minutes,reference)
		VALUES('watch','Watch shared mount','shared',1,1,15,1)`)
	progress := source.call("POST", "/api/v1/me/reading-progress", progressPayload("0", .25), nil)
	require.Equal(t, 200, progress.status, string(progress.body))
	preview := source.call("GET", adminBackupEndpoint+"/preview", nil, nil)
	require.Equal(t, 200, preview.status, string(preview.body))
	require.Equal(t, AdminBackupPreview{Files: 1, Bytes: int64(len("archived book"))}, decodeWeb[AdminBackupPreview](t, preview))
	archive := source.call("GET", adminBackupEndpoint+"?full=true", nil, nil)
	require.Equal(t, 200, archive.status, string(archive.body))

	dest := newWebFixture(t)
	dest.register("destination-owner")
	localLibrary, localExternal := t.TempDir(), t.TempDir()
	for id, path := range map[string]string{libraryRoot: localLibrary, "shared": localExternal} {
		r := dest.call("PUT", "/api/v1/admin/storage-roots", AdminStorageRootInput{Id: id, Label: id, Path: path}, nil)
		require.Equal(t, 204, r.status, string(r.body))
	}
	require.NoError(t, os.WriteFile(filepath.Join(localExternal, "reference.epub"), []byte("destination mount"), 0600))

	const restore = "/api/v1/admin/restore"
	staged := dest.call("POST", restore, string(archive.body), map[string]string{"Content-Type": "application/octet-stream"})
	require.Equal(t, 200, staged.status, string(staged.body))
	candidate := decodeWeb[AdminRestore](t, staged)
	require.Equal(t, 2, candidate.Files) // One managed book and its cover.
	require.Equal(t, &localLibrary, candidate.LibraryPath)
	require.Zero(t, dest.count("documents"))
	applied := dest.call("PATCH", restore, AdminRestoreApply{Token: candidate.Token}, nil)
	require.Equal(t, 204, applied.status, string(applied.body))

	// Replay the archived user's cookie, not just the applying admin's cleared cookie.
	// Both fixtures use the same signing key, and the archived account still exists.
	archived := *dest
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	archived.client = &http.Client{Jar: jar, Timeout: dest.client.Timeout}
	sourceURL := source.newRequest("GET", "/api/v1/session", nil, nil).URL
	destURL := dest.newRequest("GET", "/api/v1/session", nil, nil).URL
	cookies := source.client.Jar.Cookies(sourceURL)
	require.NotEmpty(t, cookies)
	jar.SetCookies(destURL, cookies)
	assertProblem(t, archived.call("GET", "/api/v1/documents", nil, nil), 401, "unauthenticated")

	dest.bootstrap()
	login := dest.call("POST", "/api/v1/session/login", Credentials{Username: "alice", Password: "password"}, nil)
	require.Equal(t, 200, login.status, string(login.body))
	fresh := decodeWeb[Session](t, login)
	dest.setSession(fresh)
	require.Equal(t, archivedSession.AccountId, fresh.User.AccountId)
	require.NotEqual(t, archivedSession.ReadingGeneration, fresh.User.ReadingGeneration)
	for route, want := range map[string]string{
		"book_a/file": "archived book", "book_a/cover": string(cover), "reference/file": "destination mount",
	} {
		r := dest.call("GET", "/api/v1/documents/"+route, nil, nil)
		require.Equal(t, 200, r.status, string(r.body))
		require.Equal(t, want, string(r.body))
	}
	assertProblem(t, dest.call("GET", "/api/v1/documents/unmapped/file", nil, nil), 404, "not_found")
	require.FileExists(t, filepath.Join(localLibrary, "book.epub"))
	var enabled bool
	require.NoError(t, dest.db.DB.QueryRow(`SELECT enabled FROM auto_import_rules WHERE id='watch'`).Scan(&enabled))
	require.False(t, enabled)

	var fraction float64
	require.NoError(t, dest.db.DB.QueryRow(`SELECT fraction FROM reading_heads WHERE user_id='alice' AND document_id='book_a'`).Scan(&fraction))
	require.Equal(t, .25, fraction)
	next := progressPayload("1", .75)
	const progressPath = "/api/v1/me/reading-progress"
	queuedGeneration := map[string]string{"X-AnthoLume-Reading-Generation": archivedSession.ReadingGeneration}
	assertProblem(t, dest.call("POST", progressPath, next, queuedGeneration), 409, "stale_reading_generation")
	assertProblem(t, dest.call("POST", "/api/v1/me/activity", activityPayload(), queuedGeneration), 409, "stale_reading_generation")
	withoutGeneration := *dest
	withoutGeneration.generation = ""
	assertProblem(t, withoutGeneration.call("POST", progressPath, next, nil), 409, "stale_reading_generation")
	require.Equal(t, 1, dest.count("reading_receipts"))
	require.Zero(t, dest.count("activity"))
	r := dest.call("POST", progressPath, next, nil)
	require.Equal(t, 200, r.status, string(r.body))
}
