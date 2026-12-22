package keeper_test

import (
	"testing"

	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/stretchr/testify/require"

	"cosmossdk.io/math"
	"cosmossdk.io/simapp"

	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/testutil/mock"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	"github.com/cosmos/cosmos-sdk/x/staking/types"
)

// TestCreateValidatorKeyTypeInQueryContext checks that MsgCreateValidator run on
// a query context (as an EVM precompile does under eth_call / eth_estimateGas)
// gets the same validator key type check as in a block. The chain allows only
// ed25519 consensus keys (simtestutil.DefaultConsensusParams).
func TestCreateValidatorKeyTypeInQueryContext(t *testing.T) {
	privVal := mock.NewPV()
	pubKey, err := privVal.GetPubKey()
	require.NoError(t, err)
	valSet := cmttypes.NewValidatorSet([]*cmttypes.Validator{cmttypes.NewValidator(pubKey, 1)})

	operator := secp256k1.GenPrivKey().PubKey()
	acc := authtypes.NewBaseAccount(operator.Address().Bytes(), operator, 0, 0)
	balance := banktypes.Balance{
		Address: acc.GetAddress().String(),
		Coins:   sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, math.NewInt(100_000_000_000_000))),
	}
	app := simapp.SetupWithGenesisValSet(t, valSet, []authtypes.GenesisAccount{acc}, balance)
	_, err = app.Commit()
	require.NoError(t, err)

	msgServer := stakingkeeper.NewMsgServerImpl(app.StakingKeeper)
	createValidator := func(consKey cryptotypes.PubKey) error {
		ctx, err := app.CreateQueryContext(0, false)
		require.NoError(t, err)
		msg, err := types.NewMsgCreateValidator(
			sdk.ValAddress(operator.Address()).String(), consKey,
			sdk.NewCoin(sdk.DefaultBondDenom, math.NewInt(1_000_000)),
			types.NewDescription("v", "", "", "", ""),
			types.NewCommissionRates(math.LegacyNewDecWithPrec(1, 1), math.LegacyNewDecWithPrec(2, 1), math.LegacyNewDecWithPrec(1, 2)),
			math.OneInt(),
		)
		require.NoError(t, err)
		_, err = msgServer.CreateValidator(ctx, msg)
		return err
	}

	// A key type the chain does not allow is refused, as it is in a block.
	require.ErrorIs(t, createValidator(secp256k1.GenPrivKey().PubKey()), types.ErrValidatorPubKeyTypeNotSupported)
	// An allowed key type still works.
	require.NoError(t, createValidator(ed25519.GenPrivKey().PubKey()))
}
