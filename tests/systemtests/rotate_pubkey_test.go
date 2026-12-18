//go:build system_test

package systemtests

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/cosmos/cosmos-sdk/testutil"
	systest "github.com/cosmos/cosmos-sdk/tools/systemtests"
)

// rotateCLI wraps the CLI with helpers for the pubkey rotation commands.
type rotateCLI struct {
	*systest.CLIWrapper
	t *testing.T
}

// startRotationChain starts a chain with pubkey rotation enabled and the given
// keys funded, and returns their addresses.
func startRotationChain(t *testing.T, funded ...string) (rotateCLI, map[string]string) {
	t.Helper()
	// ModifyGenesisJSON resets the chain first.
	systest.Sut.ModifyGenesisJSON(t, func(genesis []byte) []byte {
		out, err := sjson.SetBytes(genesis, "app_state.auth.params.pub_key_rotation_enabled", true)
		require.NoError(t, err)
		return out
	})
	cli := systest.NewCLIWrapper(t, systest.Sut, systest.Verbose)
	addrs := map[string]string{}
	for _, name := range funded {
		addrs[name] = cli.AddKey(name)
		systest.Sut.ModifyGenesisCLI(t, []string{"genesis", "add-genesis-account", addrs[name], "10000000stake"})
	}
	systest.Sut.StartChain(t)
	return rotateCLI{CLIWrapper: cli, t: t}, addrs
}

func (c rotateCLI) pubKey(name string) string {
	pk := gjson.Get(c.Keys("keys", "show", name), "pubkey").String()
	require.NotEmpty(c.t, pk)
	return pk
}

func (c rotateCLI) writeFile(content string) string {
	f := testutil.TempFile(c.t)
	_, err := f.WriteString(content)
	require.NoError(c.t, err)
	return f.Name()
}

// rotate rotates account to key newKey, with proofs signed by signers, sending
// the tx from key from.
func (c rotateCLI) rotate(account, from, newKey string, signers ...string) {
	c.t.Helper()
	newPk := c.pubKey(newKey)
	proofs := make([]string, len(signers))
	for i, signer := range signers {
		proofs[i] = c.writeFile(c.RunCommandWithArgs(c.WithTargetNodeFlags("tx", "auth", "sign-rotate-proof", account, newPk,
			"--from="+signer, "--chain-id="+c.ChainID())...))
	}
	rsp := c.Run("tx", "auth", "rotate-pubkey", account, newPk, "--proof="+strings.Join(proofs, ","), "--from="+from, "--gas=500000")
	systest.RequireTxSuccess(c.t, rsp)
	require.Equal(c.t, gjson.Get(newPk, "@type").String(),
		gjson.Get(c.CustomQuery("q", "auth", "account", account), "account.value.public_key.type").String())
}

// send sends 100stake from the account key from signs for to recipient.
func (c rotateCLI) send(from, recipient string) {
	c.t.Helper()
	before := c.QueryBalance(recipient, "stake")
	systest.RequireTxSuccess(c.t, c.Run("tx", "bank", "send", from, recipient, "100stake", "--gas=400000"))
	require.Equal(c.t, before+100, c.QueryBalance(recipient, "stake"))
}

func TestRotatePubKey(t *testing.T) {
	cli, addrs := startRotationChain(t, "alice", "frank")
	recipient := cli.AddKey("recipient")
	cli.AddKey("bob")
	cli.Keys("keys", "add", "dave", "--key-type=ml_dsa_65", "--no-backup")

	// rotate alice to bob; bob's record now signs for alice's account
	cli.rotate(addrs["alice"], "alice", "bob", "bob")
	cli.send("bob", recipient)

	// alice's key no longer controls the account
	rsp, _ := cli.RunOnly("tx", "bank", "send", "alice", recipient, "100stake", "--fees=1stake")
	systest.RequireTxFailure(t, rsp, "does not match the stored pubkey")

	// offline signing for the rotated account
	acc := cli.CustomQuery("q", "auth", "account", addrs["alice"])
	unsigned := cli.writeFile(cli.RunCommandWithArgs("tx", "bank", "send", "bob", recipient, "100stake",
		"--fees=1stake", "--generate-only", "--chain-id="+cli.ChainID()))
	signed := cli.writeFile(cli.RunCommandWithArgs("tx", "sign", unsigned, "--from=bob", "--offline", "--chain-id="+cli.ChainID(),
		"--account-number="+gjson.Get(acc, "account.value.account_number").String(),
		"--sequence="+gjson.Get(acc, "account.value.sequence").String()))
	before := cli.QueryBalance(recipient, "stake")
	systest.RequireTxSuccess(t, cli.Run("tx", "broadcast", signed))
	require.Equal(t, before+100, cli.QueryBalance(recipient, "stake"))

	// rotate on to an ML-DSA-65 key; bob's record no longer signs for alice
	cli.rotate(addrs["alice"], "bob", "dave", "dave")
	cli.send("dave", recipient)
	generated := cli.RunCommandWithArgs("tx", "bank", "send", "bob", recipient, "1stake", "--generate-only", "--chain-id="+cli.ChainID())
	require.Equal(t, cli.GetKeyAddr("bob"), gjson.Get(generated, "body.messages.0.from_address").String())

	// recover a rotated-to key from its mnemonic and find its account
	erin := cli.Keys("keys", "add", "erin")
	erinAddr, mnemonic := gjson.Get(erin, "address").String(), gjson.Get(erin, "mnemonic").String()
	cli.rotate(addrs["frank"], "frank", "erin", "erin")
	cli.Keys("keys", "delete", "erin", "--yes")
	require.Equal(t, erinAddr, cli.AddKeyFromSeed("erin", mnemonic))
	rekeyed := cli.CustomQuery("q", "auth", "rekeyed-accounts", erinAddr)
	require.Equal(t, addrs["frank"], gjson.Get(rekeyed, "accounts.0").String(), rekeyed)
	cli.RunCommandWithArgs("keys", "set-account", "erin", addrs["frank"], "--chain-id="+cli.ChainID())
	cli.send("erin", recipient)
}

func TestRotatePubKeyMultisig(t *testing.T) {
	cli, addrs := startRotationChain(t, "alice")
	recipient := cli.AddKey("recipient")
	for _, m := range []string{"m1", "m2", "m3"} {
		cli.AddKey(m)
	}
	cli.Keys("keys", "add", "multi", "--multisig=m1,m2,m3", "--multisig-threshold=2")

	cli.rotate(addrs["alice"], "alice", "multi", "m1", "m3")

	// spend with the usual multisig flow; the multi record signs for alice
	unsigned := cli.writeFile(cli.RunCommandWithArgs("tx", "bank", "send", "multi", recipient, "100stake",
		"--fees=1stake", "--generate-only", "--chain-id="+cli.ChainID()))
	sigs := []string{unsigned, "multi"}
	for _, m := range []string{"m1", "m2"} {
		sigs = append(sigs, cli.writeFile(cli.RunCommandWithArgs(cli.WithTargetNodeFlags("tx", "sign", unsigned, "--from="+m,
			"--multisig=multi", "--sign-mode=amino-json", "--chain-id="+cli.ChainID())...)))
	}
	signed := cli.writeFile(cli.RunCommandWithArgs(cli.WithTargetNodeFlags(append([]string{"tx", "multisign"}, append(sigs,
		"--chain-id="+cli.ChainID())...)...)...))
	before := cli.QueryBalance(recipient, "stake")
	systest.RequireTxSuccess(t, cli.Run("tx", "broadcast", signed))
	require.Equal(t, before+100, cli.QueryBalance(recipient, "stake"))
}
