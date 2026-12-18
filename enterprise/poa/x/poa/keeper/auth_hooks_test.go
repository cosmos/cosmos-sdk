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
// See https://github.com/cosmos/cosmos-sdk/blob/main/enterprise/poa/LICENSE for full terms.
// Copyright (c) 2026 Cosmos Labs US Inc.

package keeper

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	"github.com/cosmos/cosmos-sdk/enterprise/poa/x/poa/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

func TestAuthHooksBeforePubKeyRotate(t *testing.T) {
	f := setupTest(t)
	hooks := f.poaKeeper.NewAuthHooks()
	operatorAddr, _, consPubKey := createRotatableValidator(t, f, 100)
	oldPk := secp256k1.GenPrivKey().PubKey()

	require.ErrorIs(t, hooks.BeforePubKeyRotate(f.ctx, operatorAddr, oldPk, consPubKey), types.ErrSameKeyForOperatorAndConsensus)
	require.NoError(t, hooks.BeforePubKeyRotate(f.ctx, operatorAddr, oldPk, ed25519.GenPrivKey().PubKey()))

	// Accounts that are not validator operators may rotate to any key.
	require.NoError(t, hooks.BeforePubKeyRotate(f.ctx, sdk.AccAddress(oldPk.Address()), oldPk, consPubKey))
}
