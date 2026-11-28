package hardcover

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

const (
	fixtureID     = "fixture-client"
	fixtureSecret = "fixture-secret"
	callback      = "https://books.example.org/oauth/hardcover/callback"
	verifier      = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
)

var account = Account{ID: "account-a", Generation: "generation"}

type providerFixture struct {
	shortLived     bool
	omitRotation   bool
	onRefresh      func()
	revokeRedirect string
	refreshes      atomic.Int32
	lastRevoked    atomic.Value
}

func (f *providerFixture) start(t *testing.T) (*sql.DB, func() *Client) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		if r.URL.Path == "/v1/graphql" {
			var query struct {
				Query     string
				Variables map[string]int
			}
			if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&query)) {
				return
			}
			token := r.Header.Get("Authorization")
			assert.Contains(t, []string{"Bearer hc_at_alice", "Bearer hc_at_bob", "Bearer hc_at_renewed"}, token)
			if strings.Contains(query.Query, "me { id username }") {
				if token == "Bearer hc_at_bob" {
					fmt.Fprint(w, `{"data":{"me":[{"id":9,"username":"bob"}]}}`)
				} else {
					fmt.Fprint(w, `{"data":{"me":[{"id":7,"username":"alice"}]}}`)
				}
				return
			}
			wantToken := "Bearer hc_at_alice"
			if f.shortLived {
				wantToken = "Bearer hc_at_renewed"
			}
			assert.Equal(t, wantToken, token)
			assert.Contains(t, query.Query, "user_id: {_eq: $user}")
			assert.Contains(t, query.Query, "status_id: {_eq: 1}")
			assert.Equal(t, map[string]int{"user": 7, "offset": 0, "limit": 25}, query.Variables)
			fmt.Fprint(w, `{"data":{"user_books":[{"book":{"id":700,"title":"A book","contributions":[{"author":{"name":"One"}},{"author":{"name":"Two"}}]}}]}}`)
			return
		}
		id, secret, ok := r.BasicAuth()
		assert.True(t, ok && id == fixtureID && secret == fixtureSecret)
		assert.NoError(t, r.ParseForm())
		switch r.URL.Path {
		case "/oauth2/token":
			w.Header().Set("Content-Type", "application/json")
			pair, expires := r.PostForm.Get("code"), 3600
			if r.PostForm.Get("grant_type") == "refresh_token" {
				assert.Equal(t, "hc_rt_alice", r.PostForm.Get("refresh_token"))
				f.refreshes.Add(1)
				if f.onRefresh != nil {
					f.onRefresh()
				}
				if f.omitRotation {
					fmt.Fprint(w, `{"access_token":"hc_at_renewed","expires_in":3600}`)
					return
				}
				pair = "renewed"
			} else {
				assert.Equal(t, "authorization_code", r.PostForm.Get("grant_type"))
				assert.Equal(t, callback, r.PostForm.Get("redirect_uri"))
				assert.Equal(t, verifier, r.PostForm.Get("code_verifier"))
				if f.shortLived {
					expires = 1
				}
			}
			fmt.Fprintf(w, `{"access_token":"hc_at_%s","refresh_token":"hc_rt_%s","expires_in":%d,"token_type":"Bearer"}`, pair, pair, expires)
		case "/oauth2/revoke":
			token := r.PostForm.Get("token")
			hint := "refresh_token"
			if strings.HasPrefix(token, "hc_at_") {
				hint = "access_token"
			}
			assert.Equal(t, hint, r.PostForm.Get("token_type_hint"))
			f.lastRevoked.Store(token)
			if f.revokeRedirect != "" {
				http.Redirect(w, r, f.revokeRedirect, http.StatusTemporaryRedirect)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "links.db")+"?_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)")
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	_, err = db.Exec(`CREATE TABLE account_identities (account_id TEXT PRIMARY KEY);
		INSERT INTO account_identities VALUES ('account-a'), ('copied');
		CREATE TABLE reading_generation (singleton INTEGER PRIMARY KEY, generation TEXT);
		INSERT INTO reading_generation VALUES (1, 'generation');
		CREATE TABLE hardcover_links (account_id TEXT PRIMARY KEY REFERENCES account_identities(account_id) ON DELETE CASCADE, credential BLOB NOT NULL)`)
	require.NoError(t, err)
	return db, func() *Client {
		c, err := New(db, make([]byte, 32), fixtureID, fixtureSecret, callback)
		require.NoError(t, err)
		c.oauth.Endpoint.TokenURL, c.graphql, c.revoke = server.URL+"/oauth2/token", server.URL+"/v1/graphql", server.URL+"/oauth2/revoke"
		return c
	}
}

