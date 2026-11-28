package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRejectedUploadLeavesNoFileOrCatalogEntry(t *testing.T) {
	f := newWebFixture(t)
	f.register("alice")
	assertProblem(t, f.call("POST", "/api/v1/documents", "not an EPUB", map[string]string{"Content-Type": "application/epub+zip"}), 415, "invalid_request")
	require.Zero(t, f.count("documents"))
	staged, err := filepath.Glob(filepath.Join(f.cfg.ConfigPath, ".upload-*"))
	require.NoError(t, err)
	require.Empty(t, staged)
	files, err := os.ReadDir(filepath.Join(f.cfg.DataPath, "documents"))
	require.NoError(t, err)
	require.Empty(t, files)
}
