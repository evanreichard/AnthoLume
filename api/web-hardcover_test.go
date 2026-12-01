package api

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"reichard.io/antholume/hardcover"
)

const hardcoverPath = "/api/v1/me/hardcover"
const unlinkedHardcover = `{"enabled":true,"username":null,"reconnect_required":false}`

type mockHardcover struct {
	mu           sync.Mutex
	links        map[hardcover.Account]string
	verifier     string
	exchanges    int
	revokeStored func(context.Context, string, []byte)
}

func hardcoverFixture(t *testing.T, m *mockHardcover) *webFixture {
	f := newWebFixture(t)
	m.links = make(map[hardcover.Account]string)
	f.api.hardcoverAccounts.client = m
	f.register("alice")
	return f
}

func (m *mockHardcover) AuthorizeURL(state, verifier string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.verifier = verifier
	return "https://hardcover.app/oauth2/authorize?state=" + state
}

func (m *mockHardcover) Connect(_ context.Context, account hardcover.Account, code, verifier string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.exchanges++
	if len(verifier) < 43 || verifier != m.verifier || code != "proof" {
		return errors.New("wrong code or verifier")
	}
	m.links[account] = "hardcover-reader"
	return nil
}

func (m *mockHardcover) Status(account hardcover.Account) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if username := m.links[account]; username != "" {
		return username, nil
	}
	return "", hardcover.ErrNotConnected
}

func (m *mockHardcover) Shelf(_ context.Context, account hardcover.Account, _ int) (hardcover.Shelf, error) {
	if _, err := m.Status(account); err != nil {
		return hardcover.Shelf{}, err
	}
	return hardcover.Shelf{Books: []hardcover.Book{
		{ID: "41", Title: "Book", Author: "Author"},
		{ID: "42", Title: "Book", Author: "Author"},
		{ID: "43", Title: "Deleted", Author: "Author"},
	}, NextOffset: new(25)}, nil
}

func (m *mockHardcover) Disconnect(_ context.Context, account hardcover.Account) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.links, account)
	return nil
}

func (m *mockHardcover) RevokeStored(ctx context.Context, accountID string, encrypted []byte) {
	if m.revokeStored != nil {
		m.revokeStored(ctx, accountID, encrypted)
	}
}

