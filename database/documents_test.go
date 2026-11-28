package database

import (
	"testing"

	"github.com/stretchr/testify/require"
	"reichard.io/antholume/config"
)

func TestMissingDocumentInventory(t *testing.T) {
	db := NewMgr(&config.Config{DBType: "memory"})
	t.Cleanup(func() { require.NoError(t, db.DB.Close()) })
	ctx := t.Context()
	book, err := db.Queries.UpsertDocument(ctx, UpsertDocumentParams{
		ID: "book", Title: new("Title"), Filepath: new("./book.epub"),
	})
	require.NoError(t, err)
	require.Equal(t, "book", book.ID)

	missing, err := db.Queries.GetMissingDocuments(ctx, `["other"]`)
	require.NoError(t, err)
	require.Len(t, missing, 1)
	require.Equal(t, book.ID, missing[0].ID)
	missing, err = db.Queries.GetMissingDocuments(ctx, `["book"]`)
	require.NoError(t, err)
	require.Empty(t, missing)

	_, err = db.Queries.DeleteDocument(ctx, book.ID)
	require.NoError(t, err)
	stored, err := db.Queries.GetDocument(ctx, book.ID)
	require.NoError(t, err)
	require.True(t, stored.Deleted)
	missing, err = db.Queries.GetMissingDocuments(ctx, `[]`)
	require.NoError(t, err)
	require.Empty(t, missing)
}
