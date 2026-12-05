package baseapp_test

import (
	"context"
	"errors"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/stretchr/testify/require"

	errorsmod "cosmossdk.io/errors"

	"github.com/cosmos/cosmos-sdk/baseapp"
	baseapptestutil "github.com/cosmos/cosmos-sdk/baseapp/testutil"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/types/mempool"
	"github.com/cosmos/cosmos-sdk/x/authz"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// setBreaker refuses the type URLs in the set and allows every other one.
type setBreaker map[string]bool

func (b setBreaker) IsAllowed(_ context.Context, typeURL string) (bool, error) {
	return !b[typeURL], nil
}

// errBreaker answers every type URL with allowed and err.
type errBreaker struct {
	allowed bool
	err     error
}

func (b errBreaker) IsAllowed(context.Context, string) (bool, error) { return b.allowed, b.err }

var (
	cbGrantee = sdk.AccAddress("grantee_____________")
	cbSend    = &banktypes.MsgSend{}
	cbDeleg   = &stakingtypes.MsgDelegate{}
)

// checkAllowed runs baseapp.CheckMsgsAllowed on an empty context.
func checkAllowed(breaker baseapp.CircuitBreaker, msgs ...sdk.Msg) error {
	return baseapp.CheckMsgsAllowed(sdk.Context{}, breaker, msgs)
}

func cbExec(msgs ...sdk.Msg) *authz.MsgExec {
	m := authz.NewMsgExec(cbGrantee, msgs)
	return &m
}

func cbProposal(t *testing.T, msgs ...sdk.Msg) *govv1.MsgSubmitProposal {
	t.Helper()
	m, err := govv1.NewMsgSubmitProposal(msgs, nil, cbGrantee.String(), "", "title", "summary", false)
	require.NoError(t, err)
	return m
}

func TestCheckMsgsAllowedTopLevel(t *testing.T) {
	breaker := setBreaker{sdk.MsgTypeURL(cbSend): true}

	require.NoError(t, checkAllowed(breaker, cbDeleg))
	require.ErrorIs(t, checkAllowed(breaker, cbSend), sdkerrors.ErrCircuitBreakerTripped)
	require.ErrorIs(t, checkAllowed(breaker, cbDeleg, cbSend), sdkerrors.ErrCircuitBreakerTripped)
}

func TestCheckMsgsAllowedNested(t *testing.T) {
	breaker := setBreaker{sdk.MsgTypeURL(cbSend): true}

	require.NoError(t, checkAllowed(breaker, cbExec(cbDeleg)))
	require.ErrorIs(t, checkAllowed(breaker, cbExec(cbSend)), sdkerrors.ErrCircuitBreakerTripped)
	require.ErrorIs(t, checkAllowed(breaker, cbExec(cbDeleg, cbSend)), sdkerrors.ErrCircuitBreakerTripped)
	require.ErrorIs(t, checkAllowed(breaker, cbExec(cbExec(cbExec(cbSend)))), sdkerrors.ErrCircuitBreakerTripped)

	// a disabled msg after an allowed wrapper in the same list is still
	// checked, at the top level and inside another wrapper
	require.ErrorIs(t, checkAllowed(breaker, cbExec(cbDeleg), cbSend), sdkerrors.ErrCircuitBreakerTripped)
	require.ErrorIs(t, checkAllowed(breaker, cbExec(cbExec(cbDeleg), cbSend)), sdkerrors.ErrCircuitBreakerTripped)
	require.ErrorIs(t, checkAllowed(breaker, cbProposal(t, cbExec(cbDeleg), cbSend)), sdkerrors.ErrCircuitBreakerTripped)

	// disabling MsgExec itself blocks the wrapper, at the top level and nested
	// inside another wrapper
	breaker = setBreaker{sdk.MsgTypeURL(&authz.MsgExec{}): true}
	require.ErrorIs(t, checkAllowed(breaker, cbExec(cbDeleg)), sdkerrors.ErrCircuitBreakerTripped)
	require.ErrorIs(t, checkAllowed(breaker, cbProposal(t, cbExec(cbDeleg))), sdkerrors.ErrCircuitBreakerTripped)
	require.ErrorIs(t, checkAllowed(breaker, cbProposal(t, cbProposal(t, cbExec(cbDeleg)))), sdkerrors.ErrCircuitBreakerTripped)
}

// countBreaker allows every type URL except blocked and counts the lookups
// for each one.
type countBreaker struct {
	blocked string
	calls   map[string]int
}

func (b *countBreaker) IsAllowed(_ context.Context, typeURL string) (bool, error) {
	b.calls[typeURL]++
	return typeURL != b.blocked, nil
}

// TestCheckMsgsAllowedLooksUpEachTypeOnce covers a tx of many nested msgs of
// one type: the breaker is asked about each type URL once, and a blocked type
// that appears after many allowed msgs is still refused.
func TestCheckMsgsAllowedLooksUpEachTypeOnce(t *testing.T) {
	inner := make([]sdk.Msg, 99)
	for i := range inner {
		inner[i] = cbDeleg
	}
	outer := make([]sdk.Msg, 50)
	for i := range outer {
		outer[i] = cbExec(inner...)
	}

	b := &countBreaker{calls: map[string]int{}}
	require.NoError(t, checkAllowed(b, outer...))
	require.Equal(t, map[string]int{sdk.MsgTypeURL(&authz.MsgExec{}): 1, sdk.MsgTypeURL(cbDeleg): 1}, b.calls)

	b = &countBreaker{blocked: sdk.MsgTypeURL(cbSend), calls: map[string]int{}}
	require.ErrorIs(t, checkAllowed(b, append(outer, cbExec(cbSend))...), sdkerrors.ErrCircuitBreakerTripped)
	require.Equal(t, 1, b.calls[sdk.MsgTypeURL(cbSend)])

	// each call starts with no remembered answers
	b = &countBreaker{calls: map[string]int{}}
	require.NoError(t, checkAllowed(b, cbDeleg))
	require.NoError(t, checkAllowed(b, cbDeleg))
	require.Equal(t, 2, b.calls[sdk.MsgTypeURL(cbDeleg)])
}

// A wrapper exposing GetMsgs, such as gov v1 MsgSubmitProposal, is opened even
// when the breaker allows the wrapper itself.
func TestCheckMsgsAllowedOpensGetMsgsWrappers(t *testing.T) {
	breaker := setBreaker{sdk.MsgTypeURL(cbSend): true}

	require.NoError(t, checkAllowed(breaker, cbProposal(t, cbDeleg)))
	require.NoError(t, checkAllowed(breaker, cbProposal(t)))
	require.ErrorIs(t, checkAllowed(breaker, cbProposal(t, cbSend)), sdkerrors.ErrCircuitBreakerTripped)
	require.ErrorIs(t, checkAllowed(breaker, cbProposal(t, cbDeleg, cbSend)), sdkerrors.ErrCircuitBreakerTripped)
	require.ErrorIs(t, checkAllowed(breaker, cbProposal(t, cbExec(cbSend))), sdkerrors.ErrCircuitBreakerTripped)
	require.ErrorIs(t, checkAllowed(breaker, cbExec(cbProposal(t, cbSend))), sdkerrors.ErrCircuitBreakerTripped)
}

// The check descends as deep as the tx decoder unpacks Any values, through
// GetMessages and GetMsgs wrappers alike, and refuses msgs nested deeper.
func TestCheckMsgsAllowedDepthLimit(t *testing.T) {
	var msg sdk.Msg = cbDeleg
	for range codectypes.MaxUnpackAnyRecursionDepth {
		msg = cbExec(msg)
	}
	require.NoError(t, checkAllowed(setBreaker{}, msg))
	require.ErrorIs(t, checkAllowed(setBreaker{}, cbExec(msg)), sdkerrors.ErrInvalidRequest)

	msg = cbDeleg
	for range codectypes.MaxUnpackAnyRecursionDepth {
		msg = cbProposal(t, msg)
	}
	require.NoError(t, checkAllowed(setBreaker{}, msg))
	require.ErrorIs(t, checkAllowed(setBreaker{}, cbProposal(t, msg)), sdkerrors.ErrInvalidRequest)
}

// A breaker error refuses the msgs with that error, whether the breaker
// reports allowed or not, so the check fails closed and keeps the breaker's
// codespace.
func TestCheckMsgsAllowedFailsClosedOnBreakerError(t *testing.T) {
	boom := errors.New("store unavailable")
	for _, allowed := range []bool{true, false} {
		err := checkAllowed(errBreaker{allowed, boom}, cbDeleg)
		require.ErrorIs(t, err, boom, "allowed=%t", allowed)
		require.Equal(t, boom, err, "allowed=%t: the breaker error must be returned unwrapped", allowed)
	}
}

var errUnpack = errors.New("cannot unpack inner msgs")

// badGetMessages and badGetMsgs are wrappers whose inner msgs cannot be read.
type (
	badGetMessages struct{ *banktypes.MsgSend }
	badGetMsgs     struct{ *banktypes.MsgSend }
)

func (badGetMessages) GetMessages() ([]sdk.Msg, error) { return nil, errUnpack }
func (badGetMsgs) GetMsgs() ([]sdk.Msg, error)         { return nil, errUnpack }

// A wrapper the check cannot open is refused, since it might wrap a disabled
// msg.
func TestCheckMsgsAllowedRejectsUnopenableWrapper(t *testing.T) {
	for _, msg := range []sdk.Msg{badGetMessages{cbSend}, badGetMsgs{cbSend}, cbExec(badGetMsgs{cbSend})} {
		require.ErrorIs(t, checkAllowed(setBreaker{}, msg), errUnpack)
	}
}

// bothWrapper exposes msgs through both GetMessages and GetMsgs.
type bothWrapper struct {
	*stakingtypes.MsgDelegate
	messages, msgs []sdk.Msg
}

func (w bothWrapper) GetMessages() ([]sdk.Msg, error) { return w.messages, nil }
func (w bothWrapper) GetMsgs() ([]sdk.Msg, error)     { return w.msgs, nil }

// A wrapper exposing both methods has both lists checked, so a disabled msg
// cannot hide in either one.
func TestCheckMsgsAllowedOpensBothWrapperLists(t *testing.T) {
	breaker := setBreaker{sdk.MsgTypeURL(cbSend): true}

	require.NoError(t, checkAllowed(breaker, bothWrapper{cbDeleg, []sdk.Msg{cbDeleg}, []sdk.Msg{cbDeleg}}))
	require.ErrorIs(t, checkAllowed(breaker, bothWrapper{cbDeleg, []sdk.Msg{cbSend}, nil}), sdkerrors.ErrCircuitBreakerTripped)
	require.ErrorIs(t, checkAllowed(breaker, bothWrapper{cbDeleg, nil, []sdk.Msg{cbSend}}), sdkerrors.ErrCircuitBreakerTripped)
	require.ErrorIs(t, checkAllowed(breaker, bothWrapper{cbDeleg, []sdk.Msg{cbDeleg}, []sdk.Msg{cbSend}}), sdkerrors.ErrCircuitBreakerTripped)
	require.ErrorIs(t, checkAllowed(breaker, bothWrapper{cbDeleg, []sdk.Msg{cbSend}, []sdk.Msg{cbDeleg}}), sdkerrors.ErrCircuitBreakerTripped)
}

// anteRecorder is an ante handler that records the exec mode of every call and
// counts its calls in the store under anteCountKey, the way a real ante
// handler charges a fee and uses a sequence.
type anteRecorder struct{ modes []sdk.ExecMode }

var anteCountKey = []byte("ante-count")

func (r *anteRecorder) handle(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) {
	r.modes = append(r.modes, ctx.ExecMode())
	store := ctx.KVStore(capKey1)
	n := byte(0)
	if bz := store.Get(anteCountKey); len(bz) == 1 {
		n = bz[0]
	}
	store.Set(anteCountKey, []byte{n + 1})
	ctx.GasMeter().ConsumeGas(100, "ante")
	return ctx, nil
}

// anteCount returns how many ante handler calls wrote to the state of ctx.
func anteCount(ctx sdk.Context) int {
	bz := ctx.KVStore(capKey1).Get(anteCountKey)
	if len(bz) != 1 {
		return 0
	}
	return int(bz[0])
}

// newBreakerSuite returns a BaseAppSuite with an anteRecorder as its ante
// handler, the counter msg server and the given breaker and options.
func newBreakerSuite(t *testing.T, breaker baseapp.CircuitBreaker, opts ...func(*baseapp.BaseApp)) (*BaseAppSuite, *anteRecorder) {
	t.Helper()
	rec := &anteRecorder{}
	opts = append(opts, func(app *baseapp.BaseApp) { app.SetAnteHandler(rec.handle) })
	suite := NewBaseAppSuite(t, opts...)
	baseapptestutil.RegisterCounterServer(suite.baseApp.MsgServiceRouter(), NoopCounterServerImpl{})
	suite.baseApp.SetCircuitBreaker(breaker)
	_, err := suite.baseApp.InitChain(&abci.RequestInitChain{ConsensusParams: &cmtproto.ConsensusParams{}})
	require.NoError(t, err)
	return suite, rec
}

// TestRunTxBreakerCheckExecModes trips MsgCounter after a tx holding it
// entered the mempool. CheckTx, ReCheckTx, Simulate and PrepareProposal
// refuse the tx before the ante handler runs, so it pays no fee and uses no
// sequence, and ReCheckTx evicts it from the mempool. ProcessProposal skips
// the check and accepts a block holding the tx, so a proposer whose mempool
// bypasses runTx cannot stop blocks from committing. FinalizeBlock skips the
// check: the ante handler runs, and the router refuses the msg after it, so
// the tx pays its fee and uses its sequence and its signed bytes cannot run
// again once the trip is reset.
func TestRunTxBreakerCheckExecModes(t *testing.T) {
	counterURL := sdk.MsgTypeURL(&baseapptestutil.MsgCounter{})
	breaker := setBreaker{}
	pool := mempool.NewSenderNonceMempool(mempool.SenderNonceMaxTxOpt(5000))
	suite, rec := newBreakerSuite(t, breaker, baseapp.SetMempool(pool))
	app := suite.baseApp

	tx := newTxCounter(t, suite.txConfig, 0, 1)
	bz, err := suite.txConfig.TxEncoder()(tx)
	require.NoError(t, err)
	requireTripped := func(err error, mode string) {
		t.Helper()
		require.ErrorIs(t, err, sdkerrors.ErrCircuitBreakerTripped, mode)
		require.ErrorContains(t, err, counterURL, mode)
	}
	requireTrippedCode := func(code uint32, codespace, log, mode string) {
		t.Helper()
		require.Equal(t, sdkerrors.ErrCircuitBreakerTripped.ABCICode(), code, "%s: %s", mode, log)
		require.Equal(t, sdkerrors.ErrCircuitBreakerTripped.Codespace(), codespace, "%s: %s", mode, log)
		require.Contains(t, log, counterURL, mode)
	}

	// before the trip the tx enters the mempool
	res, err := app.CheckTx(&abci.RequestCheckTx{Tx: bz, Type: abci.CheckTxType_New})
	require.NoError(t, err)
	require.Zero(t, res.Code, res.Log)
	require.Equal(t, 1, pool.CountTx())
	require.Equal(t, []sdk.ExecMode{sdk.ExecModeCheck}, rec.modes)
	rec.modes = nil

	breaker[counterURL] = true

	res, err = app.CheckTx(&abci.RequestCheckTx{Tx: bz, Type: abci.CheckTxType_Recheck})
	require.NoError(t, err)
	requireTrippedCode(res.Code, res.Codespace, res.Log, "ReCheckTx")
	require.Zero(t, pool.CountTx(), "ReCheckTx must evict the tripped tx")

	res, err = app.CheckTx(&abci.RequestCheckTx{Tx: bz, Type: abci.CheckTxType_New})
	require.NoError(t, err)
	requireTrippedCode(res.Code, res.Codespace, res.Log, "CheckTx")
	require.Zero(t, pool.CountTx(), "CheckTx must not admit the tripped tx")
	require.Equal(t, 1, anteCount(getCheckStateCtx(app)), "only the pre-trip CheckTx may reach the ante handler")

	_, _, err = app.Simulate(bz)
	requireTripped(err, "Simulate")

	// a proposer whose mempool still holds the tx leaves it out of its
	// proposal
	require.NoError(t, pool.Insert(sdk.Context{}, tx, mempool.InsertOption{}))
	prep, err := app.PrepareProposal(&abci.RequestPrepareProposal{MaxTxBytes: 1000, Height: 1})
	require.NoError(t, err)
	require.Empty(t, prep.Txs, "PrepareProposal must leave the tripped tx out")

	require.Empty(t, rec.modes, "the ante handler must not run for a tripped tx before ProcessProposal")

	// a proposal holding the tx is accepted, so a proposer that skipped the
	// check cannot stop the block from committing
	proc, err := app.ProcessProposal(&abci.RequestProcessProposal{Txs: [][]byte{bz}, Height: 1})
	require.NoError(t, err)
	require.Equal(t, abci.ResponseProcessProposal_ACCEPT, proc.Status)
	require.Equal(t, []sdk.ExecMode{sdk.ExecModeProcessProposal}, rec.modes, "ProcessProposal must skip the check and run the ante handler")
	rec.modes = nil

	// FinalizeBlock runs the ante handler, then the router refuses the msg
	fin, err := app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1, Txs: [][]byte{bz}})
	require.NoError(t, err)
	r := fin.TxResults[0]
	requireTrippedCode(r.Code, r.Codespace, r.Log, "FinalizeBlock")
	require.Equal(t, []sdk.ExecMode{sdk.ExecModeFinalize}, rec.modes, "FinalizeBlock must run the ante handler before the router refuses")
	require.Equal(t, 1, anteCount(getFinalizeBlockStateCtx(app)), "FinalizeBlock must keep the ante handler's writes")
}

