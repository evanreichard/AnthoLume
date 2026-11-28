package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadRequiresAbsoluteConfigPath(t *testing.T) {
	t.Setenv("CONFIG_PATH", t.TempDir())
	cfg, err := Load()
	require.NoError(t, err)
	require.Equal(t, "sqlite", cfg.DBType)

	t.Setenv("CONFIG_PATH", "./data")
	_, err = Load()
	require.ErrorContains(t, err, "CONFIG_PATH must be an absolute path")
}
