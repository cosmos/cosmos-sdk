package types

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/cosmos/gogoproto/jsonpb"
	"github.com/stretchr/testify/require"

	"cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

func TestGenesisProtoJSON(t *testing.T) {
	coins := sdk.Coins{
		{Denom: "uatom", Amount: math.NewInt(1 << 60)},
		{Denom: "<&>", Amount: math.NewInt(-3)},
		{},
	}
	for _, state := range []*GenesisState{
		DefaultGenesisState(),
		{},
		{Balances: []Balance{}, Supply: sdk.Coins{}, DenomMetadata: []Metadata{}, SendEnabled: []SendEnabled{}},
		{
			Params:   Params{DefaultSendEnabled: true, SendEnabled: []*SendEnabled{nil, {Denom: "test"}}},
			Balances: []Balance{{}, {Address: "雪\n\"\\\u2028", Coins: coins}},
			Supply:   coins,
			DenomMetadata: []Metadata{
				{},
				{
					Description: "description", Base: "base", Display: "display", Name: "name", Symbol: "$",
					URI: "http://example.com/?a=1&b=2", URIHash: "hash",
					DenomUnits: []*DenomUnit{nil, {}, {Denom: "denom", Exponent: 1<<32 - 1, Aliases: []string{"α", "β"}}},
				},
			},
			SendEnabled: []SendEnabled{{}, {Denom: "uatom", Enabled: true}},
		},
	} {
		var expected bytes.Buffer
		jm := jsonpb.Marshaler{OrigName: true, EmitDefaults: true}
		require.NoError(t, jm.Marshal(&expected, state))
		generated, err := state.MarshalSDKProtoJSON()
		require.NoError(t, err)
		require.Equal(t, expected.String(), string(generated))
		bz, err := codec.ProtoMarshalJSON(state, nil)
		require.NoError(t, err)
		require.Equal(t, expected.String(), string(bz))
	}
}

func BenchmarkGenesisProtoJSON(b *testing.B) {
	state := DefaultGenesisState()
	for i := range 1000 {
		state.Balances = append(state.Balances, Balance{
			Address: fmt.Sprintf("address-%d", i),
			Coins:   sdk.Coins{sdk.NewInt64Coin("uatom", int64(i))},
		})
	}
	b.Run("jsonpb", func(b *testing.B) {
		jm := jsonpb.Marshaler{OrigName: true, EmitDefaults: true}
		for b.Loop() {
			var buf bytes.Buffer
			if err := jm.Marshal(&buf, state); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("codec", func(b *testing.B) {
		for b.Loop() {
			if _, err := codec.ProtoMarshalJSON(state, nil); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func TestGenesisProtoJSONNil(t *testing.T) {
	var state *GenesisState
	bz, err := codec.ProtoMarshalJSON(state, nil)
	require.EqualError(t, err, "Marshal called with nil")
	require.Nil(t, bz)
}

func FuzzGenesisProtoJSON(f *testing.F) {
	f.Add("uatom", "address", int64(10))
	f.Add("\x00&\n<>", "\xff\u2029雪", int64(-1))
	f.Fuzz(func(t *testing.T, denom, address string, amount int64) {
		coins := sdk.Coins{{Denom: denom, Amount: math.NewInt(amount)}}
		state := &GenesisState{
			Balances: []Balance{{Address: address, Coins: coins}},
			Supply:   coins,
		}
		var expected bytes.Buffer
		jm := jsonpb.Marshaler{OrigName: true, EmitDefaults: true}
		require.NoError(t, jm.Marshal(&expected, state))
		bz, err := codec.ProtoMarshalJSON(state, nil)
		require.NoError(t, err)
		require.Equal(t, expected.Bytes(), bz)
	})
}
