package codec_test

import (
	"bytes"
	"testing"

	"github.com/cosmos/gogoproto/jsonpb"
	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

type generatedCoin struct {
	sdk.Coin
	called bool
}

func (c *generatedCoin) MarshalSDKProtoJSON() ([]byte, error) {
	c.called = true
	return []byte(`{"denom":"uatom","amount":"42"}`), nil
}

func TestProtoMarshalJSONDispatch(t *testing.T) {
	c := &generatedCoin{Coin: sdk.NewInt64Coin("uatom", 42)}
	var expected bytes.Buffer
	jm := jsonpb.Marshaler{OrigName: true, EmitDefaults: true}
	require.NoError(t, jm.Marshal(&expected, &c.Coin))

	bz, err := codec.ProtoMarshalJSON(c, nil)
	require.NoError(t, err)
	require.True(t, c.called)
	require.Equal(t, expected.Bytes(), bz)

	bz, err = codec.ProtoMarshalJSON(&c.Coin, nil)
	require.NoError(t, err)
	require.Equal(t, expected.Bytes(), bz)
}
