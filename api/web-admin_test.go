package api

import (
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAdminRoutesRequireAdminBeforeInputValidation(t *testing.T) {
	f := newWebFixture(t)
	spec, err := loadOpenAPISpec()
	require.NoError(t, err)
	parameter := regexp.MustCompile(`\{[^{}]+\}`)
	check := func(status int, code string) {
		t.Helper()
		routes := 0
		for pattern, item := range spec.Paths.Map() {
			if !strings.HasPrefix(pattern, "/api/v1/admin/") {
				continue
			}
			path := parameter.ReplaceAllString(pattern, "example")
			for method := range item.Operations() {
				routes++
				t.Run(code+"/"+method+" "+pattern, func(t *testing.T) {
					assertProblem(t, f.call(method, path, nil, nil), status, code)
				})
			}
		}
		require.NotZero(t, routes)
	}
	check(http.StatusUnauthorized, "unauthenticated")
	f.register("member")
	f.exec(`UPDATE users SET admin=0 WHERE id='member'`)
	check(http.StatusForbidden, "forbidden")
}

func TestAdminUsersRequireCurrentRoleAndDeleteWithoutAutomaticBackup(t *testing.T) {
	f := newWebFixture(t)
	f.register("alice")
	path := "/api/v1/admin/users"
	created := f.call("POST", path, AdminUserCreate{Username: "bob", Password: "member password", IsAdmin: true}, nil)
	require.Equal(t, 201, created.status, string(created.body))
	require.JSONEq(t, `{"id":"bob","is_admin":true}`, string(created.body))
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	other := *f
	other.client = &http.Client{Jar: jar}
	other.bootstrap()
	require.Equal(t, 200, other.call("POST", "/api/v1/session/login", Credentials{Username: "bob", Password: "member password"}, nil).status)
	other.bootstrap()
	require.Equal(t, 200, other.call("GET", path, nil, nil).status)
	assertProblem(t, f.call("DELETE", path+"/alice", nil, nil), 409, "current_admin")
	admin := false
	require.Equal(t, 200, f.call("PATCH", path+"/bob", AdminUserUpdate{IsAdmin: &admin}, nil).status)
	assertProblem(t, other.call("GET", path, nil, nil), 403, "forbidden")
	password := "replacement password"
	require.Equal(t, 200, f.call("PATCH", path+"/bob", AdminUserUpdate{Password: &password}, nil).status)
	assertProblem(t, other.call("GET", path, nil, nil), 401, "unauthenticated")

	f.exec(`INSERT INTO user_streaks VALUES ('bob', 'DAY', 9, '2026-01-01', '2026-01-09', 9,
		'2026-01-01', '2026-01-09', 'UTC', '2026-01-10T00:00:00Z', '2026-01-09T00:00:00Z', '2026-01-10T00:00:00Z')`)
	require.NoError(t, f.db.CacheTempTables(t.Context()))
	require.Equal(t, 1, f.count("user_streaks"))
	deleted := f.call("DELETE", path+"/bob", nil, nil)
	require.Equal(t, 204, deleted.status, string(deleted.body))
	require.Equal(t, 1, f.count("users"))
	require.Zero(t, f.count("user_streaks"))
	_, err = os.Stat(filepath.Join(f.cfg.ConfigPath, "backups"))
	require.ErrorIs(t, err, os.ErrNotExist)
}
