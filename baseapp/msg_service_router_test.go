package baseapp_test

import (
	"context"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/stretchr/testify/require"

	"cosmossdk.io/depinject"
	errorsmod "cosmossdk.io/errors"
	"cosmossdk.io/log/v2"

	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/tx"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/runtime"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/testutil/testdata"
	testdata_pulsar "github.com/cosmos/cosmos-sdk/testutil/testdata/testpb"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
)

func TestRegisterMsgService(t *testing.T) {
	// Setup baseapp.
	var (
		appBuilder *runtime.AppBuilder
		registry   codectypes.InterfaceRegistry
	)
	err := depinject.Inject(
		depinject.Configs(
			makeMinimalConfig(),
			depinject.Supply(log.NewTestLogger(t)),
		), &appBuilder, &registry,
	)
	require.NoError(t, err)
	app := appBuilder.Build(dbm.NewMemDB())

	require.Panics(t, func() {
		testdata.RegisterMsgServer(
			app.MsgServiceRouter(),
			testdata.MsgServerImpl{},
		)
	})

	// Register testdata Msg services, and rerun `RegisterMsgService`.
	testdata.RegisterInterfaces(registry)

	require.NotPanics(t, func() {
		testdata.RegisterMsgServer(
			app.MsgServiceRouter(),
			testdata.MsgServerImpl{},
		)
	})
}

func TestRegisterMsgServiceTwice(t *testing.T) {
	// Setup baseapp.
	var (
		appBuilder *runtime.AppBuilder
		registry   codectypes.InterfaceRegistry
	)
	err := depinject.Inject(
		depinject.Configs(
			makeMinimalConfig(),
			depinject.Supply(log.NewTestLogger(t)),
		), &appBuilder, &registry,
	)
	require.NoError(t, err)
	db := dbm.NewMemDB()
	app := appBuilder.Build(db)
	testdata.RegisterInterfaces(registry)

	// First time registering service shouldn't panic.
	require.NotPanics(t, func() {
		testdata.RegisterMsgServer(
			app.MsgServiceRouter(),
			testdata.MsgServerImpl{},
		)
	})

	// Second time should panic.
	require.Panics(t, func() {
		testdata.RegisterMsgServer(
			app.MsgServiceRouter(),
			testdata.MsgServerImpl{},
		)
	})
}

func TestHybridHandlerByMsgName(t *testing.T) {
	// Setup baseapp and router.
	var (
		appBuilder *runtime.AppBuilder
		registry   codectypes.InterfaceRegistry
	)
	err := depinject.Inject(
		depinject.Configs(
			makeMinimalConfig(),
			depinject.Supply(log.NewTestLogger(t)),
		), &appBuilder, &registry,
	)
	require.NoError(t, err)
	db := dbm.NewMemDB()
	app := appBuilder.Build(db)
	testdata.RegisterInterfaces(registry)

	testdata.RegisterMsgServer(
		app.MsgServiceRouter(),
		testdata.MsgServerImpl{},
	)

	handler := app.MsgServiceRouter().HybridHandlerByMsgName("testpb.MsgCreateDog")

	require.NotNil(t, handler)
	require.NoError(t, app.Init())
	ctx := app.NewContext(true)
	resp := new(testdata.MsgCreateDogResponse)
	err = handler(ctx, &testdata.MsgCreateDog{
		Dog:   &testdata.Dog{Name: "Spot"},
		Owner: "me",
	}, resp)
	require.NoError(t, err)
	require.Equal(t, resp.Name, "Spot")
}

