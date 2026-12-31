package cmd_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"cosmossdk.io/simapp"
	"cosmossdk.io/simapp/simd/cmd"

	svrcmd "github.com/cosmos/cosmos-sdk/server/cmd"
)

// A minimal valid app.toml. Everything not mentioned here comes from the SDK
// defaults, which is exactly what the validate command is supposed to rely on.
const validAppConfig = "minimum-gas-prices = \"0.025stake\"\n"

// executeConfigValidate runs `simd config validate <args...>` and returns its
// standard output.
func executeConfigValidate(t *testing.T, args ...string) (string, error) {
	t.Helper()

	rootCmd := cmd.NewRootCmd()
	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&bytes.Buffer{})
	rootCmd.SetArgs(append([]string{"config", "validate"}, args...))

	err := svrcmd.Execute(rootCmd, "", simapp.DefaultNodeHome)
	return out.String(), err
}

func TestConfigValidate(t *testing.T) {
	type configCase struct {
		// content is written to the config file; empty means the file is absent.
		content string
		// explicit passes the file with --config instead of looking it up under --home.
		explicit bool
		// relative passes the --config path relative to the working directory.
		relative bool
		wantErr  string
	}

	tests := map[string]configCase{
		"valid file under the home directory": {
			content: validAppConfig,
		},
		"valid file passed with --config": {
			content:  validAppConfig,
			explicit: true,
		},
		"valid file passed as a relative path": {
			content:  validAppConfig,
			explicit: true,
			relative: true,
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
		"missing file": {
			// No content: a missing file is an error, not an invitation to create one.
			wantErr: "no such file or directory",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			home := filepath.Join(dir, "home")
			configPath := filepath.Join(home, "config", "app.toml")
			if tc.explicit {
				configPath = filepath.Join(dir, "candidate-app.toml")
			}

			if tc.content != "" {
				require.NoError(t, os.MkdirAll(filepath.Dir(configPath), 0o700))
				require.NoError(t, os.WriteFile(configPath, []byte(tc.content), 0o600))
			}

			args := []string{"app", "--home", home}
			untouchedHome := filepath.Join(dir, "never-created")
			if tc.explicit {
				path := configPath
				if tc.relative {
					t.Chdir(dir)
					path = filepath.Base(configPath)
				}
				// The explicit path wins, so --home must not even be looked at.
				args = []string{"app", "--config", path, "--home", untouchedHome}
			}

			out, err := executeConfigValidate(t, args...)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
				require.Contains(t, out, "is a valid SDK config")
			}

			// Nothing was harmed by the validation, whether it passed or failed:
			// an existing file is exactly as we left it, and the directories we
			// pointed the command at did not appear out of thin air.
			if tc.content != "" {
				contents, readErr := os.ReadFile(configPath)
				require.NoError(t, readErr)
				require.Equal(t, tc.content, string(contents))
			}

			if tc.explicit {
				_, statErr := os.Stat(untouchedHome)
				require.True(t, os.IsNotExist(statErr), "validation created the home directory")
			} else if tc.content != "" {
				entries, readDirErr := os.ReadDir(filepath.Join(home, "config"))
				require.NoError(t, readDirErr)
				require.Len(t, entries, 1)
			} else {
				_, statErr := os.Stat(home)
				require.True(t, os.IsNotExist(statErr), "validation created a home directory")
			}
		})
	}
}

func TestConfigValidateRejectsPathLikeAppName(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "app.toml")
	require.NoError(t, os.WriteFile(configPath, []byte(validAppConfig), 0o600))

	for name, args := range map[string][]string{
		"default path":    {"../../etc/passwd", "--home", t.TempDir()},
		"explicit config": {"../../etc/passwd", "--config", configPath},
		"empty name":      {"", "--home", t.TempDir()},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := executeConfigValidate(t, args...)
			require.ErrorContains(t, err, "invalid app name")
		})
	}
}

func TestConfigValidateIgnoresEnvironment(t *testing.T) {
	// The command validates the file as written, not as an environment
	// variable would make it look.
	t.Setenv("SIMD_MINIMUM_GAS_PRICES", "0.1stake")
	t.Setenv("MINIMUM_GAS_PRICES", "0.1stake")

	dir := t.TempDir()
	configPath := filepath.Join(dir, "app.toml")
	require.NoError(t, os.WriteFile(configPath, []byte("minimum-gas-prices = \"\"\n"), 0o600))

	_, err := executeConfigValidate(t, "app", "--config", configPath)
	require.ErrorContains(t, err, "set min gas price")
}

// simd builds a throwaway app while constructing its command tree, and that app
// uses the same default home as the binary itself. Validation must not leave
// anything in it, no matter how the home was chosen.
func TestConfigValidateDoesNotCreateDefaultHome(t *testing.T) {
	home := filepath.Join(t.TempDir(), "fresh-home")
	defaultHome := simapp.DefaultNodeHome
	simapp.DefaultNodeHome = home
	t.Cleanup(func() { simapp.DefaultNodeHome = defaultHome })

	dir := t.TempDir()
	configPath := filepath.Join(dir, "app.toml")
	require.NoError(t, os.WriteFile(configPath, []byte(validAppConfig), 0o600))

	_, err := executeConfigValidate(t, "app", "--config", configPath, "--home", home)
	require.NoError(t, err)

	_, statErr := os.Stat(home)
	require.True(t, os.IsNotExist(statErr), "validation created files in its default home")
}
