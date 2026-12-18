package auth_test

import (
	"math/rand"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/stretchr/testify/require"

	appv1alpha1 "cosmossdk.io/api/cosmos/app/v1alpha1"
	txconfigv1 "cosmossdk.io/api/cosmos/tx/config/v1"
	"cosmossdk.io/core/appconfig"
	"cosmossdk.io/depinject"
	errorsmod "cosmossdk.io/errors"
	"cosmossdk.io/log/v2"
	sdkmath "cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/runtime"
	"github.com/cosmos/cosmos-sdk/testutil/configurator"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	_ "github.com/cosmos/cosmos-sdk/x/auth"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	authkeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"
	authsims "github.com/cosmos/cosmos-sdk/x/auth/simulation"
	_ "github.com/cosmos/cosmos-sdk/x/auth/tx/config"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	_ "github.com/cosmos/cosmos-sdk/x/authz/module"
	_ "github.com/cosmos/cosmos-sdk/x/bank"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	_ "github.com/cosmos/cosmos-sdk/x/consensus"
	_ "github.com/cosmos/cosmos-sdk/x/distribution"
	_ "github.com/cosmos/cosmos-sdk/x/gov"
	govkeeper "github.com/cosmos/cosmos-sdk/x/gov/keeper"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	_ "github.com/cosmos/cosmos-sdk/x/mint"
	_ "github.com/cosmos/cosmos-sdk/x/staking"
)

type rotateFixture struct {
	app        *runtime.App
	ak         authkeeper.AccountKeeper
	bk         bankkeeper.Keeper
	gk         *govkeeper.Keeper
	txConfig   client.TxConfig
	alice, bob cryptotypes.PrivKey
	blockTime  time.Time
}

// setupRotate starts an app with pubkey rotation enabled and two funded
// accounts. alice delegates to the only validator. opt, if set, runs after
// the app's own baseapp options.
func setupRotate(t *testing.T, opt func(f *rotateFixture, app *baseapp.BaseApp)) *rotateFixture {
	t.Helper()
	f := &rotateFixture{alice: secp256k1.GenPrivKey(), bob: secp256k1.GenPrivKey(), blockTime: time.Now().UTC()}
	startup := simtestutil.DefaultStartUpConfig()
	coins := sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, sdkmath.NewInt(1e12)))
	startup.GenesisAccounts = nil
	for _, priv := range []cryptotypes.PrivKey{f.alice, f.bob} {
		acc := authtypes.NewBaseAccountWithAddress(sdk.AccAddress(priv.PubKey().Address()))
		startup.GenesisAccounts = append(startup.GenesisAccounts, simtestutil.GenesisAccount{GenesisAccount: acc, Coins: coins})
	}
	txModule := configurator.TxModule()
	if opt != nil {
		// opt replaces the ante and post handlers.
		txModule = func(c *configurator.Config) {
			c.ModuleConfigs["tx"] = &appv1alpha1.ModuleConfig{
				Name:   "tx",
				Config: appconfig.WrapAny(&txconfigv1.Config{SkipAnteHandler: true, SkipPostHandler: true}),
			}
		}
		startup.BaseAppOption = func(app *baseapp.BaseApp) { opt(f, app) }
	}
	var err error
	f.app, err = simtestutil.SetupWithConfiguration(
		depinject.Configs(
			configurator.NewAppConfig(
				configurator.AuthModule(),
				configurator.BankModule(),
				configurator.StakingModule(),
				txModule,
				configurator.ConsensusModule(),
				configurator.GovModule(),
				configurator.DistributionModule(),
				configurator.MintModule(),
				configurator.AuthzModule(),
			),
			depinject.Supply(log.NewNopLogger()),
		),
		startup, &f.ak, &f.bk, &f.gk, &f.txConfig,
	)
	require.NoError(t, err)

	_, err = f.app.Commit()
	require.NoError(t, err)
	// The next FinalizeBlock keeps these writes.
	ctx := f.app.NewNextBlockContext(cmtproto.Header{Height: f.app.LastBlockHeight() + 1})
	params := f.ak.GetParams(ctx)
	params.PubKeyRotationEnabled = true
	require.NoError(t, f.ak.Params.Set(ctx, params))
	return f
}

func addr(priv cryptotypes.PrivKey) sdk.AccAddress { return sdk.AccAddress(priv.PubKey().Address()) }

