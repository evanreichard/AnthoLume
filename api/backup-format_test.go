package api

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBackupArchiveLimits(t *testing.T) {
	var budget backupArchiveBudget
	require.Error(t, budget.add(adminBackupName, maxAdminBackupBytes+1))
	require.NoError(t, budget.add(adminBackupName, maxAdminBackupBytes))
	require.NoError(t, budget.add("covers/cover.png", maxLibraryBackup-maxAdminBackupBytes))
	require.Error(t, budget.add("documents/library/book.epub", 1))
	budget = backupArchiveBudget{entries: maxBackupEntries - 1}
	require.NoError(t, budget.add("covers/last.png", 0))
	require.Error(t, budget.add("covers/extra.png", 0))
}

func TestBackupPreviewDoesNotBlockReadingAndExportRequiresIdleLibrary(t *testing.T) {
	f := newWebFixture(t)
	f.readingSetup()
	book := []byte("synthetic book fixture")
	require.NoError(t, os.WriteFile(filepath.Join(f.cfg.DataPath, "documents", "book.epub"), book, 0600))
	f.exec(`UPDATE documents SET filepath='book.epub',storage_root_id='library' WHERE id='book_a'`)
	f.client.Timeout = 2 * time.Second

	books, err := f.api.previewBookList(t.Context())
	require.NoError(t, err)
	preview, err := books.walk(t.Context(), func(name string, _ *os.File) error {
		require.Equal(t, "book.epub", name)
		r := f.call("POST", "/api/v1/me/reading-progress", progressPayload("0", .25), nil)
		require.Equal(t, 200, r.status, string(r.body))
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, AdminBackupPreview{Files: 1, Bytes: int64(len(book))}, preview)

	f.api.libraryWrite.Lock()
	defer f.api.libraryWrite.Unlock()
	assertProblem(t, f.call("GET", adminBackupEndpoint+"?full=true", nil, nil), 409, "server_busy")
	r := f.call("GET", "/api/v1/documents/book_a/file", nil, nil)
	require.Equal(t, 200, r.status)
	require.Equal(t, book, r.body)
}
