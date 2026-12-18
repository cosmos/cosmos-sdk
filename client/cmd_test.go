package client_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/crypto/hd"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"
)

func TestValidateCmd(t *testing.T) {
	// setup root and subcommands
	rootCmd := &cobra.Command{
		Use: "root",
	}
	queryCmd := &cobra.Command{
		Use: "query",
	}
	rootCmd.AddCommand(queryCmd)

	// command being tested
	distCmd := &cobra.Command{
		Use:                        "distr",
		DisableFlagParsing:         true,
		SuggestionsMinimumDistance: 2,
	}
	queryCmd.AddCommand(distCmd)

	commissionCmd := &cobra.Command{
		Use: "commission",
	}
	distCmd.AddCommand(commissionCmd)

	tests := []struct {
		reason  string
		args    []string
		wantErr bool
	}{
		{"misspelled command", []string{"COMMISSION"}, true},
		{"no command provided", []string{}, false},
		{"help flag", []string{"COMMISSION", "--help"}, false},
		{"shorthand help flag", []string{"COMMISSION", "-h"}, false},
		{"flag only, no command provided", []string{"--gas", "1000atom"}, false},
		{"flag and misspelled command", []string{"--gas", "1000atom", "COMMISSION"}, true},
	}

	for _, tt := range tests {
		err := client.ValidateCmd(distCmd, tt.args)
		require.Equal(t, tt.wantErr, err != nil, tt.reason)
	}
}

func TestSetCmdClientContextHandler(t *testing.T) {
	initClientCtx := client.Context{}.WithHomeDir("/foo/bar").WithChainID("test-chain").WithKeyringDir("/foo/bar")

	newCmd := func() *cobra.Command {
		c := &cobra.Command{
			PreRunE: func(cmd *cobra.Command, args []string) error {
				return client.SetCmdClientContextHandler(initClientCtx, cmd)
			},
			RunE: func(cmd *cobra.Command, _ []string) error {
				_, err := client.GetClientTxContext(cmd)
				return err
			},
		}

		c.Flags().String(flags.FlagChainID, "", "network chain ID")
		c.Flags().String(flags.FlagHome, "", "home dir")

		return c
	}

	testCases := []struct {
		name            string
		expectedContext client.Context
		args            []string
		ctx             context.Context
	}{
		{
			"no flags set",
			initClientCtx,
			[]string{},
			context.WithValue(context.Background(), client.ClientContextKey, &client.Context{}),
		},
		{
			"flags set",
			initClientCtx.WithChainID("new-chain-id"),
			[]string{
				fmt.Sprintf("--%s=new-chain-id", flags.FlagChainID),
			},
			context.WithValue(context.Background(), client.ClientContextKey, &client.Context{}),
		},
		{
			"flags set with space",
			initClientCtx.WithHomeDir("/tmp/dir"),
			[]string{
				fmt.Sprintf("--%s", flags.FlagHome),
				"/tmp/dir",
			},
			context.Background(),
		},
		{
			"no context provided",
			initClientCtx.WithHomeDir("/tmp/noctx"),
			[]string{
				fmt.Sprintf("--%s", flags.FlagHome),
				"/tmp/noctx",
			},
			nil,
		},
		{
			"with invalid client value in the context",
			initClientCtx.WithHomeDir("/tmp/invalid"),
			[]string{
				fmt.Sprintf("--%s", flags.FlagHome),
				"/tmp/invalid",
			},
			context.WithValue(context.Background(), client.ClientContextKey, "invalid"),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newCmd()
			_ = testutil.ApplyMockIODiscardOutErr(cmd)
			cmd.SetArgs(tc.args)

			require.NoError(t, cmd.ExecuteContext(tc.ctx))

			clientCtx := client.GetClientContextFromCmd(cmd)
			require.Equal(t, tc.expectedContext, clientCtx)
		})
	}
}

// ledgerKeyring holds a Ledger key under any name.
type ledgerKeyring struct{ keyring.Keyring }

func (ledgerKeyring) Key(name string) (*keyring.Record, error) {
	return keyring.NewLedgerRecord(name, secp256k1.GenPrivKey().PubKey(), hd.NewFundraiserParams(0, sdk.CoinType, 0))
}

func TestGetClientTxContextLedgerSignMode(t *testing.T) {
	clientCtx := client.Context{}.WithKeyring(ledgerKeyring{})
	cmd := &cobra.Command{}
	flags.AddTxFlagsToCmd(cmd)
	require.NoError(t, cmd.Flags().Set(flags.FlagFrom, "ledger"))
	cmd.SetContext(context.WithValue(context.Background(), client.ClientContextKey, &clientCtx))

	stdout, stderr := os.Stdout, os.Stderr
	defer func() { os.Stdout, os.Stderr = stdout, stderr }()
	outR, outW, err := os.Pipe()
	require.NoError(t, err)
	errR, errW, err := os.Pipe()
	require.NoError(t, err)
	os.Stdout, os.Stderr = outW, errW
	clientCtx, err = client.GetClientTxContext(cmd)
	require.NoError(t, err)
	require.NoError(t, outW.Close())
	require.NoError(t, errW.Close())

	require.Equal(t, flags.SignModeLegacyAminoJSON, clientCtx.SignModeStr)
	// stdout is left to the command's output, such as a generated or signed tx
	out, err := io.ReadAll(outR)
	require.NoError(t, err)
	require.Empty(t, string(out))
	out, err = io.ReadAll(errR)
	require.NoError(t, err)
	require.Contains(t, string(out), "using sign-mode 'amino-json'")
}

func TestGetClientTxContextSignerAccount(t *testing.T) {
	kr := keyring.NewInMemory(moduletestutil.MakeTestEncodingConfig().Codec)
	k, _, err := kr.NewMnemonic("alice", keyring.English, hd.CreateHDPath(118, 0, 0).String(), keyring.DefaultBIP39Passphrase, hd.Secp256k1)
	require.NoError(t, err)
	natural, err := k.GetAddress()
	require.NoError(t, err)
	recorded := sdk.AccAddress("recorded____________")
	override := sdk.AccAddress("override____________")
	require.NoError(t, kr.(keyring.AccountRecorder).SetAccount("alice", "chain-1", recorded.String()))

	testCases := []struct {
		name string
		args []string
		want sdk.AccAddress
	}{
		{"recorded account", []string{"--from=alice", "--chain-id=chain-1"}, recorded},
		{"recorded account, from address", []string{"--from=" + natural.String(), "--chain-id=chain-1"}, recorded},
		{"no entry for chain", []string{"--from=alice", "--chain-id=chain-2"}, natural},
		{"signer address", []string{"--from=alice", "--chain-id=chain-1", "--signer-address=" + override.String()}, override},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var clientCtx client.Context
			cmd := &cobra.Command{RunE: func(cmd *cobra.Command, _ []string) (err error) {
				clientCtx, err = client.GetClientTxContext(cmd)
				return err
			}}
			flags.AddTxFlagsToCmd(cmd)
			cmd.SetArgs(tc.args)

			ctx := context.WithValue(context.Background(), client.ClientContextKey, &client.Context{Keyring: kr})
			require.NoError(t, cmd.ExecuteContext(ctx))
			require.Equal(t, tc.want, clientCtx.FromAddress)
			require.Equal(t, "alice", clientCtx.FromName)
		})
	}
}
