package keeper_test

import (
	"context"
	"errors"

	abci "github.com/cometbft/cometbft/abci/types"

	"cosmossdk.io/collections"

	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	"github.com/cosmos/cosmos-sdk/x/auth/keeper"
	"github.com/cosmos/cosmos-sdk/x/auth/simulation"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	"github.com/cosmos/cosmos-sdk/x/auth/types"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	txsigning "github.com/cosmos/cosmos-sdk/x/tx/signing"
)

const (
	rotateChainID = "rotate-chain"
	rotateSeq     = uint64(5) // stored sequence, after the ante handler's increment
)

type rotateHookFn func(ctx context.Context, addr sdk.AccAddress, oldPk, newPk cryptotypes.PubKey) error

func (f rotateHookFn) BeforePubKeyRotate(ctx context.Context, addr sdk.AccAddress, oldPk, newPk cryptotypes.PubKey) error {
	return f(ctx, addr, oldPk, newPk)
}

// rotateFixture is a stored secp256k1 account and a valid rotation of it.
type rotateFixture struct {
	oldPriv, newPriv cryptotypes.PrivKey
	addr             sdk.AccAddress
	msg              *types.MsgRotatePubKey
	sigGas           uint64 // gas charged through the authorization's consumer
}

func (suite *KeeperTestSuite) setupRotate(newPriv cryptotypes.PrivKey, opts ...keeper.InitOption) *rotateFixture {
	suite.setup(opts...)
	suite.ctx = suite.ctx.WithChainID(rotateChainID).WithGasMeter(storetypes.NewInfiniteGasMeter())
	params := types.DefaultParams()
	params.PubKeyRotationEnabled = true
	suite.Require().NoError(suite.accountKeeper.Params.Set(suite.ctx, params))

	f := &rotateFixture{oldPriv: secp256k1.GenPrivKey(), newPriv: newPriv}
	f.addr = sdk.AccAddress(f.oldPriv.PubKey().Address())
	acc := suite.accountKeeper.NewAccount(suite.ctx, types.NewBaseAccount(f.addr, f.oldPriv.PubKey(), 0, rotateSeq))
	suite.accountKeeper.SetAccount(suite.ctx, acc)
	f.msg = suite.rotateMsg(f.addr, acc.GetAccountNumber(), newPriv, rotateSeq-1)
	return f
}

func (suite *KeeperTestSuite) rotateMsg(addr sdk.AccAddress, accNum uint64, newPriv cryptotypes.PrivKey, seq uint64) *types.MsgRotatePubKey {
	pkAny, err := codectypes.NewAnyWithValue(newPriv.PubKey())
	suite.Require().NoError(err)
	proof, err := simulation.SignRotatePubKeyProof(suite.ctx, suite.handlerMap(), signing.SignMode_SIGN_MODE_DIRECT,
		rotateChainID, accNum, addr.String(), newPriv, seq)
	suite.Require().NoError(err)
	return &types.MsgRotatePubKey{Address: addr.String(), NewPubKey: pkAny, Proof: proof}
}

func (suite *KeeperTestSuite) handlerMap() *txsigning.HandlerMap {
	return authtx.NewTxConfig(codec.NewProtoCodec(suite.encCfg.InterfaceRegistry), authtx.DefaultSignModes).SignModeHandler()
}

// rotate runs msg as an authorized top-level message.
func (suite *KeeperTestSuite) rotate(f *rotateFixture, msg *types.MsgRotatePubKey) error {
	consumer := func(meter storetypes.GasMeter, sig signing.SignatureV2, params types.Params) error {
		before := meter.GasConsumed()
		err := ante.DefaultSigVerificationGasConsumer(meter, sig, params)
		f.sigGas += meter.GasConsumed() - before
		return err
	}
	ctx := types.WithRotateAuthorization(suite.ctx, msg, suite.handlerMap(), consumer)
	_, err := suite.msgServer.RotatePubKey(ctx, msg)
	return err
}

