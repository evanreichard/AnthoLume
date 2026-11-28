package api

import (
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOPDSCredentialOverloadRetryAfter(t *testing.T) {
	f := newWebFixture(t)
	f.register("alice")
	f.client.Jar = nil
	const path = "/api/opds/"
	basic := map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:password"))}
	f.api.attempts = credentialLimiter{}
	for range 10 {
		require.True(t, f.api.attempts.allow("127.0.0.1"))
	}
	r := f.call("GET", path, nil, basic)
	require.Equal(t, 429, r.status, string(r.body))
	require.Equal(t, "60", r.header.Get("Retry-After"))

	f.api.attempts = credentialLimiter{}
	for range cap(f.api.identitySlots) {
		f.api.identitySlots <- struct{}{}
	}
	r = f.call("GET", path, nil, basic)
	for range cap(f.api.identitySlots) {
		<-f.api.identitySlots
	}
	require.Equal(t, 503, r.status, string(r.body))
	require.Equal(t, "60", r.header.Get("Retry-After"))
	require.Equal(t, 200, f.call("GET", path, nil, basic).status)
}
