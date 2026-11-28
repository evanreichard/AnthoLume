package api

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestKOSyncOptionalDeviceAcrossClients(t *testing.T) {
	f := newWebFixture(t)
	f.readingSetup()
	const writePath = "/api/ko/syncs/progress"
	const readPath = writePath + "/book_a"
	headers := koHeaders()
	// The reader can write a blank position without identifying a device.
	blank := `{"document":"book_a","percentage":0,"progress":"","device":"","metadata":{"ignored":true}}`
	r := koSyncHTTP(t, f, "PUT", writePath, blank, headers, nil)
	require.Equal(t, 200, r.status, string(r.body))
	timestamp := decodeKOTimestamp(t, r)
	assertKOSyncGolden(t, koSyncHTTP(t, f, "GET", readPath, "", headers, nil), 200, fmt.Sprintf(`{"document":"book_a","percentage":0,"progress":"","device":"","timestamp":%d}`, timestamp))
	head := f.state()
	require.Equal(t, "1", head.Revision)
	require.Equal(t, "", *head.Position)
	require.Nil(t, head.DeviceId)
	r = f.call("GET", "/api/v1/me/devices", nil, nil)
	require.Equal(t, 200, r.status, string(r.body))
	devices := decodeWeb[[]ManagedDevice](t, r)
	require.Len(t, devices, 1)
	require.Equal(t, "web-device", devices[0].Id)

	identified := `{"document":"book_a","percentage":0.32,"progress":"56","device":"my kpw","device_id":"reader"}`
	require.Equal(t, 200, koSyncHTTP(t, f, "PUT", writePath, identified, headers, nil).status)
	r = koSyncHTTP(t, f, "PUT", writePath, blank, headers, nil)
	require.Equal(t, 200, r.status, string(r.body))
	// Omitting the ID on a subsequent write retains the previously supplied wire ID.
	assertKOSyncGolden(t, koSyncHTTP(t, f, "GET", readPath, "", headers, nil), 200, fmt.Sprintf(`{"document":"book_a","percentage":0,"progress":"","device":"","device_id":"reader","timestamp":%d}`, decodeKOTimestamp(t, r)))
	f.exec("UPDATE documents SET deleted=1 WHERE id='book_a'")
	assertKOSyncGolden(t, koSyncHTTP(t, f, "GET", readPath, "", headers, nil), 200, `{}`)
}
