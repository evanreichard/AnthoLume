package api

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"reichard.io/antholume/config"
	"reichard.io/antholume/metadata"
)

const matcherCoverURL = "https://assets.hardcover.app/edition/77/cover"

func TestStageMatcherCoverRejectsUnsafeArtworkWithoutWriting(t *testing.T) {
	var jpegCover bytes.Buffer
	require.NoError(t, jpeg.Encode(&jpegCover, image.NewRGBA(image.Rect(0, 0, 8, 12)), nil))
	truncated := jpegCover.Bytes()[:jpegCover.Len()-2]
	_, _, err := image.DecodeConfig(bytes.NewReader(truncated))
	require.NoError(t, err, "fixture must pass header validation")
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{"SVG", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)},
		{"truncated JPEG", truncated},
		{"oversized response", make([]byte, 2<<20+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := t.TempDir()
			covers := filepath.Join(data, "covers")
			require.NoError(t, os.Mkdir(covers, 0700))
			catalog := matcherMetadataCatalog{cover: func(context.Context) ([]byte, error) { return tc.body, nil }}
			api := &API{cfg: &config.Config{DataPath: data}, metadataCatalogs: map[MetadataProvider]catalogProvider{Hardcover: catalog}}
			staged, err := api.stageMatcherCover(t.Context(), Hardcover, metadata.LookupMatch{CoverID: new(int64(123)), CoverURL: matcherCoverURL})
			require.NoError(t, err)
			require.Empty(t, staged)
			files, err := os.ReadDir(covers)
			require.NoError(t, err)
			require.Empty(t, files)
		})
	}
}
