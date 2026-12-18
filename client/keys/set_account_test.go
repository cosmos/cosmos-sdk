package keys

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/crypto/hd"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"
)

func TestSetAccountCommand(t *testing.T) {
	kb := keyring.NewInMemory(moduletestutil.MakeTestEncodingConfig().Codec)
	_, _, err := kb.NewMnemonic("alice", keyring.English, sdk.GetConfig().GetFullBIP44Path(), keyring.DefaultBIP39Passphrase, hd.Secp256k1)
	require.NoError(t, err)
	acc := sdk.AccAddress("rekeyed_account_____").String()

	run := func(kr keyring.Keyring, args ...string) error {
		cmd := SetAccountCommand()
		cmd.Flags().AddFlagSet(Commands().PersistentFlags())
		testutil.ApplyMockIODiscardOutErr(cmd)
		cmd.SetArgs(args)
		clientCtx := client.Context{}.WithKeyring(kr)
		return cmd.ExecuteContext(context.WithValue(context.Background(), client.ClientContextKey, &clientCtx))
	}

	require.ErrorContains(t, run(kb, "alice", acc), "chain id")
	require.ErrorContains(t, run(struct{ keyring.Keyring }{kb}, "alice", acc, "--chain-id=chain-1"), "cannot record accounts")
	require.Error(t, run(kb, "alice", "not-an-address", "--chain-id=chain-1"))
	require.Error(t, run(kb, "bob", acc, "--chain-id=chain-1"))

	require.NoError(t, run(kb, "alice", acc, "--chain-id=chain-1"))
	k, err := kb.Key("alice")
	require.NoError(t, err)
	require.Equal(t, map[string]string{"chain-1": acc}, k.Accounts)
}