func TestMsgService(t *testing.T) {
	priv, _, _ := testdata.KeyTestPubAddr()

	var (
		appBuilder        *runtime.AppBuilder
		cdc               codec.Codec
		interfaceRegistry codectypes.InterfaceRegistry
	)
	err := depinject.Inject(
		depinject.Configs(
			makeMinimalConfig(),
			depinject.Supply(log.NewNopLogger()),
		), &appBuilder, &cdc, &interfaceRegistry,
	)
	require.NoError(t, err)
	app := appBuilder.Build(dbm.NewMemDB())

	// patch in TxConfig instead of using an output from x/auth/tx
	txConfig := authtx.NewTxConfig(cdc, authtx.DefaultSignModes)
	// set the TxDecoder in the BaseApp for minimal tx simulations
	app.SetTxDecoder(txConfig.TxDecoder())

	defaultSignMode, err := authsigning.APISignModeToInternal(txConfig.SignModeHandler().DefaultMode())
	require.NoError(t, err)

	testdata.RegisterInterfaces(interfaceRegistry)
	testdata.RegisterMsgServer(
		app.MsgServiceRouter(),
		testdata.MsgServerImpl{},
	)
	_, err = app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1})
	require.NoError(t, err)

	_, _, addr := testdata.KeyTestPubAddr()
	msg := testdata.MsgCreateDog{
		Dog:   &testdata.Dog{Name: "Spot"},
		Owner: addr.String(),
	}

	txBuilder := txConfig.NewTxBuilder()
	txBuilder.SetFeeAmount(testdata.NewTestFeeAmount())
	txBuilder.SetGasLimit(testdata.NewTestGasLimit())
	err = txBuilder.SetMsgs(&msg)
	require.NoError(t, err)

	// First round: we gather all the signer infos. We use the "set empty
	// signature" hack to do that.
	sigV2 := signing.SignatureV2{
		PubKey: priv.PubKey(),
		Data: &signing.SingleSignatureData{
			SignMode:  defaultSignMode,
			Signature: nil,
		},
		Sequence: 0,
	}

	err = txBuilder.SetSignatures(sigV2)
	require.NoError(t, err)

	// Second round: all signer infos are set, so each signer can sign.
	signerData := authsigning.SignerData{
		ChainID:       "test",
		AccountNumber: 0,
		Sequence:      0,
		PubKey:        priv.PubKey(),
	}
	sigV2, err = tx.SignWithPrivKey(
		context.TODO(), defaultSignMode, signerData,
		txBuilder, priv, txConfig, 0,
	)
	require.NoError(t, err)
	err = txBuilder.SetSignatures(sigV2)
	require.NoError(t, err)

	// Send the tx to the app
	txBytes, err := txConfig.TxEncoder()(txBuilder.GetTx())
	require.NoError(t, err)
	res, err := app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1, Txs: [][]byte{txBytes}})
	require.NoError(t, err)
	require.Equal(t, abci.CodeTypeOK, res.TxResults[0].Code, "res=%+v", res)
}

// typeBreaker blocks the type URLs in blocked and records every type URL it
// is asked about.
type typeBreaker struct {
	blocked map[string]bool
	asked   []string
}

func (b *typeBreaker) IsAllowed(_ context.Context, typeURL string) (bool, error) {
	b.asked = append(b.asked, typeURL)
	return !b.blocked[typeURL], nil
}

func newHybridTestApp(t *testing.T, cb baseapp.CircuitBreaker) *baseapp.BaseApp {
	t.Helper()
	var (
		appBuilder *runtime.AppBuilder
		registry   codectypes.InterfaceRegistry
	)
	err := depinject.Inject(
		depinject.Configs(
			makeMinimalConfig(),
			depinject.Supply(log.NewTestLogger(t)),
		), &appBuilder, &registry,
	)
	require.NoError(t, err)
	app := appBuilder.Build(dbm.NewMemDB())
	testdata.RegisterInterfaces(registry)
	app.SetCircuitBreaker(cb)
	testdata.RegisterMsgServer(app.MsgServiceRouter(), testdata.MsgServerImpl{})
	require.NoError(t, app.Init())
	return app.BaseApp
}

// TestHybridHandlerChecksRegisteredMsgType hands a hybrid handler a request
// of another type whose wire bytes decode as the handler's own msg. The
// handler must check the circuit breaker against the msg it runs, not the
// type of the request it was handed, so a tripped msg cannot run under the
// type URL of an allowed one.
func TestHybridHandlerChecksRegisteredMsgType(t *testing.T) {
	const dogURL = "/testpb.MsgCreateDog"
	cb := &typeBreaker{blocked: map[string]bool{dogURL: true}}
	app := newHybridTestApp(t, cb)
	ctx := app.NewContext(true)

	handler := app.MsgServiceRouter().HybridHandlerByMsgName(dogURL[1:])
	require.NotNil(t, handler)

	dogBz, err := (&testdata.Dog{Size_: "big", Name: "Rex"}).Marshal()
	require.NoError(t, err)
	// MsgCreateDogResponse field 1 is a string and MsgCreateDog field 1 is a
	// Dog, so these bytes decode as a MsgCreateDog for Rex.
	spoof := &testdata_pulsar.MsgCreateDogResponse{Name: string(dogBz)}
	resp := new(testdata_pulsar.MsgCreateDogResponse)
	err = handler(ctx, spoof, resp)
	require.ErrorContains(t, err, dogURL)
	require.Empty(t, resp.Name, "the tripped msg server ran")
	require.Equal(t, []string{dogURL}, cb.asked)
}

// TestHybridHandlerAfterBreakerRemoved removes the circuit breaker after a
// hybrid handler was registered under it. The handler must run the msg, not
// call the removed breaker.
func TestHybridHandlerAfterBreakerRemoved(t *testing.T) {
	app := newHybridTestApp(t, &typeBreaker{})
	app.SetCircuitBreaker(nil)

	handler := app.MsgServiceRouter().HybridHandlerByMsgName("testpb.MsgCreateDog")
	require.NotNil(t, handler)
	resp := new(testdata_pulsar.MsgCreateDogResponse)
	msg := &testdata_pulsar.MsgCreateDog{Dog: &testdata_pulsar.Dog{Name: "Spot"}}
	require.NoError(t, handler(app.NewContext(true), msg, resp))
	require.Equal(t, "Spot", resp.Name)
}