func (suite *KeeperTestSuite) TestRotatePubKeyCheckOrder() {
	rejectAll := keeper.WithRekeyPubKeyCheck(func(cryptotypes.PubKey) error { return errors.New("rejected by app") })
	newPriv := secp256k1.GenPrivKey()

	suite.Run("not authorized", func() {
		f := suite.setupRotate(newPriv)
		suite.disableRotation()
		_, err := suite.msgServer.RotatePubKey(suite.ctx, f.msg)
		suite.Require().ErrorIs(err, types.ErrRotateNotTopLevel)
	})
	suite.Run("authorization names another msg", func() {
		f := suite.setupRotate(newPriv)
		other := *f.msg
		ctx := types.WithRotateAuthorization(suite.ctx, &other, suite.handlerMap(), ante.DefaultSigVerificationGasConsumer)
		_, err := suite.msgServer.RotatePubKey(ctx, f.msg)
		suite.Require().ErrorIs(err, types.ErrRotateNotTopLevel)
	})
	suite.Run("authorization already used", func() {
		f := suite.setupRotate(newPriv)
		ctx := types.WithRotateAuthorization(suite.ctx, f.msg, suite.handlerMap(), ante.DefaultSigVerificationGasConsumer)
		_, err := suite.msgServer.RotatePubKey(ctx, f.msg)
		suite.Require().NoError(err)
		_, err = suite.msgServer.RotatePubKey(ctx, f.msg)
		suite.Require().ErrorIs(err, types.ErrRotateNotTopLevel)
	})
	suite.Run("disabled", func() {
		f := suite.setupRotate(newPriv)
		suite.disableRotation()
		suite.accountKeeper.RemoveAccount(suite.ctx, suite.accountKeeper.GetAccount(suite.ctx, f.addr))
		suite.Require().ErrorIs(suite.rotate(f, f.msg), types.ErrPubKeyRotateDisabled)
	})
	suite.Run("account does not exist", func() {
		f := suite.setupRotate(newPriv)
		suite.accountKeeper.RemoveAccount(suite.ctx, suite.accountKeeper.GetAccount(suite.ctx, f.addr))
		f.msg.NewPubKey = nil
		suite.Require().ErrorIs(suite.rotate(f, f.msg), types.ErrAccountNotRekeyable)
	})
	suite.Run("nil stored pubkey", func() {
		f := suite.setupRotate(newPriv)
		suite.setPubKey(f.addr, nil)
		suite.Require().ErrorIs(suite.rotate(f, f.msg), types.ErrAccountNotRekeyable)
	})
	suite.Run("module credential", func() {
		f := suite.setupRotate(newPriv)
		cred, err := types.NewModuleCredential("group", []byte("policy"))
		suite.Require().NoError(err)
		suite.setPubKey(f.addr, cred)
		suite.Require().ErrorIs(suite.rotate(f, f.msg), types.ErrAccountNotRekeyable)
	})
	suite.Run("module account", func() {
		f := suite.setupRotate(newPriv)
		macc := suite.accountKeeper.GetModuleAccount(suite.ctx, "mint")
		msg := suite.rotateMsg(macc.GetAddress(), macc.GetAccountNumber(), newPriv, 0)
		suite.Require().ErrorIs(suite.rotate(f, msg), types.ErrAccountNotRekeyable)
	})
	suite.Run("nil new pubkey", func() {
		f := suite.setupRotate(newPriv)
		f.msg.NewPubKey = nil
		suite.Require().ErrorIs(suite.rotate(f, f.msg), types.ErrInvalidNewPubKey)
	})
	suite.Run("new pubkey equals current", func() {
		f := suite.setupRotate(newPriv)
		msg := suite.rotateMsg(f.addr, suite.accountKeeper.GetAccount(suite.ctx, f.addr).GetAccountNumber(), f.oldPriv, rotateSeq-1)
		suite.Require().ErrorIs(suite.rotate(f, msg), types.ErrInvalidNewPubKey)
	})
	suite.Run("app check rejects before charging", func() {
		f := suite.setupRotate(newPriv, rejectAll)
		before := suite.ctx.GasMeter().GasConsumed()
		suite.Require().ErrorIs(suite.rotate(f, f.msg), types.ErrInvalidNewPubKey)
		suite.Require().Less(suite.ctx.GasMeter().GasConsumed()-before, types.DefaultPubKeyRotationCost)
	})
	suite.Run("invalid proof is charged", func() {
		f := suite.setupRotate(newPriv)
		f.msg.Proof = suite.rotateMsg(f.addr, 1234, newPriv, rotateSeq-1).Proof
		before := suite.ctx.GasMeter().GasConsumed()
		suite.Require().ErrorIs(suite.rotate(f, f.msg), types.ErrInvalidPubKeyProof)
		suite.Require().GreaterOrEqual(suite.ctx.GasMeter().GasConsumed()-before, types.DefaultPubKeyRotationCost+types.DefaultSigVerifyCostSecp256k1)
		suite.Require().Equal(types.DefaultSigVerifyCostSecp256k1, f.sigGas)
	})
	suite.Run("proof for another sequence", func() {
		f := suite.setupRotate(newPriv)
		for _, seq := range []uint64{rotateSeq, rotateSeq - 2} {
			msg := suite.rotateMsg(f.addr, suite.accountKeeper.GetAccount(suite.ctx, f.addr).GetAccountNumber(), newPriv, seq)
			suite.Require().ErrorIs(suite.rotate(f, msg), types.ErrInvalidPubKeyProof)
		}
	})
	suite.Run("hook rejects", func() {
		f := suite.setupRotate(newPriv)
		hookErr := errors.New("hook")
		suite.accountKeeper.SetPubKeyRotateHooks(rotateHookFn(func(_ context.Context, addr sdk.AccAddress, oldPk, newPk cryptotypes.PubKey) error {
			suite.Require().Equal(f.addr, addr)
			suite.Require().True(oldPk.Equals(f.oldPriv.PubKey()))
			suite.Require().True(newPk.Equals(f.newPriv.PubKey()))
			return hookErr
		}))
		suite.Require().ErrorIs(suite.rotate(f, f.msg), hookErr)
		suite.Require().True(suite.accountKeeper.GetAccount(suite.ctx, f.addr).GetPubKey().Equals(f.oldPriv.PubKey()))
	})
}

