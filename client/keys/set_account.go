package keys

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
)

// SetAccountCommand records the account a key controls on the current chain.
func SetAccountCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "set-account <name> <address>",
		Short: "Record the account a key controls on the current chain",
		Long: `Record the account a key controls on the current chain, e.g. an account whose
pubkey was rotated to the key. Transactions signed with --from <name> on that chain then sign
for this account instead of the key's own address.
`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientQueryContext(cmd)
			if err != nil {
				return err
			}

			if clientCtx.ChainID == "" {
				return errors.New("set the chain id with either the --chain-id flag or config file")
			}

			recorder, ok := clientCtx.Keyring.(keyring.AccountRecorder)
			if !ok {
				return fmt.Errorf("keyring %T cannot record accounts", clientCtx.Keyring)
			}

			if err := recorder.SetAccount(args[0], clientCtx.ChainID, args[1]); err != nil {
				return err
			}

			cmd.PrintErrf("Key %s now signs for %s on chain %s\n", args[0], args[1], clientCtx.ChainID)
			return nil
		},
	}

	cmd.Flags().String(flags.FlagChainID, "", "The network chain ID")

	return cmd
}