func TestHardcoverLinkProtectsCredentialsAndProviderIdentity(t *testing.T) {
	destination := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("revocation followed a redirect")
	}))
	defer destination.Close()
	f := &providerFixture{revokeRedirect: destination.URL}
	db, open := f.start(t)
	c, ctx := open(), t.Context()
	u, err := url.Parse(c.AuthorizeURL("state +/= value", verifier))
	require.NoError(t, err)
	require.Equal(t, "https://hardcover.app/oauth2/authorize", u.Scheme+"://"+u.Host+u.Path)
	require.Equal(t, url.Values{
		"client_id": {fixtureID}, "redirect_uri": {callback}, "response_type": {"code"},
		"code_challenge_method": {"S256"}, "code_challenge": {"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"},
		"state": {"state +/= value"}, "scope": {"read:me:content read:library"},
	}, u.Query())
	require.NoError(t, c.Connect(ctx, account, "alice", verifier))
	var credential []byte
	require.NoError(t, db.QueryRow(`SELECT credential FROM hardcover_links WHERE account_id='account-a'`).Scan(&credential))
	require.NotContains(t, string(credential), "hc_rt_alice")
	require.NotContains(t, string(credential), "hc_at_alice")
	_, err = db.Exec(`INSERT INTO hardcover_links VALUES ('copied', ?)`, credential)
	require.NoError(t, err)
	c = open()
	_, err = c.Status(Account{ID: "copied", Generation: account.Generation})
	require.ErrorIs(t, err, errStorage)
	_, err = c.Status(Account{ID: account.ID, Generation: "other-generation"})
	require.ErrorIs(t, err, ErrNotConnected)

	require.ErrorIs(t, c.Connect(ctx, account, "bob", verifier), ErrIdentity)
	require.Equal(t, "hc_rt_bob", f.lastRevoked.Load())
	shelf, err := c.Shelf(ctx, account, 0)
	require.NoError(t, err)
	require.Equal(t, []Book{{ID: "700", Title: "A book", Author: "One, Two"}}, shelf.Books)
	require.NoError(t, c.Disconnect(ctx, account))
	require.Equal(t, "hc_rt_alice", f.lastRevoked.Load())
	_, err = open().Status(account)
	require.ErrorIs(t, err, ErrNotConnected)
}

func TestHardcoverRefreshPersistsNewCredentialsAfterCallerCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := &providerFixture{shortLived: true, onRefresh: cancel}
	_, open := f.start(t)
	c := open()
	require.NoError(t, c.Connect(ctx, account, "alice", verifier))
	_, err := c.Shelf(ctx, account, 0)
	require.ErrorIs(t, err, context.Canceled)
	_, err = open().Shelf(t.Context(), account, 0)
	require.NoError(t, err)
	require.EqualValues(t, 1, f.refreshes.Load())
}

func TestHardcoverRefreshDoesNotReplayUnrotatedCredential(t *testing.T) {
	f := &providerFixture{shortLived: true, omitRotation: true}
	_, open := f.start(t)
	c := open()
	require.NoError(t, c.Connect(t.Context(), account, "alice", verifier))
	_, err := c.Shelf(t.Context(), account, 0)
	require.ErrorIs(t, err, ErrReconnect)
	c = open()
	name, err := c.Status(account)
	require.ErrorIs(t, err, ErrReconnect)
	require.Equal(t, "alice", name)
	_, err = c.Shelf(t.Context(), account, 0)
	require.ErrorIs(t, err, ErrReconnect)
	require.EqualValues(t, 1, f.refreshes.Load())
}

func TestHardcoverInFlightRefreshCannotUndoDisconnect(t *testing.T) {
	f := &providerFixture{shortLived: true}
	_, open := f.start(t)
	c := open()
	require.NoError(t, c.Connect(t.Context(), account, "alice", verifier))
	f.onRefresh = func() { assert.NoError(t, c.Disconnect(context.Background(), account)) }
	_, err := c.Shelf(t.Context(), account, 0)
	require.ErrorIs(t, err, ErrNotConnected)
	require.Equal(t, "hc_rt_renewed", f.lastRevoked.Load())
	_, err = open().Status(account)
	require.ErrorIs(t, err, ErrNotConnected)
}
