package tx

import (
	"testing"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	cryptocodec "github.com/cosmos/cosmos-sdk/crypto/codec"
	"github.com/cosmos/cosmos-sdk/crypto/hd"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	"github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	"github.com/cosmos/cosmos-sdk/crypto/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/testutil/testdata"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
)

func TestFactoryPrepare(t *testing.T) {
	t.Parallel()

	factory := Factory{}
	clientCtx := client.Context{}

	output, err := factory.Prepare(clientCtx.WithOffline(true))
	require.NoError(t, err)
	require.Equal(t, output, factory)

	factory = Factory{}.WithAccountRetriever(client.MockAccountRetriever{ReturnAccNum: 10, ReturnAccSeq: 1}).WithAccountNumber(5)
	output, err = factory.Prepare(clientCtx.WithFrom("foo"))
	require.NoError(t, err)
	require.NotEqual(t, output, factory)
	require.Equal(t, output.AccountNumber(), uint64(5))
	require.Equal(t, output.Sequence(), uint64(1))

	factory = Factory{}.WithAccountRetriever(client.MockAccountRetriever{ReturnAccNum: 10, ReturnAccSeq: 1})
	output, err = factory.Prepare(clientCtx.WithFrom("foo"))
	require.NoError(t, err)
	require.NotEqual(t, output, factory)
	require.Equal(t, output.AccountNumber(), uint64(10))
	require.Equal(t, output.Sequence(), uint64(1))

	// sequence and unordered set should break the tx.
	factory = Factory{}.WithAccountRetriever(client.MockAccountRetriever{ReturnAccNum: 10, ReturnAccSeq: 15}).WithUnordered(true).WithSequence(15)
	_, err = factory.Prepare(clientCtx.WithFrom("foo"))
	require.ErrorContains(t, err, "unordered transactions must not have sequence values set")

	// unordered set should ignore the retrieved sequence value.
	factory = Factory{}.WithAccountRetriever(client.MockAccountRetriever{ReturnAccNum: 10, ReturnAccSeq: 15}).WithUnordered(true)
	output, err = factory.Prepare(clientCtx.WithFrom("foo"))
	require.NoError(t, err)
	require.Zero(t, output.Sequence())
}

func TestFactory_getSimPKType(t *testing.T) {
	// setup keyring
	registry := codectypes.NewInterfaceRegistry()
	cryptocodec.RegisterInterfaces(registry)
	k := keyring.NewInMemory(codec.NewProtoCodec(registry))

	tests := []struct {
		name     string
		fromName string
		genKey   func(fromName string, k keyring.Keyring) error
		wantType types.PubKey
	}{
		{
			name:     "simple key",
			fromName: "testKey",
			genKey: func(fromName string, k keyring.Keyring) error {
				_, err := k.NewAccount(fromName, testdata.TestMnemonic, "", "", hd.Secp256k1)
				return err
			},
			wantType: (*secp256k1.PubKey)(nil),
		},
		{
			name:     "multisig key",
			fromName: "multiKey",
			genKey: func(fromName string, k keyring.Keyring) error {
				pk := multisig.NewLegacyAminoPubKey(1, []types.PubKey{&multisig.LegacyAminoPubKey{}})
				_, err := k.SaveMultisig(fromName, pk)
				return err
			},
			wantType: (*multisig.LegacyAminoPubKey)(nil),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.genKey(tt.fromName, k)
			require.NoError(t, err)
			f := Factory{
				keybase:            k,
				fromName:           tt.fromName,
				simulateAndExecute: true,
			}
			got, err := f.getSimPK()
			require.NoError(t, err)
			require.IsType(t, tt.wantType, got)
		})
	}
}

func TestFactory_getSimSignatureData(t *testing.T) {
	tests := []struct {
		name     string
		pk       types.PubKey
		wantType any
	}{
		{
			name:     "simple pubkey",
			pk:       &secp256k1.PubKey{},
			wantType: (*signing.SingleSignatureData)(nil),
		},
		{
			name:     "multisig pubkey",
			pk:       &multisig.LegacyAminoPubKey{},
			wantType: (*signing.MultiSignatureData)(nil),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Factory{}.getSimSignatureData(tt.pk)
			require.NoError(t, err)
			require.IsType(t, tt.wantType, got)
		})
	}
}