// TestHybridHandlerBreakerInstalledLater installs the circuit breaker after
// the hybrid handler was registered without one. The handler must check the
// breaker the app installed, as the routed handler does.
func TestHybridHandlerBreakerInstalledLater(t *testing.T) {
	const dogURL = "/testpb.MsgCreateDog"
	app := newHybridTestApp(t, nil)
	app.SetCircuitBreaker(&typeBreaker{blocked: map[string]bool{dogURL: true}})

	handler := app.MsgServiceRouter().HybridHandlerByMsgName(dogURL[1:])
	require.NotNil(t, handler)
	resp := new(testdata_pulsar.MsgCreateDogResponse)
	msg := &testdata_pulsar.MsgCreateDog{Dog: &testdata_pulsar.Dog{Name: "Spot"}}
	require.ErrorContains(t, handler(app.NewContext(true), msg, resp), dogURL)
	require.Empty(t, resp.Name, "the tripped msg server ran")
}

// TestRouterRefusalIsRegisteredError trips a msg on a breaker that answers
// false with no error. Both the routed and the hybrid handler must refuse it
// with sdkerrors.ErrCircuitBreakerTripped, so the refusal reaches the client
// under its own codespace and code instead of as an internal error.
func TestRouterRefusalIsRegisteredError(t *testing.T) {
	const dogURL = "/testpb.MsgCreateDog"
	app := newHybridTestApp(t, &typeBreaker{blocked: map[string]bool{dogURL: true}})
	ctx := app.NewContext(true)

	msg := &testdata.MsgCreateDog{Dog: &testdata.Dog{Name: "Spot"}, Owner: "owner"}
	_, err := app.MsgServiceRouter().Handler(msg)(ctx, msg)
	require.ErrorIs(t, err, sdkerrors.ErrCircuitBreakerTripped)
	require.ErrorContains(t, err, dogURL)
	codespace, code, _ := errorsmod.ABCIInfo(err, false)
	require.Equal(t, sdkerrors.ErrCircuitBreakerTripped.Codespace(), codespace)
	require.Equal(t, sdkerrors.ErrCircuitBreakerTripped.ABCICode(), code)

	handler := app.MsgServiceRouter().HybridHandlerByMsgName(dogURL[1:])
	err = handler(ctx, &testdata_pulsar.MsgCreateDog{Dog: &testdata_pulsar.Dog{Name: "Spot"}}, new(testdata_pulsar.MsgCreateDogResponse))
	require.ErrorIs(t, err, sdkerrors.ErrCircuitBreakerTripped)
	require.ErrorContains(t, err, dogURL)
}

// TestRouterCheckMsgsAllowed checks the router's breaker against msgs before
// any of them runs, and passes everything when no breaker is set.
func TestRouterCheckMsgsAllowed(t *testing.T) {
	const dogURL = "/testpb.MsgCreateDog"
	msgs := []sdk.Msg{&testdata.TestMsg{}, &testdata.MsgCreateDog{Dog: &testdata.Dog{Name: "Spot"}}}

	app := newHybridTestApp(t, nil)
	require.NoError(t, app.MsgServiceRouter().CheckMsgsAllowed(app.NewContext(true), msgs))

	cb := &typeBreaker{blocked: map[string]bool{dogURL: true}}
	app.SetCircuitBreaker(cb)
	err := app.MsgServiceRouter().CheckMsgsAllowed(app.NewContext(true), msgs)
	require.ErrorIs(t, err, sdkerrors.ErrCircuitBreakerTripped)
	require.ErrorContains(t, err, dogURL)
	require.Equal(t, []string{sdk.MsgTypeURL(msgs[0]), dogURL}, cb.asked)
}

// gasBreaker allows every msg and charges gas on the context it is given, as
// a breaker that reads state on the caller's gas meter does.
type gasBreaker struct{}

func (gasBreaker) IsAllowed(ctx context.Context, _ string) (bool, error) {
	sdk.UnwrapSDKContext(ctx).GasMeter().ConsumeGas(1000, "breaker read")
	return true, nil
}

// TestCheckMsgsAllowedChargesNoGas requires CheckMsgsAllowed to leave the
// caller's gas meter as it was, even for a breaker that charges gas, so gov
// and group submission and the check BaseApp runs before the ante handler use
// the same gas as without the check.
func TestCheckMsgsAllowedChargesNoGas(t *testing.T) {
	app := newHybridTestApp(t, gasBreaker{})
	msgs := []sdk.Msg{&testdata.TestMsg{}, &testdata.MsgCreateDog{Dog: &testdata.Dog{Name: "Spot"}}}
	meter := storetypes.NewGasMeter(10_000)
	meter.ConsumeGas(7, "before")
	ctx := app.NewContext(true).WithGasMeter(meter)

	require.NoError(t, app.MsgServiceRouter().CheckMsgsAllowed(ctx, msgs))
	require.NoError(t, baseapp.CheckMsgsAllowed(ctx, gasBreaker{}, msgs))
	require.Equal(t, storetypes.Gas(7), meter.GasConsumed())
}
