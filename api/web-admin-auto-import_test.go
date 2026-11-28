package api

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAutoImportWatchesSourceAndReportsLatestManualScan(t *testing.T) {
	f := newWebFixture(t)
	f.register("owner")
	const endpoint = "/api/v1/admin/auto-import"
	config := AdminAutoImportSettings{Name: "Inbox", RootId: importsRoot, Reference: true, Enabled: true, Watch: true, IntervalMinutes: 20}
	r := f.call("PUT", endpoint, config, nil)
	require.Equal(t, 204, r.status, string(r.body))
	assertProblem(t, f.call("PUT", endpoint, config, nil), 409, "auto_import_overlap")
	read := func() AdminAutoImport {
		r := f.call("GET", endpoint, nil, nil)
		require.Equal(t, 200, r.status, string(r.body))
		rules := decodeWeb[[]AdminAutoImport](t, r)
		require.Len(t, rules, 1)
		return rules[0]
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); f.api.RunAutoImports(ctx) }()
	defer func() { cancel(); <-done }()
	require.Eventually(t, func() bool { return read().LastScanTrigger != nil }, 8*time.Second, 150*time.Millisecond)

	dir := filepath.Join(f.cfg.DataPath, "imports")
	book, err := os.ReadFile("../_test_files/alice.epub")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "new.epub"), book, 0600))
	require.Eventually(t, func() bool {
		rule := read()
		return rule.Status == "complete" && rule.LastScanTrigger != nil && *rule.LastScanTrigger == OnChange
	}, 12*time.Second, 200*time.Millisecond)
	current := read()
	require.Equal(t, &AutoImportScanSummary{BooksAdded: 1, SourceTotal: 1}, current.ScanSummary)
	var root, path string
	require.NoError(t, f.db.DB.QueryRow(`SELECT storage_root_id,filepath FROM documents`).Scan(&root, &path))
	require.Equal(t, importsRoot, root)
	require.Equal(t, "new.epub", path)
	cancel()
	<-done

	// Drive the queued manual scan directly; only the on-change scan needs filesystem notifications.
	broken := filepath.Join(dir, "broken.epub")
	require.NoError(t, os.WriteFile(broken, []byte("not an epub"), 0600))
	old := time.Now().Add(-time.Minute)
	require.NoError(t, os.Chtimes(broken, old, old))
	caches := make(map[string]autoImportCache)
	scan := func() AdminAutoImport {
		t.Helper()
		r := f.call("POST", endpoint+"?id="+current.Id, map[string]any{}, nil)
		require.Equal(t, 204, r.status, string(r.body))
		require.True(t, f.api.runAutoImport(t.Context(), current.Id, false, caches))
		return read()
	}
	failed := scan()
	require.Equal(t, new(Manual), failed.LastScanTrigger)
	require.EqualValues(t, "errors", failed.Status)
	require.NotNil(t, failed.ScanSummary)
	require.NotNil(t, failed.ScanSummary.Errors)
	require.Len(t, *failed.ScanSummary.Errors, 1)
	require.Equal(t, "broken.epub", (*failed.ScanSummary.Errors)[0].File)
	require.NotEmpty(t, (*failed.ScanSummary.Errors)[0].Reason)
	require.NoError(t, os.Remove(broken))
	require.Equal(t, &AutoImportScanSummary{SourceTotal: 1}, scan().ScanSummary)
	require.Equal(t, 1, f.count("documents"))
}