// TestRunTxBreakerCheckNestedMsgs refuses, at CheckTx and before the ante
// handler, a tx whose tripped msg sits inside an authz MsgExec or a gov
// proposal, while the wrappers themselves are allowed.
func TestRunTxBreakerCheckNestedMsgs(t *testing.T) {
	counter := &baseapptestutil.MsgCounter{Counter: 1, Signer: cbGrantee.String()}
	counterURL := sdk.MsgTypeURL(counter)
	suite, rec := newBreakerSuite(t, setBreaker{counterURL: true})
	registry := suite.cdc.InterfaceRegistry()
	authz.RegisterInterfaces(registry)
	govv1.RegisterInterfaces(registry)
	authz.RegisterMsgServer(suite.baseApp.MsgServiceRouter(), &authz.UnimplementedMsgServer{})
	govv1.RegisterMsgServer(suite.baseApp.MsgServiceRouter(), &govv1.UnimplementedMsgServer{})

	exec := authz.NewMsgExec(cbGrantee, []sdk.Msg{counter})
	deposit := sdk.NewCoins(sdk.NewInt64Coin("stake", 1))
	submit, err := govv1.NewMsgSubmitProposal([]sdk.Msg{counter}, deposit, cbGrantee.String(), "", "title", "summary", false)
	require.NoError(t, err)

	for name, msg := range map[string]sdk.Msg{"authz MsgExec": &exec, "gov MsgSubmitProposal": submit} {
		builder := suite.txConfig.NewTxBuilder()
		require.NoError(t, builder.SetMsgs(msg))
		setTxSignature(t, builder, 0)
		bz, err := suite.txConfig.TxEncoder()(builder.GetTx())
		require.NoError(t, err)

		res, err := suite.baseApp.CheckTx(&abci.RequestCheckTx{Tx: bz, Type: abci.CheckTxType_New})
		require.NoError(t, err)
		require.Equal(t, sdkerrors.ErrCircuitBreakerTripped.ABCICode(), res.Code, "%s: %s", name, res.Log)
		require.Contains(t, res.Log, counterURL, name)
	}
	require.Empty(t, rec.modes)
}

