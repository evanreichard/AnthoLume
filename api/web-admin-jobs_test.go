package api

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAdminJobsCanRetryAfterRestartInterruptsOrphan(t *testing.T) {
	f := newWebFixture(t)
	f.register("owner")
	now := time.Now()
	f.exec(`INSERT INTO admin_jobs (id,kind,status,started_at,deadline) VALUES ('orphan','database_check','running',?,?)`, jobTime(now), jobTime(now.Add(adminJobLifetime)))

	f.server.Close()
	require.NoError(t, f.api.Stop())
	f.start()
	f.bootstrap()
	r := f.call("POST", "/api/v1/session/login", Credentials{Username: "owner", Password: "password"}, nil)
	require.Equal(t, 200, r.status, string(r.body))
	f.setSession(decodeWeb[Session](t, r))
	const jobs = "/api/v1/admin/jobs"
	r = f.call("GET", jobs+"?kind=database_check", nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	rows := decodeWeb[[]AdminJob](t, r)
	require.Len(t, rows, 1)
	require.Equal(t, "orphan", rows[0].Id)
	require.EqualValues(t, "interrupted", rows[0].Status)
	require.NotNil(t, rows[0].FinishedAt)

	r = f.call("POST", jobs, map[string]string{"kind": "database_check"}, nil)
	require.Equal(t, 202, r.status, string(r.body))
	job := decodeWeb[AdminJob](t, r)
	require.NotEqual(t, "orphan", job.Id)
	require.Eventually(t, func() bool {
		var status string
		err := f.db.DB.QueryRow(`SELECT status FROM admin_jobs WHERE id=?`, job.Id).Scan(&status)
		return err == nil && status == "succeeded"
	}, 3*time.Second, 20*time.Millisecond)
}
