package api

import (
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Stock reader requests do not send web Origin or CSRF headers.
func koSyncHTTP(t *testing.T, f *webFixture, method, path, body string, headers map[string]string, cookies []*http.Cookie) webResponse {
	t.Helper()
	req := f.newRequest(method, path, body, headers)
	req.Header.Del("Origin")
	req.Header.Del("X-CSRF-Token")
	req.Header.Set("Accept", "application/vnd.koreader.v1+json")
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	response, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	require.NoError(t, err)
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	return webResponse{response.StatusCode, response.Header, data}
}

// Wire goldens use koreader-sync-server's errors.lua and syncs_controller_spec.lua (46ef6b84).
func assertKOSyncGolden(t *testing.T, r webResponse, status int, body string) {
	t.Helper()
	require.Equal(t, status, r.status, string(r.body))
	require.Equal(t, "application/json", r.header.Get("Content-Type"))
	require.JSONEq(t, body, string(r.body))
}

func TestKOSyncErrorsSignupAndAuthGoldens(t *testing.T) {
	f := newWebFixture(t)
	create := func(body string) webResponse {
		return koSyncHTTP(t, f, "POST", "/api/ko/users/create", body, nil, nil)
	}
	key := md5Password("stock client password")
	body := fmt.Sprintf(`{"username":"stock-client","password":%q}`, key)
	assertKOSyncGolden(t, create(body), 201, `{"username":"stock-client"}`)
	assertKOSyncGolden(t, create(body), 402, `{"code":2002,"message":"Username is already registered."}`)
	headers := map[string]string{"x-auth-user": "stock-client", "x-auth-key": "wrong"}
	r := koSyncHTTP(t, f, "GET", "/api/ko/users/auth", "", headers, nil)
	assertKOSyncGolden(t, r, 401, `{"code":2001,"message":"Unauthorized"}`)
	require.Empty(t, r.header.Get("Retry-After"))
	headers["x-auth-key"] = key
	assertKOSyncGolden(t, koSyncHTTP(t, f, "GET", "/api/ko/users/auth", "", headers, nil), 200, `{"authorized":"OK"}`)
	assertKOSyncGolden(t, create(`{"username":"new-user","password":null}`), 403, `{"code":2003,"message":"Invalid request"}`)
	f.cfg.RegistrationEnabled = false
	assertKOSyncGolden(t, create(`{"username":"disabled","password":"key"}`), 402, `{"code":2005,"message":"User registration is disabled."}`)
	require.Equal(t, 1, f.count("users"))
}

func TestKOSyncInvalidProgressDoesNotCreateOrReplaceState(t *testing.T) {
	f := newWebFixture(t)
	f.register("alice")
	const path = "/api/ko/syncs/progress"
	require.Equal(t, 200, f.koWrite("Book_123", "reader", .32, "56").status)
	before := f.call("GET", path+"/Book_123", nil, koHeaders())
	require.Equal(t, 200, before.status, string(before.body))
	for _, payload := range []string{
		`{"document":"Book_123","progress":"overwrite","device":"reader"}`,
		`{"document":"unwritten","percentage":0,"progress":null,"device":"reader"}`,
		`{"document":"unwritten","percentage":0,"progress":"","device":false}`,
	} {
		assertKOSyncGolden(t, f.call("PUT", path, payload, koHeaders()), 403, `{"code":2003,"message":"Invalid request"}`)
	}
	assertKOSyncGolden(t, f.call("PUT", path, `{"percentage":0,"progress":"","device":"reader"}`, koHeaders()), 403, `{"code":2004,"message":"Field 'document' not provided."}`)
	assertKOSyncGolden(t, f.koWrite("a/b", "reader", .32, "56"), 403, `{"code":2007,"message":"Field 'document' contains characters the read route cannot serve."}`)
	assertKOSyncGolden(t, f.call("GET", path+"/Book_123", nil, koHeaders()), 200, string(before.body))
	require.Equal(t, 1, f.count("documents"))
	require.Equal(t, 1, f.count("devices"))
}

func TestKOSyncExplicitHeadersFenceBrowserSessionAndDevices(t *testing.T) {
	f := newWebFixture(t)
	f.register("alice")
	u, err := http.NewRequest("GET", f.server.URL, nil)
	require.NoError(t, err)
	cookies := f.client.Jar.Cookies(u.URL)
	require.NotEmpty(t, cookies)
	key := md5Password("password")
	assertKOSyncGolden(t, koSyncHTTP(t, f, "POST", "/api/ko/users/create", fmt.Sprintf(`{"username":"bob","password":%q}`, key), nil, nil), 201, `{"username":"bob"}`)
	bob := map[string]string{"x-auth-user": "bob", "x-auth-key": key}
	const path = "/api/ko/syncs/progress"
	bobWrite := `{"document":"shared","percentage":0.32,"progress":"Bob's position","device":"Bob's reader","device_id":"same-reader"}`
	r := koSyncHTTP(t, f, "PUT", path, bobWrite, bob, cookies)
	require.Equal(t, 200, r.status, string(r.body))
	require.Empty(t, r.header.Values("Set-Cookie"), "reader headers must not replace the browser session")
	bobHead := koSyncHTTP(t, f, "GET", path+"/shared", "", bob, cookies)
	require.Equal(t, 200, bobHead.status, string(bobHead.body))
	require.Equal(t, "Bob's position", decodeWeb[map[string]any](t, bobHead)["progress"])
	assertKOSyncGolden(t, koSyncHTTP(t, f, "GET", path+"/shared", "", nil, cookies), 200, `{}`)

	aliceWrite := `{"document":"shared","percentage":0.2,"progress":"Alice's position","device":"Alice's reader","device_id":"same-reader"}`
	for _, headers := range []map[string]string{{"x-auth-user": "bob", "x-auth-key": "wrong"}, {"x-auth-user": "bob"}, {"x-auth-user": "", "x-auth-key": ""}} {
		assertKOSyncGolden(t, koSyncHTTP(t, f, "PUT", path, aliceWrite, headers, cookies), 401, `{"code":2001,"message":"Unauthorized"}`)
	}
	assertKOSyncGolden(t, koSyncHTTP(t, f, "GET", path+"/shared", "", nil, cookies), 200, `{}`)
	require.Equal(t, 200, koSyncHTTP(t, f, "PUT", path, aliceWrite, nil, cookies).status)
	r = koSyncHTTP(t, f, "GET", path+"/shared", "", nil, cookies)
	require.Equal(t, 200, r.status, string(r.body))
	require.Equal(t, "Alice's position", decodeWeb[map[string]any](t, r)["progress"])
	assertKOSyncGolden(t, koSyncHTTP(t, f, "GET", path+"/shared", "", bob, cookies), 200, string(bobHead.body))

	const activity = `{"device_id":"same-reader","device":"Bob's reader","activity":[{"document":"shared","start_time":1767225600,"duration":30,"page":1,"pages":10}]}`
	require.Equal(t, 200, koSyncHTTP(t, f, "POST", "/api/ko/activity", activity, bob, cookies).status)
	const check = `{"device_id":"same-reader","device":"Reader"}`
	assertKOSyncGolden(t, koSyncHTTP(t, f, "POST", "/api/ko/syncs/activity", check, bob, cookies), 200, `{"last_sync":1767225600}`)
	assertKOSyncGolden(t, koSyncHTTP(t, f, "POST", "/api/ko/syncs/activity", check, nil, cookies), 200, `{"last_sync":0}`)
}

func TestKOSyncErrorsSafeInternalAndOverload(t *testing.T) {
	f := newWebFixture(t)
	f.register("alice")
	f.exec(`CREATE TRIGGER private_failure BEFORE INSERT ON document_progress BEGIN SELECT RAISE(ABORT,'SELECT private path /tmp/secret'); END`)
	r := koSyncHTTP(t, f, "PUT", "/api/ko/syncs/progress", `{"document":"newdoc","percentage":0.32,"progress":"56","device":"my kpw","device_id":"new-reader"}`, koHeaders(), nil)
	assertKOSyncGolden(t, r, 502, `{"code":2000,"message":"Unknown server error."}`)
	require.Empty(t, r.header.Get("Retry-After"))
	for _, table := range []string{"reading_heads", "document_progress", "devices", "documents"} {
		require.Zero(t, f.count(table), table)
	}
	f.exec(`CREATE TRIGGER private_signup_failure BEFORE INSERT ON users BEGIN SELECT RAISE(ABORT,'SELECT private signup /tmp/secret'); END`)
	assertKOSyncGolden(t, koSyncHTTP(t, f, "POST", "/api/ko/users/create", `{"username":"failed-signup","password":"key"}`, nil, nil), 502, `{"code":2000,"message":"Unknown server error."}`)
	for _, endpoint := range []struct{ method, path, body string }{
		{"GET", "/api/ko/users/auth", ""},
		{"POST", "/api/ko/users/create", `{"username":"overloaded","password":"key"}`},
	} {
		f.api.attempts = credentialLimiter{}
		for range 10 {
			require.True(t, f.api.attempts.allow("127.0.0.1"))
		}
		r = koSyncHTTP(t, f, endpoint.method, endpoint.path, endpoint.body, koHeaders(), nil)
		assertKOSyncGolden(t, r, 429, `{"code":2000,"message":"Too Many Requests"}`)
		require.Equal(t, "60", r.header.Get("Retry-After"))

		f.api.attempts = credentialLimiter{}
		for range cap(f.api.identitySlots) {
			f.api.identitySlots <- struct{}{}
		}
		r = koSyncHTTP(t, f, endpoint.method, endpoint.path, endpoint.body, koHeaders(), nil)
		for range cap(f.api.identitySlots) {
			<-f.api.identitySlots
		}
		assertKOSyncGolden(t, r, 503, `{"code":2000,"message":"Service Unavailable"}`)
		require.Equal(t, "60", r.header.Get("Retry-After"))
	}
	assertKOSyncGolden(t, koSyncHTTP(t, f, "GET", "/api/ko/users/auth", "", koHeaders(), nil), 200, `{"authorized":"OK"}`)
	require.Equal(t, 1, f.count("users"))
}
