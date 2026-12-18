package ante_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	"github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

func TestRotatePubKeyDecorator(t *testing.T) {
	suite := SetupTestSuite(t, false)
	addr := sdk.AccAddress("addr________________").String()
	rotate := &types.MsgRotatePubKey{Address: addr}
	send := &banktypes.MsgSend{FromAddress: addr, ToAddress: addr}
	decorator := ante.NewRotatePubKeyDecorator(suite.clientCtx.TxConfig.SignModeHandler(), nil)

	run := func(unordered bool, msgs ...sdk.Msg) (sdk.Context, bool, error) {
		txb := suite.clientCtx.TxConfig.NewTxBuilder()
		require.NoError(t, txb.SetMsgs(msgs...))
		txb.SetUnordered(unordered)
		called := false
		ctx, err := decorator.AnteHandle(suite.ctx, txb.GetTx(), false, func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) {
			called = true
			return ctx, nil
		})
		return ctx, called, err
	}

	// A sole rotation is authorized once, for the msg the tx carries.
	ctx, called, err := run(false, rotate)
	require.NoError(t, err)
	require.True(t, called)
	_, _, err = types.UseRotateAuthorization(ctx, &types.MsgRotatePubKey{Address: addr})
	require.ErrorIs(t, err, types.ErrRotateNotTopLevel)
	handlerMap, consumer, err := types.UseRotateAuthorization(ctx, rotate)
	require.NoError(t, err)
	require.Same(t, suite.clientCtx.TxConfig.SignModeHandler(), handlerMap)
	require.NotNil(t, consumer)
	_, _, err = types.UseRotateAuthorization(ctx, rotate)
	require.ErrorIs(t, err, types.ErrRotateNotTopLevel)

	// Other txs pass without an authorization.
	ctx, called, err = run(true, send)
	require.NoError(t, err)
	require.True(t, called)
	_, _, err = types.UseRotateAuthorization(ctx, rotate)
	require.ErrorIs(t, err, types.ErrRotateNotTopLevel)

	for _, msgs := range [][]sdk.Msg{{rotate, send}, {send, rotate}, {rotate, rotate}} {
		_, called, err = run(false, msgs...)
		require.ErrorIs(t, err, types.ErrRotateNotTopLevel)
		require.False(t, called)
	}

	_, called, err = run(true, rotate)
	require.ErrorIs(t, err, sdkerrors.ErrInvalidRequest)
	require.False(t, called)
}
