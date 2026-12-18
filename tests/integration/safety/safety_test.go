package safety_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	safetytypes "github.com/cosmos/cosmos-sdk/x/safety/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// TestOperatorLifecycle walks the main flow: gov appoints an operator with a
// bank scope, the operator trips MsgSend, MsgSend is rejected both as a
// top-level msg and nested in authz MsgExec, and the operator resets it.
func TestOperatorLifecycle(t *testing.T) {
	f := newFixture(t, nil, nil)

	// the user lets the operator spend on its behalf, for the authz paths
	grant, err := authz.NewMsgGrant(f.user.addr, f.operator.addr, authz.NewGenericAuthorization(msgSendURL), nil)
	require.NoError(t, err)
	f.mustDeliver(f.user, grant)

	res := f.mustPass(&safetytypes.MsgUpdateParams{
		Authority: govAddr,
		Params:    safetytypes.Params{Authority: govAddr, Operator: f.operator.String(), Scope: []string{"/cosmos.bank.*"}},
	})
	updated := typedEvents[*safetytypes.EventParamsUpdated](t, res.Events)
	require.Len(t, updated, 1)
	require.Equal(t, govAddr, updated[0].Authority)
	require.Equal(t, f.operator.String(), updated[0].Params.Operator)
	require.Equal(t, []string{"/cosmos.bank.*"}, f.params().Scope)

	// before the trip, sends work
	f.mustDeliver(f.user, send(f.user, f.other))

	tripRes := f.mustDeliver(f.operator, safetytypes.NewMsgTrip(f.operator.String(), msgSendURL))
	trips := typedEvents[*safetytypes.EventTrip](t, tripRes.Events)
	require.Len(t, trips, 1)
	require.Equal(t, f.operator.String(), trips[0].Operator)
	require.Equal(t, []string{msgSendURL}, trips[0].Patterns)
	require.Equal(t, []string{msgSendURL}, f.disabled())
	require.False(t, f.isAllowed(msgSendURL))
	require.True(t, f.isAllowed("/cosmos.bank.v1beta1.MsgMultiSend"))

	otherBefore := f.balance(f.other.addr)

	t.Run("top-level MsgSend is rejected", func(t *testing.T) {
		f.t = t
		f.requireRejected(f.user, safetytypes.ErrMsgDisabled, send(f.user, f.other))
	})
	t.Run("MsgSend nested in authz MsgExec is rejected", func(t *testing.T) {
		f.t = t
		exec := authz.NewMsgExec(f.operator.addr, []sdk.Msg{send(f.user, f.other)})
		f.requireRejected(f.operator, safetytypes.ErrMsgDisabled, &exec)
	})
	t.Run("MsgSend in a tx with an allowed msg is rejected", func(t *testing.T) {
		f.t = t
		f.requireRejected(f.user, safetytypes.ErrMsgDisabled,
			stakingtypes.NewMsgDelegate(f.user.String(), sdk.ValAddress(f.valSet.Validators[0].Address).String(), sdk.NewInt64Coin(sdk.DefaultBondDenom, 1)),
			send(f.user, f.other))
	})
	f.t = t
	require.Equal(t, otherBefore, f.balance(f.other.addr), "no tripped send may succeed")

	// unrelated bank msgs keep working
	f.mustDeliver(f.user, multiSend(f.user, f.other))

	resetRes := f.mustDeliver(f.operator, safetytypes.NewMsgReset(f.operator.String(), msgSendURL))
	resets := typedEvents[*safetytypes.EventReset](t, resetRes.Events)
	require.Len(t, resets, 1)
	require.Equal(t, f.operator.String(), resets[0].Sender)
	require.Equal(t, []string{msgSendURL}, resets[0].Patterns)
	require.Empty(t, f.disabled())
	require.True(t, f.isAllowed(msgSendURL))

	before := f.balance(f.other.addr)
	f.mustDeliver(f.user, send(f.user, f.other))
	exec := authz.NewMsgExec(f.operator.addr, []sdk.Msg{send(f.user, f.other)})
	f.mustDeliver(f.operator, &exec)
	require.Equal(t, before.AddRaw(2), f.balance(f.other.addr))
}

// TestRouterGateWithinTx checks the authoritative router check: a msg tripped
// earlier in the same tx passes the ante handler but is blocked when the
// router dispatches it, both top level and via authz, and the whole tx,
// including the trip, is rolled back.
func TestRouterGateWithinTx(t *testing.T) {
	f := newFixture(t, nil, nil)
	grant, err := authz.NewMsgGrant(f.user.addr, f.operator.addr, authz.NewGenericAuthorization(msgSendURL), nil)
	require.NoError(t, err)
	f.mustDeliver(f.user, grant)
	f.setParams(f.operator.String(), "/cosmos.bank.*")

	before := f.balance(f.other.addr)
	trip := safetytypes.NewMsgTrip(f.operator.String(), msgSendURL)

	res := f.deliver(f.operator, trip, send(f.operator, f.other))
	require.NotZero(t, res.Code, res.Log)
	require.Contains(t, res.Log, msgSendURL)
	require.Equal(t, safetytypes.ErrMsgDisabled.Codespace(), res.Codespace, res.Log)
	require.Equal(t, safetytypes.ErrMsgDisabled.ABCICode(), res.Code, res.Log)

	exec := authz.NewMsgExec(f.operator.addr, []sdk.Msg{send(f.user, f.other)})
	res = f.deliver(f.operator, trip, &exec)
	require.NotZero(t, res.Code, res.Log)
	require.Contains(t, res.Log, msgSendURL)
	require.Equal(t, safetytypes.ErrMsgDisabled.Codespace(), res.Codespace, res.Log)
	require.Equal(t, safetytypes.ErrMsgDisabled.ABCICode(), res.Code, res.Log)

	require.Empty(t, f.disabled(), "the failed txs must not leave the trip behind")
	require.Equal(t, before, f.balance(f.other.addr))
}

// TestProposalWithTrippedMsgRejected checks that a gov proposal with a tripped
// msg is rejected at submission in CheckTx, where baseapp opens any msg
// exposing GetMsgs, including the protected gov MsgSubmitProposal. In
// FinalizeBlock baseapp skips its check, and gov runs the same check when a
// proposer includes the submission anyway.
func TestProposalWithTrippedMsgRejected(t *testing.T) {
	f := newFixture(t, nil, nil)
	f.setParams(f.operator.String(), "/cosmos.bank.*")
	f.mustDeliver(f.operator, safetytypes.NewMsgTrip(f.operator.String(), msgSendURL))

	govParams, err := f.app.GovKeeper.Params.Get(f.ctx())
	require.NoError(t, err)
	inner := sendFromGov(f.other)
	submit, err := govv1.NewMsgSubmitProposal([]sdk.Msg{inner}, govParams.MinDeposit, f.voter.String(), "", "send", "send", false)
	require.NoError(t, err)
	bz := f.requireCheckTxRejected(f.voter, safetytypes.ErrMsgDisabled, submit)
	res := f.finalize(bz).TxResults[0]
	require.Equal(t, safetytypes.ErrMsgDisabled.ABCICode(), res.Code, res.Log)
	require.Equal(t, safetytypes.ErrMsgDisabled.Codespace(), res.Codespace, res.Log)
}
