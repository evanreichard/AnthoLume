package api

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	log "github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
	"reichard.io/antholume/config"
	"reichard.io/antholume/metadata"
)

const adminMetadataPath = "/api/v1/admin/metadata-provider"

func TestWebMetadataProviderSelectionAndTokenRemoval(t *testing.T) {
	const token = "synthetic-CATALOG-secret-not-for-storage"
	var logs bytes.Buffer
	logger := log.StandardLogger()
	oldOutput, oldHooks := logger.Out, logger.ReplaceHooks(make(log.LevelHooks))
	oldFormatter, oldLevel, oldCaller := logger.Formatter, logger.Level, logger.ReportCaller
	logger.SetOutput(&logs)
	t.Cleanup(func() {
		logger.SetOutput(oldOutput)
		logger.ReplaceHooks(oldHooks)
		logger.SetFormatter(oldFormatter)
		logger.SetLevel(oldLevel)
		logger.SetReportCaller(oldCaller)
	})
	f := newWebFixture(t)
	f.register("admin")
	choice := MetadataProviderChoice{Provider: Hardcover}
	assertProblem(t, f.call("PUT", adminMetadataPath, choice, nil), 409, "hardcover_catalog_unconfigured")
	t.Setenv("CONFIG_PATH", f.cfg.ConfigPath)
	t.Setenv("DATA_PATH", f.cfg.DataPath)
	t.Setenv("COOKIE_AUTH_KEY", f.cfg.CookieAuthKey)
	t.Setenv("REGISTRATION_ENABLED", "true")
	t.Setenv("HARDCOVER_CLIENT_ID", "")
	t.Setenv("HARDCOVER_CLIENT_SECRET", "")
	restart := func(catalogToken string) {
		f.server.Close()
		require.NoError(t, f.api.Stop())
		t.Setenv("HARDCOVER_CATALOG_TOKEN", catalogToken)
		var err error
		f.cfg, err = config.Load()
		require.NoError(t, err)
		f.start()
	}
	restart(token)
	f.exec("UPDATE users SET admin=0 WHERE id='admin'")
	assertProblem(t, f.call("PUT", adminMetadataPath, choice, nil), 403, "forbidden")
	f.exec("UPDATE users SET admin=1 WHERE id='admin'")
	assertProblem(t, f.call("PUT", adminMetadataPath, `{"provider":"hardcover","token":"not allowed"}`, nil), 400, "invalid_request")
	saved := f.call("PUT", adminMetadataPath, choice, nil)
	require.Equal(t, 200, saved.status, string(saved.body))
	require.JSONEq(t, `{"selected":"hardcover","effective":"hardcover","hardcover_available":true}`, string(saved.body))
	snapshot := filepath.Join(t.TempDir(), "catalog.db")
	require.NoError(t, f.db.BackupSnapshot(t.Context(), snapshot))
	raw, err := os.ReadFile(snapshot)
	require.NoError(t, err)
	require.NotContains(t, string(raw), token)
	f.exec(`INSERT INTO documents(id,title) VALUES ('book','My Title')`)
	f.exec(`INSERT INTO document_identifiers VALUES ('book','hardcover_book','42')`)

	restart("")
	r := f.call("GET", metadataProvidersPath, nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	require.JSONEq(t, `{"selected":"hardcover","effective":"openlibrary","hardcover_available":false}`, string(r.body))
	book := decodeWeb[Document](t, f.call("GET", linkedBookPath, nil, nil))
	require.Equal(t, new([]DocumentMatch{{Provider: Hardcover, WorkId: "42"}}), book.Matches)
	assertProblem(t, f.call("GET", linkedPreviewPath, nil, nil), 503, "metadata_unavailable")
	require.Equal(t, 204, f.call("DELETE", linkedPreviewPath, nil, nil).status)
	f.server.Close()
	require.NoError(t, f.api.Stop())
	require.NotContains(t, logs.String(), token)
}

type identifyCatalogFixture struct{ matcherEngineCatalog }

func (identifyCatalogFixture) Cover(_ context.Context, id int64) ([]byte, error) {
	if id == 123 {
		return []byte("fixture cover"), nil
	}
	return nil, metadata.ErrLookupCoverMissing
}

func (identifyCatalogFixture) Lookup(_ context.Context, q string) ([]metadata.LookupMatch, error) {
	if q == "Hardcover Author" {
		return []metadata.LookupMatch{{ID: "42", Title: "Found Title", Author: "Hardcover Author"}}, nil
	}
	return nil, errors.New("synthetic-private-provider-error")
}

func (identifyCatalogFixture) Resolve(_ context.Context, work, edition, isbn string) (metadata.LookupMatch, error) {
	if (work != "42" && work != "43") || (edition != "" || isbn != "") && (edition != "99" || isbn != "9780765391193") {
		return metadata.LookupMatch{}, metadata.ErrInvalidLookupMatch
	}
	m := metadata.LookupMatch{ID: work, Title: "Verified Title", Author: "Verified Author"}
	if edition != "" {
		m.EditionID, m.ISBN13 = &edition, &isbn
	}
	return m, nil
}

func TestWebDocumentIdentifyPreviewsAndSavesVerifiedMatch(t *testing.T) {
	f := newWebFixture(t)
	f.api.metadataCatalogs[Hardcover] = identifyCatalogFixture{}
	const preview = "/api/v1/metadata/match?provider=hardcover&work_id=42&edition_id=99&isbn=9780765391193"
	const confirm = `{"match":{"provider":"hardcover","work_id":"42","edition_id":"99","isbn":"9780765391193"}}`
	assertProblem(t, f.call("GET", preview, nil, nil), 401, "unauthenticated")
	registerMatcherReader(t, f)
	f.exec(`INSERT INTO documents(id,title,author,isbn13) VALUES('book','Original Title','Original Author','9780804429573')`)
	f.exec(`INSERT INTO document_identifiers VALUES ('book','openlibrary_work','OL20W'), ('book','openlibrary','OL3W')`)
	assertProblem(t, f.call("PATCH", linkedBookPath, confirm, nil), 409, "metadata_provider_changed")
	f.exec(`INSERT INTO settings(name,value) VALUES ('metadata_provider','hardcover') ON CONFLICT(name) DO UPDATE SET value=excluded.value`)

	r := f.call("GET", "/api/v1/metadata/search?q=Hardcover+Author", nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	matches := decodeWeb[[]MetadataMatch](t, r)
	require.Len(t, matches, 1)
	require.Equal(t, Hardcover, matches[0].Provider)
	require.Equal(t, "42", matches[0].Id)
	failure := f.call("GET", "/api/v1/metadata/search?q=fail", nil, nil)
	assertProblem(t, failure, 503, "metadata_unavailable")
	require.NotContains(t, string(failure.body), "synthetic-private-provider-error")
	r = f.call("GET", preview, nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	match := decodeWeb[MetadataMatch](t, r)
	require.Equal(t, "42", match.Id)
	require.Equal(t, new("99"), match.EditionId)
	require.Equal(t, new("9780765391193"), match.Isbn13)
	assertProblem(t, f.call("PATCH", linkedBookPath, `{"match":{"provider":"hardcover","work_id":"99"},"title":"Do not save"}`, nil), 400, "invalid_request")
	require.Equal(t, 2, f.count("document_identifiers"))
	require.Equal(t, new("Original Title"), decodeWeb[Document](t, f.call("GET", linkedBookPath, nil, nil)).Title)

	r = f.call("PATCH", linkedBookPath, confirm, nil)
	require.Equal(t, 200, r.status, string(r.body))
	saved := decodeWeb[Document](t, f.call("GET", linkedBookPath, nil, nil))
	require.Equal(t, new("Original Title"), saved.Title)
	require.Equal(t, new("Original Author"), saved.Author)
	require.Equal(t, new("9780804429573"), saved.Isbn13)
	require.NotNil(t, saved.Matches)
	require.ElementsMatch(t, []DocumentMatch{{Provider: Hardcover, WorkId: "42"}, {Provider: Openlibrary, WorkId: "OL20W"}}, *saved.Matches)

	f.exec(`CREATE TRIGGER reject_link BEFORE INSERT ON document_identifiers WHEN NEW.value='43' BEGIN SELECT RAISE(ABORT, 'test'); END`)
	r = f.call("PATCH", linkedBookPath, `{"match":{"provider":"hardcover","work_id":"43"},"title":"Do not save"}`, nil)
	require.Equal(t, 500, r.status, string(r.body))
	require.Equal(t, saved, decodeWeb[Document](t, f.call("GET", linkedBookPath, nil, nil)))
}
