// IMPORTANT LICENSE NOTICE
//
// SPDX-License-Identifier: CosmosLabs-Evaluation-Only
//
// This file is NOT licensed under the Apache License 2.0.
//
// Licensed under the Cosmos Labs Source Available Evaluation License, which forbids:
// - commercial use,
// - production use, and
// - redistribution.
//
// See https://github.com/cosmos/cosmos-sdk/blob/main/enterprise/group/LICENSE for full terms.
// Copyright (c) 2026 Cosmos Labs US Inc.

package simapp

import (
	"math/rand"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/stretchr/testify/require"

	sdkmath "cosmossdk.io/math"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	"github.com/cosmos/cosmos-sdk/enterprise/group/x/group"
	"github.com/cosmos/cosmos-sdk/testutil/mock"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	authsims "github.com/cosmos/cosmos-sdk/x/auth/simulation"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

// TestGroupProposalCannotRotatePubKey checks that an executed group proposal
// cannot dispatch MsgRotatePubKey.
func TestGroupProposalCannotRotatePubKey(t *testing.T) {
	priv := secp256k1.GenPrivKey()
	alice := sdk.AccAddress(priv.PubKey().Address())
	pv := mock.NewPV()
	pk, err := pv.GetPubKey()
	require.NoError(t, err)
	app := SetupWithGenesisValSet(t, cmttypes.NewValidatorSet([]*cmttypes.Validator{cmttypes.NewValidator(pk, 1)}),
		[]authtypes.GenesisAccount{authtypes.NewBaseAccountWithAddress(alice)},
		banktypes.Balance{Address: alice.String(), Coins: sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, sdkmath.NewInt(1e12)))},
	)
	_, err = app.Commit()
	require.NoError(t, err)
	ctx := app.NewNextBlockContext(cmtproto.Header{Height: app.LastBlockHeight() + 1})
	params := app.AccountKeeper.GetParams(ctx)
	params.PubKeyRotationEnabled = true
	require.NoError(t, app.AccountKeeper.Params.Set(ctx, params))

	deliver := func(msg sdk.Msg) *abci.ExecTxResult {
		acc := app.AccountKeeper.GetAccount(app.NewContext(true), alice)
		tx, err := simtestutil.GenSignedMockTx(rand.New(rand.NewSource(1)), app.TxConfig(), []sdk.Msg{msg}, nil, simtestutil.DefaultGenTxGas,
			app.ChainID(), []uint64{acc.GetAccountNumber()}, []uint64{acc.GetSequence()}, priv)
		require.NoError(t, err)
		bz, err := app.TxConfig().TxEncoder()(tx)
		require.NoError(t, err)
		res, err := app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: app.LastBlockHeight() + 1, Time: time.Now(), Txs: [][]byte{bz}})
		require.NoError(t, err)
		_, err = app.Commit()
		require.NoError(t, err)
		require.Zero(t, res.TxResults[0].Code, res.TxResults[0].Log)
		return res.TxResults[0]
	}

	create, err := group.NewMsgCreateGroupWithPolicy(alice.String(), []group.MemberRequest{{Address: alice.String(), Weight: "1"}},
		"", "", false, group.NewThresholdDecisionPolicy("1", time.Hour, 0))
	require.NoError(t, err)
	deliver(create)
	policies, err := app.GroupKeeper.GroupPoliciesByGroup(app.NewContext(true), &group.QueryGroupPoliciesByGroupRequest{GroupId: 1})
	require.NoError(t, err)
	policy := policies.GroupPolicies[0].Address

	newPriv := secp256k1.GenPrivKey()
	policyAcc := app.AccountKeeper.GetAccount(app.NewContext(true), sdk.MustAccAddressFromBech32(policy))
	proof, err := authsims.SignRotatePubKeyProof(app.NewContext(true), app.TxConfig().SignModeHandler(), signing.SignMode_SIGN_MODE_DIRECT,
		app.ChainID(), policyAcc.GetAccountNumber(), policy, newPriv, policyAcc.GetSequence())
	require.NoError(t, err)
	pkAny, err := codectypes.NewAnyWithValue(newPriv.PubKey())
	require.NoError(t, err)
	submit, err := group.NewMsgSubmitProposal(policy, []string{alice.String()},
		[]sdk.Msg{&authtypes.MsgRotatePubKey{Address: policy, NewPubKey: pkAny, Proof: proof}}, "", group.Exec_EXEC_TRY, "rotate", "rotate the policy key")
	require.NoError(t, err)
	res := deliver(submit)

	var exec *group.EventExec
	for _, e := range res.Events {
		if e.Type == "cosmos.group.v1.EventExec" {
			msg, err := sdk.ParseTypedEvent(e)
			require.NoError(t, err)
			exec = msg.(*group.EventExec)
		}
	}
	require.NotNil(t, exec)
	require.Equal(t, group.PROPOSAL_EXECUTOR_RESULT_FAILURE, exec.Result)
	require.Contains(t, exec.Logs, authtypes.ErrRotateNotTopLevel.Error())
}