func TestFactory_getSimSignatureDataMultisig(t *testing.T) {
	nestedKey := multisig.NewLegacyAminoPubKey(1, []types.PubKey{
		secp256k1.GenPrivKey().PubKey(),
		secp256k1.GenPrivKey().PubKey(),
	})

	tests := []struct {
		name     string
		pk       *multisig.LegacyAminoPubKey
		wantSigs int
		wantBits int
	}{
		{
			name:     "1 of 1",
			pk:       multisig.NewLegacyAminoPubKey(1, []types.PubKey{secp256k1.GenPrivKey().PubKey()}),
			wantSigs: 1,
			wantBits: 1,
		},
		{
			name: "2 of 3",
			pk: multisig.NewLegacyAminoPubKey(2, []types.PubKey{
				secp256k1.GenPrivKey().PubKey(),
				secp256k1.GenPrivKey().PubKey(),
				secp256k1.GenPrivKey().PubKey(),
			}),
			wantSigs: 2,
			wantBits: 3,
		},
		{
			name: "nested multisig sub key",
			pk: multisig.NewLegacyAminoPubKey(2, []types.PubKey{
				nestedKey,
				secp256k1.GenPrivKey().PubKey(),
				secp256k1.GenPrivKey().PubKey(),
			}),
			wantSigs: 2,
			wantBits: 3,
		},
	}

	params := authtypes.DefaultParams()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Factory{}.getSimSignatureData(tt.pk)
			require.NoError(t, err)
			data, ok := got.(*signing.MultiSignatureData)
			require.True(t, ok)

			require.Len(t, data.Signatures, tt.wantSigs)
			require.Equal(t, tt.wantBits, data.BitArray.Count())
			require.Equal(t, tt.wantSigs, data.BitArray.NumTrueBitsBefore(data.BitArray.Count()))

			err = ante.ConsumeMultisignatureVerificationGas(
				storetypes.NewInfiniteGasMeter(), data, tt.pk, params, 0,
			)
			require.NoError(t, err)
		})
	}
}

func TestFactory_getSimSignatureDataErrors(t *testing.T) {
	t.Parallel()

	t.Run("threshold exceeds keys", func(t *testing.T) {
		pk := &multisig.LegacyAminoPubKey{Threshold: 2}
		_, err := Factory{}.getSimSignatureData(pk)
		require.ErrorContains(t, err, "multisig threshold 2 exceeds key count 0")
	})

	t.Run("subkey type assertion fails", func(t *testing.T) {
		pk := &multisig.LegacyAminoPubKey{
			Threshold: 1,
			PubKeys:   []*codectypes.Any{{}},
		}
		_, err := Factory{}.getSimSignatureData(pk)
		require.ErrorContains(t, err, "failed to convert proto Any to public key")
	})
}

func TestNewFactoryCLIGasSetting(t *testing.T) {
	for _, tc := range []struct {
		input    string
		wantGas  uint64
		simulate bool
		wantErr  bool
	}{
		{input: "not-a-number", wantErr: true},
		{input: "-1", wantErr: true},
		{input: "18446744073709551616", wantErr: true},
		{input: "", wantGas: flags.DefaultGasLimit},
		{input: "auto", simulate: true},
		{input: "12345", wantGas: 12345},
		{input: "0"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
			fs.String(flags.FlagGas, "", "")
			require.NoError(t, fs.Set(flags.FlagGas, tc.input))
			factory, err := NewFactoryCLI(client.Context{}, fs)
			if tc.wantErr {
				require.ErrorContains(t, err, "gas must be either integer or auto")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantGas, factory.Gas())
			require.Equal(t, tc.simulate, factory.SimulateAndExecute())
		})
	}
}
