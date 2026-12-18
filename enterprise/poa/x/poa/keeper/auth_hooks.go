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
	"context"
	"errors"

	"cosmossdk.io/collections"
	errorsmod "cosmossdk.io/errors"

	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/enterprise/poa/x/poa/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
)

var _ authtypes.PubKeyRotateHooks = AuthHooks{}

// AuthHooks keeps a validator operator's account key distinct from its
// consensus key across pubkey rotations.
type AuthHooks struct {
	k *Keeper
}

// NewAuthHooks returns the PoA auth hooks.
func (k *Keeper) NewAuthHooks() AuthHooks {
	return AuthHooks{k: k}
}

// BeforePubKeyRotate rejects rotating a validator operator account to its
// consensus key.
func (h AuthHooks) BeforePubKeyRotate(ctx context.Context, addr sdk.AccAddress, _, newPk cryptotypes.PubKey) error {
	validator, err := h.k.GetValidatorByOperatorAddress(sdk.UnwrapSDKContext(ctx), addr)
	if errors.Is(err, collections.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}

	var consPk cryptotypes.PubKey
	if err := h.k.cdc.UnpackAny(validator.PubKey, &consPk); err != nil {
		return err
	}
	if consPk.Equals(newPk) {
		return errorsmod.Wrapf(types.ErrSameKeyForOperatorAndConsensus, "operator account %s cannot rotate to its consensus pubkey", addr)
	}
	return nil
}
