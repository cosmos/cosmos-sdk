package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/server/config"
)

const validAppConfig = `minimum-gas-prices = "0.025stake"
`

// TestValidateConfigFile keeps the cases short: each one is a config file in,
// an error out (or not), and a chance for the validator to behave differently
// than the defaults suggest.
func TestValidateConfigFile(t *testing.T) {
	tests := map[string]struct {
		content string
		wantErr string
	}{
		"valid config": {
			content: validAppConfig,
		},
		"defaults are applied to missing settings": {
			content: "minimum-gas-prices = \"0.1stake\"\n",
		},
		"application specific settings are ignored": {
			content: validAppConfig + "[custom]\ncustom-field = \"anything\"\n",
		},
		"negative block-stm-workers": {
			content: validAppConfig + "block-stm-workers = -1\n",
			wantErr: "invalid block-stm-workers -1: must be >= 0",
		},
		"empty minimum-gas-prices": {
			content: "minimum-gas-prices = \"\"\n",
			wantErr: "set min gas price in app.toml or flag or env variable",
		},
		"malformed TOML": {
			content: "minimum-gas-prices = \"0.025stake\n",
			wantErr: "toml",
		},
		"type mismatch": {
			content: validAppConfig + "halt-height = \"abc\"\n",
			wantErr: "halt-height",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "app.toml")
			require.NoError(t, os.WriteFile(path, []byte(tc.content), 0o600))

			err := config.ValidateConfigFile(path)
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantErr)
			}

			// Validation is read-only. If it ever learns to write, these two
			// checks will snitch on it.
			contents, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, tc.content, string(contents))

			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Len(t, entries, 1)
		})
	}
}

func TestValidateConfigFileMissing(t *testing.T) {
	err := config.ValidateConfigFile(filepath.Join(t.TempDir(), "app.toml"))
	require.ErrorContains(t, err, "no such file or directory")
}
