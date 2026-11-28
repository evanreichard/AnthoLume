package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNormalizePublicOrigin(t *testing.T) {
	for input, want := range map[string]string{
		"https://books.example:443":  "https://books.example",
		"https://books.example:8443": "https://books.example:8443",
		"http://[::1]:80":            "http://[::1]",
	} {
		cfg := &Config{PublicOrigin: input}
		require.NoError(t, cfg.NormalizePublicOrigin(), input)
		require.Equal(t, want, cfg.PublicOrigin)
	}
	for _, origin := range []string{"http://localhost.evil", "https://*.example", "https://user:secret@books.example", "https://books.example/path", "null"} {
		require.Error(t, (&Config{PublicOrigin: origin}).NormalizePublicOrigin(), origin)
	}
}
