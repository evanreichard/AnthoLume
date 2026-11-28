package api

import (
	"bytes"
	"mime/multipart"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	catalogBook    = "../_test_files/alice.epub"
	catalogBookID  = "386d1cb51fe4a72e5c9fdad5e059bad9"
	catalogBookMD5 = "0f36c66155de34b281c4791654d0b1ce"
)

func (f *webFixture) koUpload(id string, book []byte) webResponse {
	f.t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "test")
	require.NoError(f.t, err)
	_, err = part.Write(book)
	require.NoError(f.t, err)
	require.NoError(f.t, form.Close())
	headers := koHeaders()
	headers["Content-Type"] = form.FormDataContentType()
	return f.call("PUT", "/api/ko/documents/"+id+"/file", body.String(), headers)
}

func TestCatalogIngestPreservesEditedMetadataAndReadingPosition(t *testing.T) {
	book, err := os.ReadFile(catalogBook)
	require.NoError(t, err)
	for _, mode := range []string{"web upload", "KO upload", "reference import"} {
		t.Run(mode, func(t *testing.T) {
			f := newWebFixture(t)
			f.register("alice")
			require.Equal(t, 200, f.koWrite(catalogBookID, "ko-device", .4, "original position").status)
			f.exec(`UPDATE documents SET title='Edited title',description='' WHERE id=?`, catalogBookID)

			root, managedFiles := libraryRoot, 1
			switch mode {
			case "web upload":
				r := f.call("POST", "/api/v1/documents", string(book), map[string]string{"Content-Type": "application/epub+zip"})
				require.Equal(t, 200, r.status, string(r.body))
				require.Equal(t, catalogBookID, decodeWeb[Document](t, r).Id)
			case "KO upload":
				r := f.koUpload(catalogBookID, book)
				require.Equal(t, 200, r.status, string(r.body))
			case "reference import":
				root, managedFiles = "source", 0
				source := t.TempDir()
				require.NoError(t, os.WriteFile(filepath.Join(source, "alice.epub"), book, 0600))
				r := f.call("PUT", "/api/v1/admin/storage-roots", AdminStorageRootInput{Id: root, Label: "Source", Path: source}, nil)
				require.Equal(t, 204, r.status, string(r.body))
				results, err := f.api.importBooks(t.Context(), root, true, false, nil)
				require.NoError(t, err)
				require.Equal(t, []AdminImportResult{{File: "alice.epub", Status: "imported"}}, results)
			}

			r := f.call("GET", "/api/v1/documents/"+catalogBookID+"/file", nil, nil)
			require.Equal(t, 200, r.status)
			require.Equal(t, book, r.body)
			var title, description, author, hash, storage, position string
			require.NoError(t, f.db.DB.QueryRow(`SELECT title,description,author,md5,storage_root_id FROM documents WHERE id=?`, catalogBookID).Scan(&title, &description, &author, &hash, &storage))
			require.Equal(t, "Edited title", title)
			require.Empty(t, description)
			require.Equal(t, "Lewis Carroll", author)
			require.Equal(t, catalogBookMD5, hash)
			require.Equal(t, root, storage)
			require.NoError(t, f.db.DB.QueryRow(`SELECT position FROM reading_heads WHERE document_id=? AND user_id='alice'`, catalogBookID).Scan(&position))
			require.Equal(t, "original position", position)
			files, err := os.ReadDir(filepath.Join(f.cfg.DataPath, "documents"))
			require.NoError(t, err)
			require.Len(t, files, managedFiles)
		})
	}
}

func TestUploadKeepsExistingFileAndTombstone(t *testing.T) {
	f := newWebFixture(t)
	f.register("alice")
	book, err := os.ReadFile(catalogBook)
	require.NoError(t, err)
	library := filepath.Join(f.cfg.DataPath, "documents")
	original := filepath.Join(library, "original.epub")
	require.NoError(t, os.WriteFile(original, []byte("original"), 0600))
	f.exec(`INSERT INTO documents(id,md5,filepath,storage_root_id) VALUES(?,'old-hash','original.epub','library')`, catalogBookID)
	upload := func() webResponse {
		return f.call("POST", "/api/v1/documents", string(book), map[string]string{"Content-Type": "application/epub+zip"})
	}
	require.Equal(t, 200, upload().status)
	f.exec(`UPDATE documents SET deleted=1 WHERE id=?`, catalogBookID)
	assertProblem(t, upload(), 409, "conflict")
	require.Equal(t, 400, f.koUpload(catalogBookID, book).status)

	var hash, path string
	var deleted bool
	require.NoError(t, f.db.DB.QueryRow(`SELECT md5,filepath,deleted FROM documents WHERE id=?`, catalogBookID).Scan(&hash, &path, &deleted))
	require.Equal(t, "old-hash", hash)
	require.Equal(t, "original.epub", path)
	require.True(t, deleted)
	contents, err := os.ReadFile(original)
	require.NoError(t, err)
	require.Equal(t, "original", string(contents))
	files, err := os.ReadDir(library)
	require.NoError(t, err)
	require.Len(t, files, 1)
}
