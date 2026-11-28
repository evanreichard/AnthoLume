package api

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWebDocumentManagement(t *testing.T) {
	f := newWebFixture(t)
	f.register("editor")
	f.exec(`INSERT INTO documents(id,title,author) VALUES('editable','Original','Author')`)
	const path = "/api/v1/documents/editable"
	edit := DocumentEdit{Title: new("Edited"), Author: new(""), Description: new("<b>Plain text</b>")}
	edit.CoverBase64 = new(base64.StdEncoding.EncodeToString([]byte("not an image")))
	assertProblem(t, f.call("PATCH", path, edit, nil), 400, "invalid_request")
	require.Equal(t, new("Original"), decodeWeb[Document](t, f.call("GET", path, nil, nil)).Title)

	var img bytes.Buffer
	require.NoError(t, png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 3, 3))))
	edit.CoverBase64 = new(base64.StdEncoding.EncodeToString(img.Bytes()))
	r := f.call("PATCH", path, edit, nil)
	require.Equal(t, 200, r.status, string(r.body))
	book := decodeWeb[Document](t, f.call("GET", path, nil, nil))
	require.Equal(t, edit.Title, book.Title)
	require.Equal(t, edit.Description, book.Description)
	require.Nil(t, book.Author)
	r = f.call("GET", path+"/cover", nil, nil)
	require.Equal(t, 200, r.status)
	require.Equal(t, img.Bytes(), r.body)

	assertProblem(t, f.call("DELETE", path, nil, map[string]string{"X-CSRF-Token": "bad"}), 403, "csrf_failed")
	require.Equal(t, 204, f.call("DELETE", path, nil, nil).status)
	assertProblem(t, f.call("GET", path, nil, nil), 404, "not_found")
	var deleted bool
	require.NoError(t, f.db.DB.QueryRow("SELECT deleted FROM documents WHERE id='editable'").Scan(&deleted))
	require.True(t, deleted)
}
