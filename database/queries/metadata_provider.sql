-- name: GetMetadataProvider :one
SELECT CAST(COALESCE((SELECT value FROM settings WHERE name = 'metadata_provider'), 'openlibrary') AS TEXT) AS provider;

-- name: RemoveOtherDocumentIdentifiers :exec
DELETE FROM document_identifiers
WHERE document_id = ? AND namespace = ? AND value <> ?;

-- name: LinkDocumentIdentifier :exec
INSERT INTO document_identifiers (document_id, namespace, value)
VALUES (?, ?, ?) ON CONFLICT DO NOTHING;

-- name: ListDocumentIdentifiers :many
SELECT namespace, value FROM document_identifiers
WHERE document_id = ? ORDER BY namespace, value;

-- name: ListDocumentIdentifiersForPage :many
SELECT document_id, namespace, value
FROM document_identifiers
WHERE document_id IN (sqlc.slice('document_ids'))
ORDER BY document_id, namespace, value;

-- name: ListLibraryDocumentsForHardcoverBooks :many
SELECT i.value AS hardcover_book_id, d.id AS document_id
FROM document_identifiers AS i
JOIN documents AS d ON d.id = i.document_id
WHERE i.namespace = 'hardcover_book'
    AND i.value IN (sqlc.slice('book_ids'))
    AND d.deleted = 0
ORDER BY i.value, d.id;