var errBreakerRefusal = errorsmod.Register("baseapp_breaker_test", 2, "msg disabled by the test breaker")

// TestRunTxBreakerErrorKeepsCodespace refuses a msg with the breaker's own
// error. CheckTx returns it with the breaker's codespace and code, not as
// sdkerrors.ErrCircuitBreakerTripped.
func TestRunTxBreakerErrorKeepsCodespace(t *testing.T) {
	suite, rec := newBreakerSuite(t, errBreaker{false, errBreakerRefusal.Wrap("tripped")})
	bz, err := suite.txConfig.TxEncoder()(newTxCounter(t, suite.txConfig, 0, 1))
	require.NoError(t, err)

	res, err := suite.baseApp.CheckTx(&abci.RequestCheckTx{Tx: bz, Type: abci.CheckTxType_New})
	require.NoError(t, err)
	require.Equal(t, errBreakerRefusal.Codespace(), res.Codespace, res.Log)
	require.Equal(t, errBreakerRefusal.ABCICode(), res.Code, res.Log)
	require.Empty(t, rec.modes)
}

// TestRunTxBreakerCheckChargesNoGas runs the same tx with no breaker and with
// a breaker that charges gas on the context it is given. CheckTx uses the
// same gas either way, since the check runs on its own infinite gas meter,
// and the gap between simulated and delivered gas, which comes from the ante
// handler's own state, stays the same.
func TestRunTxBreakerCheckChargesNoGas(t *testing.T) {
	checkGas, simGap := map[string]int64{}, map[string]int64{}
	for name, breaker := range map[string]baseapp.CircuitBreaker{"no breaker": nil, "gas breaker": gasBreaker{}} {
		suite, _ := newBreakerSuite(t, breaker)
		bz, err := suite.txConfig.TxEncoder()(newTxCounter(t, suite.txConfig, 0, 1, 2))
		require.NoError(t, err)

		res, err := suite.baseApp.CheckTx(&abci.RequestCheckTx{Tx: bz, Type: abci.CheckTxType_New})
		require.NoError(t, err)
		require.Zero(t, res.Code, res.Log)
		checkGas[name] = res.GasUsed

		sim, _, err := suite.baseApp.Simulate(bz)
		require.NoError(t, err)
		fin, err := suite.baseApp.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1, Txs: [][]byte{bz}})
		require.NoError(t, err)
		require.Zero(t, fin.TxResults[0].Code, fin.TxResults[0].Log)
		simGap[name] = int64(sim.GasUsed) - fin.TxResults[0].GasUsed
	}
	require.Equal(t, checkGas["no breaker"], checkGas["gas breaker"], "the CheckTx check must charge no gas")
	require.Equal(t, simGap["no breaker"], simGap["gas breaker"], "the Simulate check must charge no gas")
}

// TestRunTxNoBreaker runs a tx through CheckTx with no breaker set, so the
// check passes and the ante handler runs.
func TestRunTxNoBreaker(t *testing.T) {
	suite, rec := newBreakerSuite(t, nil)
	bz, err := suite.txConfig.TxEncoder()(newTxCounter(t, suite.txConfig, 0, 1))
	require.NoError(t, err)
	res, err := suite.baseApp.CheckTx(&abci.RequestCheckTx{Tx: bz, Type: abci.CheckTxType_New})
	require.NoError(t, err)
	require.Zero(t, res.Code, res.Log)
	require.Equal(t, []sdk.ExecMode{sdk.ExecModeCheck}, rec.modes)
}
