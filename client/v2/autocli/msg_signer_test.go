package autocli

import (
	"strings"
	"testing"

	"gotest.tools/v3/assert"

	autocliv1 "cosmossdk.io/api/cosmos/autocli/v1"
	bankv1beta1 "cosmossdk.io/api/cosmos/bank/v1beta1"

	"github.com/cosmos/cosmos-sdk/crypto/hd"
	sdkkeyring "github.com/cosmos/cosmos-sdk/crypto/keyring"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

func TestMsgSignerRecordedAccount(t *testing.T) {
	f := initFixture(t)
	kr := f.clientCtx.Keyring
	k, _, err := kr.NewMnemonic("alice", sdkkeyring.English, hd.CreateHDPath(118, 0, 0).String(), sdkkeyring.DefaultBIP39Passphrase, hd.Secp256k1)
	assert.NilError(t, err)
	natural, err := k.GetAddress()
	assert.NilError(t, err)
	recorded := sdk.AccAddress("recorded____________").String()
	override := sdk.AccAddress("override____________").String()
	assert.NilError(t, kr.(sdkkeyring.AccountRecorder).SetAccount("alice", f.clientCtx.ChainID, recorded))

	to := "cosmos1y74p8wyy4enfhfn342njve6cjmj5c8dtl6emdk"
	send := func(positional []string, flagOpts map[string]*autocliv1.FlagOptions) *autocliv1.ServiceCommandDescriptor {
		var args []*autocliv1.PositionalArgDescriptor
		for _, p := range positional {
			args = append(args, &autocliv1.PositionalArgDescriptor{ProtoField: p})
		}
		return &autocliv1.ServiceCommandDescriptor{
			Service: bankv1beta1.Msg_ServiceDesc.ServiceName,
			RpcCommandOptions: []*autocliv1.RpcCommandOptions{{
				RpcMethod:      "Send",
				PositionalArgs: args,
				FlagOptions:    flagOpts,
			}},
			EnhanceCustomCommand: true,
		}
	}
	positional := send([]string{"from_address", "to_address", "amount"}, nil)
	customFlag := send([]string{"to_address", "amount"}, map[string]*autocliv1.FlagOptions{"from_address": {Name: "sender"}})
	fromFlag := send([]string{"to_address", "amount"}, nil)

	testCases := []struct {
		name string
		desc *autocliv1.ServiceCommandDescriptor
		args []string
		want string
	}{
		{"positional signer", positional, []string{"alice", to, "1foo"}, recorded},
		// the flag is parsed before the keyring is in the command's context, so
		// it can't take a key name here, and --generate-only doesn't look up an
		// address in the keyring
		{"custom signer flag", customFlag, []string{to, "1foo", "--sender", natural.String()}, natural.String()},
		{"custom signer flag with signer address", customFlag, []string{to, "1foo", "--sender", natural.String(), "--signer-address", override}, override},
		{"from flag", fromFlag, []string{to, "1foo", "--from", "alice"}, recorded},
		{"positional signer with signer address", positional, []string{"alice", to, "1foo", "--signer-address", override}, override},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"send"}, tc.args...)
			out, err := runCmd(f, buildCustomModuleMsgCommand(tc.desc), append(args, "--generate-only", "--output", "json")...)
			assert.NilError(t, err)
			assert.Assert(t, strings.Contains(out.String(), `"from_address":"`+tc.want+`"`), out.String())
		})
	}
}
