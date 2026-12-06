package shelfmark

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

const sourcesJSON = `[{"name":"prowlarr","display_name":"Prowlarr","enabled":true,"supported_content_types":["ebook"]}]`
const multipleSourcesJSON = `[
	{"name":"first","display_name":"First","enabled":true,"supported_content_types":["ebook","audiobook"]},
	{"name":"second","display_name":"Second","enabled":true,"supported_content_types":["ebook"]},
	{"name":"disabled","display_name":"Disabled","enabled":false,"supported_content_types":["ebook"]},
	{"name":"audio","display_name":"Audio","enabled":true,"supported_content_types":["audiobook"]}
]`

func TestSourcesDiscoversOnlyEnabledEbooksAndValidatesMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		valid          bool
	}{
		{"capabilities", multipleSourcesJSON, true},
		{"invalid segment", `[{"name":"bad/name","display_name":"Bad"}]`, false},
		{"empty display", `[{"name":"first","display_name":"  "}]`, false},
		{"duplicate", `[{"name":"first","display_name":"One"},{"name":"first","display_name":"Two"}]`, false},
		{"null", `null`, false},
		{"wrong shape", `{"sources":[]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/shelf/api/release-sources" || r.Header.Get("X-Api-Key") != testKey {
					t.Error("incorrect discovery request")
				}
				fmt.Fprint(w, tc.response)
			}, "/shelf")
			rows, err := c.Sources(t.Context())
			if tc.valid {
				require.NoError(t, err)
				require.Equal(t, []Source{{Name: "first", DisplayName: "First"}, {Name: "second", DisplayName: "Second"}}, rows)
			} else {
				require.Error(t, err)
				require.Empty(t, rows)
			}
		})
	}
}
