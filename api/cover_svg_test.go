package api

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func requireCoverPolicy(t *testing.T, r webResponse) {
	t.Helper()
	csp := r.header.Get("Content-Security-Policy")
	require.Equal(t, "sandbox", strings.TrimSpace(strings.Split(csp, ";")[0]))
	require.Contains(t, csp, "default-src 'none'")
	require.Contains(t, csp, "img-src data:")
	require.Contains(t, csp, "frame-ancestors 'none'")
	require.Equal(t, "nosniff", r.header.Get("X-Content-Type-Options"))
	require.Equal(t, "private, no-store", r.header.Get("Cache-Control"))
}

func TestCoverServesRealSVGWithInertNavigationPolicy(t *testing.T) {
	f := newWebFixture(t)
	f.register("alice")
	cover := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10" fill="red"/></svg>`)
	require.NoError(t, os.WriteFile(filepath.Join(f.cfg.DataPath, "covers", "cover.svg"), cover, 0600))
	f.exec("INSERT INTO documents(id,coverfile) VALUES('svg','cover.svg'),('missing','gone.svg')")
	const path = "/api/v1/documents/svg/cover"
	r := f.call("GET", path, nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	require.Equal(t, cover, r.body)
	require.Contains(t, r.header.Get("Content-Type"), "image/svg+xml")
	requireCoverPolicy(t, r)
	r = f.call("GET", path, nil, map[string]string{"Range": "bytes=0-7"})
	require.Equal(t, 206, r.status, string(r.body))
	require.Equal(t, cover[:8], r.body)
	requireCoverPolicy(t, r)

	assertProblem(t, f.call("GET", "/api/v1/documents/missing/cover", nil, nil), 404, "not_found")
	headers := map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:password"))}
	r = f.call("GET", "/api/opds/documents/missing/cover", nil, headers)
	require.Equal(t, 200, r.status, string(r.body))
	fallback, err := os.ReadFile("../assets/images/no-cover.jpg")
	require.NoError(t, err)
	require.Equal(t, fallback, r.body)
	require.Contains(t, r.header.Get("Content-Type"), "image/jpeg")
	requireCoverPolicy(t, r)
}