func hardcoverBrowser(f *webFixture) *webFixture {
	f.t.Helper()
	jar, err := cookiejar.New(nil)
	require.NoError(f.t, err)
	browser := *f
	browser.client = &http.Client{Jar: jar, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &browser
}

func beginHardcover(f *webFixture) url.Values {
	f.t.Helper()
	r := f.call("POST", hardcoverPath+"/connect", nil, nil)
	require.Equal(f.t, 200, r.status, string(r.body))
	location, err := url.Parse(decodeWeb[HardcoverConnect](f.t, r).AuthorizationUrl)
	require.NoError(f.t, err)
	return url.Values{"state": {location.Query().Get("state")}, "code": {"proof"}, "iss": {hardcoverIssuer}}
}

func finishHardcover(f *webFixture, values url.Values, origin string) webResponse {
	f.t.Helper()
	return f.call("POST", hardcoverCallbackPath, values.Encode(), map[string]string{"Origin": origin, "Content-Type": "application/x-www-form-urlencoded"})
}

func requireHardcoverJSON(f *webFixture, method, path, expected string) {
	f.t.Helper()
	r := f.call(method, hardcoverPath+path, nil, nil)
	require.Equal(f.t, 200, r.status, string(r.body))
	require.JSONEq(f.t, expected, string(r.body))
}

func TestHardcoverEncryptionKeyConfiguration(t *testing.T) {
	f := newWebFixture(t)
	cfg := f.api.cfg
	cfg.HardcoverClientID, cfg.HardcoverClientSecret = "app-id", "app-secret"
	cfg.HardcoverTokenKey = "invalid key"
	err := f.api.configureHardcover()
	require.ErrorContains(t, err, "HARDCOVER_TOKEN_KEY")
	require.NotContains(t, err.Error(), cfg.HardcoverTokenKey)
	require.Nil(t, f.api.hardcoverAccounts.client)
	cfg.HardcoverTokenKey = base64.StdEncoding.EncodeToString(make([]byte, 32))
	require.NoError(t, f.api.configureHardcover())
	require.NotNil(t, f.api.hardcoverAccounts.client)
}

func TestHardcoverOAuthBindsCallbackToOriginAndSession(t *testing.T) {
	m := &mockHardcover{}
	f := hardcoverFixture(t, m)
	otherAccount, otherSession := hardcoverBrowser(f), hardcoverBrowser(f)
	otherAccount.register("bob")
	otherSession.bootstrap()
	login := otherSession.call("POST", "/api/v1/session/login", Credentials{Username: "alice", Password: " password "}, nil)
	require.Equal(t, 200, login.status)
	otherSession.setSession(decodeWeb[Session](t, login))

	origin := f.cfg.PublicOrigin
	v := beginHardcover(f)
	r := hardcoverBrowser(f).call("GET", hardcoverCallbackPath+"?"+v.Encode(), nil, nil)
	require.Equal(t, 200, r.status)
	require.Equal(t, "no-store", r.header.Get("Cache-Control"))
	require.Equal(t, "no-referrer", r.header.Get("Referrer-Policy"))
	require.NotContains(t, string(r.body), m.verifier)
	require.Zero(t, m.exchanges)
	require.Equal(t, 403, finishHardcover(otherAccount, v, origin).status)
	require.Equal(t, 403, finishHardcover(otherSession, v, origin).status)
	require.Equal(t, 403, finishHardcover(f, v, "https://wrong.invalid").status)
	v.Set("iss", "https://wrong.invalid")
	require.Equal(t, 400, finishHardcover(f, v, origin).status)
	v.Set("iss", hardcoverIssuer)
	require.Equal(t, 204, finishHardcover(f, v, origin).status)
	require.Equal(t, 403, finishHardcover(f, v, origin).status)
	require.Equal(t, 1, m.exchanges)

	requireHardcoverJSON(otherAccount, "GET", "", unlinkedHardcover)
	requireHardcoverJSON(f, "GET", "/shelf", `{"books":[
		{"id":"41","title":"Book","author":"Author","library_document_ids":[]},
		{"id":"42","title":"Book","author":"Author","library_document_ids":[]},
		{"id":"43","title":"Deleted","author":"Author","library_document_ids":[]}
	],"next_offset":25}`)
	f.exec(`INSERT INTO documents(id,title,deleted) VALUES
		('z-match','Book',0), ('a-match','Book',0), ('wrong-provider','Book',0),
		('wrong-id','Book',0), ('deleted-match','Deleted',1)`)
	f.exec(`INSERT INTO document_identifiers(document_id,namespace,value) VALUES
		('z-match','hardcover_book','41'), ('a-match','hardcover_book','41'),
		('wrong-provider','openlibrary_work','42'), ('wrong-id','hardcover_book','041'),
		('deleted-match','hardcover_book','41'), ('deleted-match','hardcover_book','43')`)
	requireHardcoverJSON(f, "GET", "/shelf", `{"books":[
		{"id":"41","title":"Book","author":"Author","library_document_ids":["a-match","z-match"]},
		{"id":"42","title":"Book","author":"Author","library_document_ids":[]},
		{"id":"43","title":"Deleted","author":"Author","library_document_ids":[]}
	],"next_offset":25}`)
	pending := beginHardcover(f)
	require.Equal(t, 204, f.call("DELETE", hardcoverPath, nil, nil).status)
	require.Equal(t, 403, finishHardcover(f, pending, origin).status)
	assertProblem(t, f.call("GET", hardcoverPath+"/shelf", nil, nil), 409, "hardcover_not_connected")
}