// rotateMsg rotates account to newPriv with a proof bound to account's current
// sequence plus seqOffset.
func (f *rotateFixture) rotateMsg(t *testing.T, account sdk.AccAddress, newPriv cryptotypes.PrivKey, seqOffset uint64) *authtypes.MsgRotatePubKey {
	t.Helper()
	ctx := f.app.NewContext(true)
	acc := f.ak.GetAccount(ctx, account)
	var accNum, seq uint64
	if acc != nil {
		accNum, seq = acc.GetAccountNumber(), acc.GetSequence()
	}
	proof, err := authsims.SignRotatePubKeyProof(ctx, f.txConfig.SignModeHandler(), signing.SignMode_SIGN_MODE_DIRECT,
		f.app.ChainID(), accNum, account.String(), newPriv, seq+seqOffset)
	require.NoError(t, err)
	pkAny, err := codectypes.NewAnyWithValue(newPriv.PubKey())
	require.NoError(t, err)
	return &authtypes.MsgRotatePubKey{Address: account.String(), NewPubKey: pkAny, Proof: proof}
}

// tx signs msgs for account with priv at the account's current sequence.
func (f *rotateFixture) tx(t *testing.T, account sdk.AccAddress, priv cryptotypes.PrivKey, msgs ...sdk.Msg) sdk.Tx {
	t.Helper()
	acc := f.ak.GetAccount(f.app.NewContext(true), account)
	tx, err := simtestutil.GenSignedMockTx(rand.New(rand.NewSource(1)), f.txConfig, msgs, nil, simtestutil.DefaultGenTxGas,
		f.app.ChainID(), []uint64{acc.GetAccountNumber()}, []uint64{acc.GetSequence()}, priv)
	require.NoError(t, err)
	return tx
}

// deliver runs txs in a block that ends after advance, commits it and returns
// each tx's error.
func (f *rotateFixture) deliver(t *testing.T, advance time.Duration, txs ...sdk.Tx) []error {
	t.Helper()
	var bzs [][]byte
	for _, tx := range txs {
		bz, err := f.txConfig.TxEncoder()(tx)
		require.NoError(t, err)
		bzs = append(bzs, bz)
	}
	f.blockTime = f.blockTime.Add(advance)
	res, err := f.app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: f.app.LastBlockHeight() + 1, Time: f.blockTime, Txs: bzs})
	require.NoError(t, err)
	_, err = f.app.Commit()
	require.NoError(t, err)
	errs := make([]error, len(res.TxResults))
	for i, r := range res.TxResults {
		if r.Code != 0 {
			errs[i] = errorsmod.ABCIError(r.Codespace, r.Code, r.Log)
		}
	}
	return errs
}

func (f *rotateFixture) pubKey(account sdk.AccAddress) cryptotypes.PubKey {
	return f.ak.GetAccount(f.app.NewContext(true), account).GetPubKey()
}

func TestRotatePubKey(t *testing.T) {
	f := setupRotate(t, nil)
	alice, bob := addr(f.alice), addr(f.bob)
	newPriv := secp256k1.GenPrivKey()
	send := func(from sdk.AccAddress) *banktypes.MsgSend {
		return banktypes.NewMsgSend(from, bob, sdk.NewCoins(sdk.NewInt64Coin(sdk.DefaultBondDenom, 1)))
	}
	// Store alice's key.
	require.Equal(t, []error{nil}, f.deliver(t, time.Second, f.tx(t, alice, f.alice, send(alice))))

	rotateTx := f.tx(t, alice, f.alice, f.rotateMsg(t, alice, newPriv, 0))
	bz, err := f.txConfig.TxEncoder()(rotateTx)
	require.NoError(t, err)
	_, _, err = f.app.Simulate(bz)
	require.NoError(t, err)
	require.Equal(t, []error{nil}, f.deliver(t, time.Second, rotateTx))
	require.True(t, f.pubKey(alice).Equals(newPriv.PubKey()))

	// The old key can no longer sign, the new one can.
	require.ErrorIs(t, f.deliver(t, time.Second, rotateTx)[0], sdkerrors.ErrInvalidPubKey)
	require.ErrorIs(t, f.deliver(t, time.Second, f.tx(t, alice, f.alice, send(alice)))[0], sdkerrors.ErrInvalidPubKey)
	require.Equal(t, []error{nil}, f.deliver(t, time.Second, f.tx(t, alice, newPriv, send(alice))))

	// A proof expires once the account sends another ordered tx.
	bobPriv := secp256k1.GenPrivKey()
	stale := f.rotateMsg(t, bob, bobPriv, 0)
	require.Equal(t, []error{nil}, f.deliver(t, time.Second, f.tx(t, bob, f.bob, send(bob))))
	require.ErrorIs(t, f.deliver(t, time.Second, f.tx(t, bob, f.bob, stale))[0], authtypes.ErrInvalidPubKeyProof)

	// Rotation must be the only message of an ordered tx.
	bundled := f.tx(t, bob, f.bob, f.rotateMsg(t, bob, bobPriv, 0), send(bob))
	require.ErrorIs(t, f.deliver(t, time.Second, bundled)[0], authtypes.ErrRotateNotTopLevel)
	txb, err := f.txConfig.WrapTxBuilder(f.tx(t, bob, f.bob, f.rotateMsg(t, bob, bobPriv, 0)))
	require.NoError(t, err)
	txb.SetUnordered(true)
	txb.SetTimeoutTimestamp(f.blockTime.Add(time.Minute))
	require.ErrorIs(t, f.deliver(t, time.Second, txb.GetTx())[0], sdkerrors.ErrInvalidRequest)
	require.True(t, f.pubKey(bob).Equals(f.bob.PubKey()))

	// authz MsgExec cannot dispatch it.
	grant, err := authz.NewMsgGrant(bob, alice, authz.NewGenericAuthorization(sdk.MsgTypeURL(&authtypes.MsgRotatePubKey{})), nil)
	require.NoError(t, err)
	require.Equal(t, []error{nil}, f.deliver(t, time.Second, f.tx(t, bob, f.bob, grant)))
	exec := authz.NewMsgExec(alice, []sdk.Msg{f.rotateMsg(t, bob, bobPriv, 0)})
	require.ErrorIs(t, f.deliver(t, time.Second, f.tx(t, alice, newPriv, &exec))[0], authtypes.ErrRotateNotTopLevel)
	require.True(t, f.pubKey(bob).Equals(f.bob.PubKey()))
}

