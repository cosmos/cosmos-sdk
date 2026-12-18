package types

import (
	"context"

	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// PubKeyRotateHooks let modules reject a pubkey rotation that would violate an
// invariant involving the account's authentication key.
type PubKeyRotateHooks interface {
	BeforePubKeyRotate(ctx context.Context, addr sdk.AccAddress, oldPk, newPk cryptotypes.PubKey) error
}

var _ PubKeyRotateHooks = MultiPubKeyRotateHooks{}

// MultiPubKeyRotateHooks runs hooks in order and stops at the first error.
type MultiPubKeyRotateHooks []PubKeyRotateHooks

func NewMultiPubKeyRotateHooks(hooks ...PubKeyRotateHooks) MultiPubKeyRotateHooks {
	return hooks
}

func (h MultiPubKeyRotateHooks) BeforePubKeyRotate(ctx context.Context, addr sdk.AccAddress, oldPk, newPk cryptotypes.PubKey) error {
	for _, hook := range h {
		if err := hook.BeforePubKeyRotate(ctx, addr, oldPk, newPk); err != nil {
			return err
		}
	}
	return nil
}

// PubKeyRotateHooksWrapper lets modules provide PubKeyRotateHooks with depinject.
type PubKeyRotateHooksWrapper struct{ PubKeyRotateHooks }

// IsOnePerModuleType implements the depinject.OnePerModuleType interface.
func (PubKeyRotateHooksWrapper) IsOnePerModuleType() {}
