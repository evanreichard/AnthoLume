package api

import (
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSuccessfulLegacyHeaderAuthDoesNotThrottleSynchronization(t *testing.T) {
	f := newWebFixture(t)
	f.register("alice")
	f.client.Jar = nil
	basic := map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:password"))}
	for range 12 {
		r := f.koWrite("book", "ko", .2, "same position")
		require.Equal(t, 200, r.status, string(r.body))
		r = f.call("GET", "/api/opds", nil, basic)
		require.Equal(t, 200, r.status, string(r.body))
	}
}