// TestRotatePubKeyGovProposal checks that a passed proposal cannot dispatch
// MsgRotatePubKey.
func TestRotatePubKeyGovProposal(t *testing.T) {
	f := setupRotate(t, nil)
	alice := addr(f.alice)
	govAddr := authtypes.NewModuleAddress(govtypes.ModuleName)
	submit, err := govv1.NewMsgSubmitProposal(
		[]sdk.Msg{f.rotateMsg(t, govAddr, secp256k1.GenPrivKey(), 0)},
		sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, govv1.DefaultMinDepositTokens)),
		alice.String(), "", "rotate", "rotate the gov account key", false,
	)
	require.NoError(t, err)
	require.Equal(t, []error{nil}, f.deliver(t, time.Second, f.tx(t, alice, f.alice, submit)))
	vote := govv1.NewMsgVote(alice, 1, govv1.OptionYes, "")
	require.Equal(t, []error{nil}, f.deliver(t, time.Second, f.tx(t, alice, f.alice, vote)))
	f.deliver(t, govv1.DefaultPeriod)

	proposal, err := f.gk.Proposals.Get(f.app.NewContext(true), 1)
	require.NoError(t, err)
	require.Equal(t, govv1.StatusFailed, proposal.Status)
	require.Contains(t, proposal.FailedReason, authtypes.ErrRotateNotTopLevel.Error())
}

// TestRotatePubKeyCustomAnte checks a rotation through NewAnteHandler with a
// nil SigGasConsumer, and that a post handler cannot run the message again.
func TestRotatePubKeyCustomAnte(t *testing.T) {
	setAnte := func(f *rotateFixture, app *baseapp.BaseApp) {
		anteHandler, err := ante.NewAnteHandler(ante.HandlerOptions{
			AccountKeeper: f.ak, BankKeeper: f.bk, SignModeHandler: f.txConfig.SignModeHandler(),
		})
		if err != nil {
			panic(err)
		}
		app.SetAnteHandler(anteHandler)
	}

	f := setupRotate(t, setAnte)
	alice, newPriv := addr(f.alice), secp256k1.GenPrivKey()
	require.Equal(t, []error{nil}, f.deliver(t, time.Second, f.tx(t, alice, f.alice, f.rotateMsg(t, alice, newPriv, 0))))
	require.True(t, f.pubKey(alice).Equals(newPriv.PubKey()))

	f = setupRotate(t, func(f *rotateFixture, app *baseapp.BaseApp) {
		setAnte(f, app)
		app.SetPostHandler(func(ctx sdk.Context, tx sdk.Tx, _, _ bool) (sdk.Context, error) {
			for _, msg := range tx.GetMsgs() {
				if _, err := app.MsgServiceRouter().Handler(msg)(ctx, msg); err != nil {
					return ctx, err
				}
			}
			return ctx, nil
		})
	})
	alice = addr(f.alice)
	err := f.deliver(t, time.Second, f.tx(t, alice, f.alice, f.rotateMsg(t, alice, newPriv, 0)))[0]
	require.ErrorIs(t, err, authtypes.ErrRotateNotTopLevel)
	require.True(t, f.pubKey(alice).Equals(f.alice.PubKey()))
}
