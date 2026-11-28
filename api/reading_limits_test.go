package api

import (
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadingRejectsUnknownResourcesAndOversizeBody(t *testing.T) {
	f := newWebFixture(t)
	f.readingSetup()
	const path = "/api/v1/me/reading-progress"
	event := progressPayload("0", .5)
	event["device_id"] = "not-registered"
	assertProblem(t, f.call("POST", path, event, nil), 403, "forbidden")
	event["device_id"], event["document_id"] = "web-device", "missing-book"
	assertProblem(t, f.call("POST", path, event, nil), 404, "not_found")

	request := f.newRequest("POST", path, nil, nil)
	request.Body = io.NopCloser(strings.NewReader(strings.Repeat(" ", 8193)))
	request.ContentLength = -1
	response, err := f.client.Do(request)
	require.NoError(t, err)
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	assertProblem(t, webResponse{response.StatusCode, response.Header, body}, 413, "invalid_request")
	require.Zero(t, f.count("reading_receipts"))
	require.Equal(t, "0", f.state().Revision)
	require.Equal(t, 1, f.count("devices"))
	require.Equal(t, 2, f.count("documents"))
}
