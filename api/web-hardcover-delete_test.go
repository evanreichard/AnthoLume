package api

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

const deleteHardcoverReader = "/api/v1/admin/users/bob"

func TestAdminDeletionRevokesOnlyAfterCommittedHardcoverUnlink(t *testing.T) {
	m := &mockHardcover{}
	f := hardcoverFixture(t, m)
	reader := hardcoverBrowser(f)
	accountID := reader.register("bob").User.AccountId
	f.exec(`INSERT INTO hardcover_links(account_id,credential) VALUES (?,?), (?,?)`, accountID, []byte("encrypted credential"), f.bootstrap().User.AccountId, []byte("other credential"))
	type revocation struct {
		account string
		data    string
		links   int
		err     error
	}
	revoked := make(chan revocation, 1)
	m.revokeStored = func(ctx context.Context, accountID string, encrypted []byte) {
		var count int
		err := f.db.DB.QueryRowContext(ctx, `SELECT count(*) FROM hardcover_links`).Scan(&count)
		revoked <- revocation{accountID, string(encrypted), count, err}
	}
	pending := beginHardcover(reader)
	assertProblem(t, reader.call("DELETE", deleteHardcoverReader, nil, nil), 403, "forbidden")
	f.exec(`CREATE TRIGGER reject_delete BEFORE DELETE ON users WHEN OLD.id = 'bob' BEGIN SELECT RAISE(ABORT, 'test rejection'); END`)
	require.Equal(t, 500, f.call("DELETE", deleteHardcoverReader, nil, nil).status)
	require.Empty(t, revoked)
	require.Equal(t, 2, f.count("hardcover_links"))
	f.exec(`DROP TRIGGER reject_delete`)

	require.Equal(t, 204, f.call("DELETE", deleteHardcoverReader, nil, nil).status)
	select {
	case actual := <-revoked:
		require.Equal(t, revocation{accountID, "encrypted credential", 1, nil}, actual)
	default:
		t.Fatal("committed link was not sent for revocation")
	}
	require.Equal(t, 403, finishHardcover(reader, pending, f.cfg.PublicOrigin).status)
	replacement := reader.register("bob").User.AccountId
	require.NotEqual(t, accountID, replacement)
	requireHardcoverJSON(reader, "GET", "", unlinkedHardcover)
}
