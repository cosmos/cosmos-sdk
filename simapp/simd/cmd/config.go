package cmd

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/cosmos/cosmos-sdk/client/flags"
	serverconfig "github.com/cosmos/cosmos-sdk/server/config"
)

const flagConfig = "config"

// configValidateCmd returns a command that checks the SDK-owned settings of an
// app.toml file without starting or initializing a node and without writing
// anything to disk.
func configValidateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "validate <app>",
		Short: "Validate an application config file without starting the node",
		Long: `Validate the SDK-owned settings of an application config file with the SDK
defaults applied and without starting or initializing the node.

The file is read only: it is not created, modified or deleted, and environment
variables and CLI flags do not change the result. Only the SDK part of the file
is checked, application-specific settings are ignored.`,
		Example: "  simd config validate app --config ./candidate-app.toml",
		Args:    cobra.ExactArgs(1),
		// The root persistent pre-run creates the config directory and writes
		// missing config files. Validation has no business doing either, so it
		// opts out.
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
		RunE: func(cmd *cobra.Command, args []string) error {
			configPath, err := configValidatePath(cmd, args[0])
			if err != nil {
				return err
			}

			if err := serverconfig.ValidateConfigFile(configPath); err != nil {
				return fmt.Errorf("invalid config %q: %w", configPath, err)
			}

			fmt.Fprintln(cmd.OutOrStdout(), configPath, "is a valid SDK config")
			return nil
		},
	}

	cmd.Flags().String(flagConfig, "", "path to the config file to validate")

	return cmd
}

// configValidatePath returns the config file to validate: the explicit path
// from --config, or <home>/config/<app>.toml otherwise.
func configValidatePath(cmd *cobra.Command, app string) (string, error) {
	if !filepath.IsLocal(app) {
		return "", fmt.Errorf("invalid app name %q: want a plain name, not a path", app)
	}

	if configPath, _ := cmd.Flags().GetString(flagConfig); configPath != "" {
		return configPath, nil
	}

	home, err := cmd.Flags().GetString(flags.FlagHome)
	if err != nil {
		return "", err
	}

	return filepath.Join(home, "config", app+".toml"), nil
}
