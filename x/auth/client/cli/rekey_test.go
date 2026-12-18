package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/client"
	clienttx "github.com/cosmos/cosmos-sdk/client/tx"
	"github.com/cosmos/cosmos-sdk/crypto/hd"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	kmultisig "github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"
	"github.com/cosmos/cosmos-sdk/x/auth"
	authclient "github.com/cosmos/cosmos-sdk/x/auth/client"
	"github.com/cosmos/cosmos-sdk/x/auth/client/cli"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
	"github.com/cosmos/cosmos-sdk/x/bank"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

const rekeyChainID = "chain-1"

// rekeyedAccount is an account whose address isn't derived from the key that
// signs for it.
var rekeyedAccount = sdk.AccAddress("rekeyed_account_____")

type rekeyFixture struct {
	t      *testing.T
	encCfg moduletestutil.TestEncodingConfig
	kr     keyring.Keyring
	dir    string
}

func newRekeyFixture(t *testing.T) rekeyFixture {
	t.Helper()
	encCfg := moduletestutil.MakeTestEncodingConfig(auth.AppModuleBasic{}, bank.AppModuleBasic{})
	return rekeyFixture{t: t, encCfg: encCfg, kr: keyring.NewInMemory(encCfg.Codec), dir: t.TempDir()}
}

func (f rekeyFixture) newKey(name string) cryptotypes.PubKey {
	k, _, err := f.kr.NewMnemonic(name, keyring.English, hd.CreateHDPath(118, 0, 0).String(), keyring.DefaultBIP39Passphrase, hd.Secp256k1)
	require.NoError(f.t, err)
	pk, err := k.GetPubKey()
	require.NoError(f.t, err)
	return pk
}

// clientCtx returns a context whose account query returns rekeyedAccount with
// stored pubkey pk.
func (f rekeyFixture) clientCtx(pk cryptotypes.PubKey) client.Context {
	return client.Context{}.
		WithCodec(f.encCfg.Codec).
		WithTxConfig(f.encCfg.TxConfig).
		WithKeyring(f.kr).
		WithChainID(rekeyChainID).
		WithAccountRetriever(client.TestAccountRetriever{Accounts: map[string]client.TestAccount{
			rekeyedAccount.String(): {Address: rekeyedAccount, PubKey: pk, Num: 7, Seq: 3},
		}})
}

func (f rekeyFixture) factory() clienttx.Factory {
	return clienttx.Factory{}.
		WithKeybase(f.kr).
		WithTxConfig(f.encCfg.TxConfig).
		WithChainID(rekeyChainID).
		WithAccountNumber(7).
		WithSequence(3)
}

func (f rekeyFixture) unsignedTx() client.TxBuilder {
	txb, err := f.factory().BuildUnsignedTx(banktypes.NewMsgSend(rekeyedAccount, sdk.AccAddress("to"), nil))
	require.NoError(f.t, err)
	return txb
}

func (f rekeyFixture) writeTx(name string, txb client.TxBuilder) string {
	bz, err := f.encCfg.TxConfig.TxJSONEncoder()(txb.GetTx())
	require.NoError(f.t, err)
	return f.writeFile(name, bz)
}

func (f rekeyFixture) writeFile(name string, bz []byte) string {
	path := filepath.Join(f.dir, name)
	require.NoError(f.t, os.WriteFile(path, bz, 0o600))
	return path
}

func (f rekeyFixture) run(cmd *cobra.Command, clientCtx client.Context, args ...string) (string, error) {
	out := new(bytes.Buffer)
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(context.WithValue(context.Background(), client.ClientContextKey, &clientCtx))
	return out.String(), err
}

func TestMultiSignRecordedAccount(t *testing.T) {
	f := newRekeyFixture(t)
	pk1, pk2 := f.newKey("m1"), f.newKey("m2")
	multiPk := kmultisig.NewLegacyAminoPubKey(2, []cryptotypes.PubKey{pk1, pk2})
	_, err := f.kr.SaveMultisig("multi", multiPk)
	require.NoError(t, err)
	require.NoError(t, f.kr.(keyring.AccountRecorder).SetAccount("multi", rekeyChainID, rekeyedAccount.String()))

	clientCtx := f.clientCtx(multiPk)
	unsigned := f.writeTx("unsigned.json", f.unsignedTx())
	args := []string{unsigned, "multi"}
	for _, member := range []string{"m1", "m2"} {
		txb := f.unsignedTx()
		require.NoError(t, authclient.SignTxWithSignerAddress(f.factory(), clientCtx, rekeyedAccount, member, txb, true, true))
		sigs, err := txb.GetTx().GetSignaturesV2()
		require.NoError(t, err)
		bz, err := f.encCfg.TxConfig.MarshalSignatureJSON(sigs)
		require.NoError(t, err)
		args = append(args, f.writeFile(member+".json", bz))
	}

	// the account number and sequence are queried for the recorded account
	out, err := f.run(cli.GetMultiSignCommand(), clientCtx, args...)
	require.NoError(t, err, out)
	signed, err := f.encCfg.TxConfig.TxJSONDecoder()([]byte(out))
	require.NoError(t, err)
	sigs, err := signed.(authsigning.SigVerifiableTx).GetSignaturesV2()
	require.NoError(t, err)
	require.Len(t, sigs, 1)
	require.True(t, multiPk.Equals(sigs[0].PubKey))

	// without an entry the multisig's own address is queried, which isn't found
	_, err = f.run(cli.GetMultiSignCommand(), clientCtx.WithChainID("chain-2"), append(args, "--chain-id=chain-2")...)
	require.ErrorContains(t, err, "not found")
}

func TestValidateSignaturesStoredPubKey(t *testing.T) {
	f := newRekeyFixture(t)
	pk := f.newKey("alice")
	require.NoError(t, f.kr.(keyring.AccountRecorder).SetAccount("alice", rekeyChainID, rekeyedAccount.String()))

	txb := f.unsignedTx()
	require.NoError(t, authclient.SignTx(f.factory(), f.clientCtx(pk), "alice", txb, true, true))
	signed := f.writeTx("signed.json", txb)

	// online, the signature is accepted because it is the signer's stored pubkey
	out, err := f.run(cli.GetValidateSignaturesCommand(), f.clientCtx(pk), signed)
	require.NoError(t, err, out)
	require.Contains(t, out, rekeyedAccount.String()+"\t\t\t[OK]")

	// it is rejected if the stored pubkey is another key, or unset
	for _, stored := range []cryptotypes.PubKey{secp256k1.GenPrivKey().PubKey(), nil} {
		out, err = f.run(cli.GetValidateSignaturesCommand(), f.clientCtx(stored), signed)
		require.Error(t, err)
		require.Contains(t, out, "ERROR: signature does not match its respective signer")
	}

	// offline, it can't be checked, so it is a warning
	out, err = f.run(cli.GetValidateSignaturesCommand(), f.clientCtx(nil), signed, "--offline", "--account-number=7", "--sequence=3")
	require.NoError(t, err, out)
	require.Contains(t, out, "WARNING")
}
