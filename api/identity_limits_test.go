package api

import (
	"testing"

	"github.com/stretchr/testify/require"
	"reichard.io/antholume/reading"
)

func TestCredentialWorkIsBoundedAndStorageFailureDoesNotExpireIdentity(t *testing.T) {
	f := newWebFixture(t)
	f.register("alice")
	for i := 0; i < cap(f.api.identitySlots); i++ {
		f.api.identitySlots <- struct{}{}
	}
	r := f.call("POST", "/api/v1/session/login", Credentials{Username: "alice", Password: "password"}, nil)
	assertProblem(t, r, 503, "service_unavailable")
	require.Equal(t, "60", r.header.Get("Retry-After"))
	for i := 0; i < cap(f.api.identitySlots); i++ {
		<-f.api.identitySlots
	}
	require.NoError(t, f.db.DB.Close())
	assertProblem(t, f.call("GET", "/api/v1/session", nil, nil), 500, "storage_error")
}

func TestWebReadingFencesRecreatedAccount(t *testing.T) {
	f := newWebFixture(t)
	f.readingSetup()
	original := f.bootstrap().User.AccountId
	const devices = "/api/v1/me/devices"
	const path = "/api/v1/me/reading-progress"
	event := progressPayload("0", .4)
	require.Equal(t, 200, f.call("POST", path, event, nil).status)

	f.exec("DELETE FROM users WHERE id='alice'")
	assertProblem(t, f.call("POST", path, event, nil), 401, "unauthenticated")
	replacement := f.register("alice")
	require.NotEqual(t, original, replacement.User.AccountId)

	// In-Flight Write - Authentication preceded deletion, but storage sees the replacement account.
	stale := reading.WithAccountID(t.Context(), original)
	err := f.api.reading.RegisterDevice(stale, "alice", "web-device", "Original browser")
	var failure *reading.Failure
	require.ErrorAs(t, err, &failure)
	require.Equal(t, &reading.Failure{Status: 401, Code: "unauthenticated"}, failure)
	require.Zero(t, f.count("devices"))

	require.Equal(t, 200, f.call("POST", devices, Device{Id: "web-device", Name: "Replacement browser"}, nil).status)
	assertProblem(t, f.call("POST", path, event, map[string]string{"X-AnthoLume-Account": original}), 401, "account_changed")
	require.Equal(t, "0", f.state().Revision)
	require.Zero(t, f.count("reading_receipts"))
	require.Equal(t, 200, f.call("POST", path, progressPayload("0", .6), map[string]string{"X-AnthoLume-Account": replacement.User.AccountId}).status)
	require.Equal(t, "1", f.state().Revision)
}