func (suite *KeeperTestSuite) disableRotation() {
	params := suite.accountKeeper.GetParams(suite.ctx)
	params.PubKeyRotationEnabled = false
	suite.Require().NoError(suite.accountKeeper.Params.Set(suite.ctx, params))
}

func (suite *KeeperTestSuite) TestRotatePubKey() {
	newPriv, err := mldsa65.GenPrivKey()
	suite.Require().NoError(err)
	f := suite.setupRotate(&newPriv)
	hookCalls := 0
	suite.accountKeeper.SetPubKeyRotateHooks(rotateHookFn(func(context.Context, sdk.AccAddress, cryptotypes.PubKey, cryptotypes.PubKey) error {
		hookCalls++
		return nil
	}))

	// Make the account a vesting account.
	base := suite.accountKeeper.GetAccount(suite.ctx, f.addr).(*types.BaseAccount)
	vacc, err := vestingtypes.NewContinuousVestingAccount(base, sdk.NewCoins(sdk.NewInt64Coin("stake", 100)), 10, 20)
	suite.Require().NoError(err)
	suite.accountKeeper.SetAccount(suite.ctx, vacc)

	before := suite.ctx.GasMeter().GasConsumed()
	suite.Require().NoError(suite.rotate(f, f.msg))
	suite.Require().GreaterOrEqual(suite.ctx.GasMeter().GasConsumed()-before, types.DefaultPubKeyRotationCost+types.DefaultSigVerifyCostMlDsa65)
	suite.Require().Equal(types.DefaultSigVerifyCostMlDsa65, f.sigGas)
	suite.Require().Equal(1, hookCalls)

	acc := suite.accountKeeper.GetAccount(suite.ctx, f.addr)
	rotated, ok := acc.(*vestingtypes.ContinuousVestingAccount)
	suite.Require().True(ok, "%T", acc)
	suite.Require().Equal(vacc.OriginalVesting, rotated.OriginalVesting)
	suite.Require().Equal(vacc.StartTime, rotated.StartTime)
	suite.Require().Equal(base.AccountNumber, acc.GetAccountNumber())
	suite.Require().Equal(rotateSeq, acc.GetSequence())
	suite.Require().True(acc.GetPubKey().Equals(newPriv.PubKey()))
	newAddr := sdk.AccAddress(newPriv.PubKey().Address())
	suite.Require().Equal([]collections.Pair[sdk.AccAddress, sdk.AccAddress]{collections.Join(newAddr, f.addr)}, suite.rekeyIndexEntries())

	var event *types.EventRotatePubKey
	for _, e := range suite.ctx.EventManager().ABCIEvents() {
		if e.Type == "cosmos.auth.v1beta1.EventRotatePubKey" {
			msg, err := sdk.ParseTypedEvent(abci.Event(e))
			suite.Require().NoError(err)
			event = msg.(*types.EventRotatePubKey)
		}
	}
	suite.Require().NotNil(event)
	suite.Require().Equal(f.addr.String(), event.Address)
	suite.Require().Equal(f.addr.String(), event.OldPubKeyAddress)
	suite.Require().Equal(newAddr.String(), event.NewPubKeyAddress)
	suite.Require().Equal(f.msg.NewPubKey.Value, event.NewPubKey.Value)
	var oldPk cryptotypes.PubKey
	suite.Require().NoError(suite.encCfg.InterfaceRegistry.UnpackAny(event.OldPubKey, &oldPk))
	suite.Require().True(oldPk.Equals(f.oldPriv.PubKey()))

	// The proof is bound to the old sequence and the key has changed.
	suite.Require().Error(suite.rotate(f, f.msg))
}
