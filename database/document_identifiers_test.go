package database

import (
	"testing"

	"github.com/stretchr/testify/require"
	"reichard.io/antholume/config"
)

func TestDocumentIdentifierMigration(t *testing.T) {
	dir := t.TempDir()
	db := openPreReactDatabase(t, &config.Config{DBType: "sqlite", DBName: "document-identifiers", ConfigPath: dir, DataPath: dir})
	const gbid = " Volume_ID-1 "
	const olid = " /works/OL123W "
	_, err := db.DB.Exec(`INSERT INTO documents (id, gbid, olid, isbn13) VALUES
		('first', ?, ?, '9780140328721'), ('second', ?, ?, NULL), ('blank', '   ', '', NULL)`, gbid, olid, gbid, olid)
	require.NoError(t, err)
	require.NoError(t, db.Reload(t.Context()))

	rows, err := db.DB.Query(`SELECT document_id, namespace, value FROM document_identifiers ORDER BY document_id, namespace`)
	require.NoError(t, err)
	defer rows.Close()
	type identifier struct{ documentID, namespace, value string }
	var got []identifier
	for rows.Next() {
		var id identifier
		require.NoError(t, rows.Scan(&id.documentID, &id.namespace, &id.value))
		got = append(got, id)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, []identifier{
		{"first", "google_books_volume", gbid}, {"first", "openlibrary", olid},
		{"second", "google_books_volume", gbid}, {"second", "openlibrary", olid},
	}, got)
	book, err := db.Queries.GetDocument(t.Context(), "first")
	require.NoError(t, err)
	require.Equal(t, new("9780140328721"), book.Isbn13)
}
