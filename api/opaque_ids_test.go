package api

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpaqueDocumentIDsSurvivePathEscaping(t *testing.T) {
	f := newWebFixture(t)
	f.readingSetup()
	const id = "opaque/with space+and%2Fliteral"
	f.exec("INSERT INTO documents(id,title) VALUES(?,?)", id, "Opaque title")
	encoded := url.PathEscape(id)
	r := f.call("GET", "/api/v1/documents/"+encoded, nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	require.Equal(t, id, decodeWeb[Document](t, r).Id)
	event := progressPayload("0", .3)
	event["document_id"] = id
	require.Equal(t, 200, f.call("POST", "/api/v1/me/reading-progress", event, nil).status)
	r = f.call("GET", "/api/v1/me/reading-state/"+encoded, nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	state := decodeWeb[ReadingState](t, r)
	require.Equal(t, id, state.DocumentId)
	require.Equal(t, .3, *state.Fraction)
}
