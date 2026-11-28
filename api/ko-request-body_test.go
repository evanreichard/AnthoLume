package api

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestKOProgressBodyLimit(t *testing.T) {
	f := newWebFixture(t)
	f.register("alice")
	const payload = `{"document":"book","device":"reader","progress":"1","percentage":0.1}`
	send := func(size int) webResponse {
		body := io.MultiReader(strings.NewReader(payload), strings.NewReader(strings.Repeat(" ", size-len(payload))))
		req := httptest.NewRequest("PUT", "/api/ko/syncs/progress", body)
		require.EqualValues(t, -1, req.ContentLength)
		req.Header.Set("Content-Type", "application/json")
		for key, value := range koHeaders() {
			req.Header.Set(key, value)
		}
		w := httptest.NewRecorder()
		f.api.Handler().ServeHTTP(w, req)
		return webResponse{w.Code, w.Header(), w.Body.Bytes()}
	}
	assertKOSyncGolden(t, send(koSingleBodyLimit+1), 413, `{"code":2000,"message":"Request body too large"}`)
	require.Zero(t, f.count("reading_heads"))
	r := send(koSingleBodyLimit)
	require.Equal(t, 200, r.status, string(r.body))
	require.Equal(t, 1, f.count("reading_heads"))
}
