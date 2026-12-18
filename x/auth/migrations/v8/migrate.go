package v8

import (
	"context"

	"cosmossdk.io/collections"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/auth/types"
)

// Migrate from v7 to v8. It adds the pubkey rotation params, with rotation
// disabled, and backfills the rekey index. SetPubKey and SetAccount never
// required a pubkey to hash to its account's address, so a chain may already
// hold rekeyed accounts.
func Migrate[I any](
	ctx context.Context,
	params collections.Item[types.Params],
	accounts *collections.IndexedMap[sdk.AccAddress, sdk.AccountI, I],
	rekeyIndex collections.KeySet[collections.Pair[sdk.AccAddress, sdk.AccAddress]],
) error {
	p, err := params.Get(ctx)
	if err != nil {
		return err
	}
	p.PubKeyRotationEnabled = types.DefaultPubKeyRotationEnabled
	p.PubKeyRotationCost = types.DefaultPubKeyRotationCost
	if err := params.Set(ctx, p); err != nil {
		return err
	}

	// Collected first so the store is not written while it is iterated.
	var keys []collections.Pair[sdk.AccAddress, sdk.AccAddress]
	err = accounts.Walk(ctx, nil, func(addr sdk.AccAddress, acc sdk.AccountI) (bool, error) {
		if natural, ok := types.RekeyedPubKeyAddress(addr, acc.GetPubKey()); ok {
			keys = append(keys, collections.Join(natural, addr))
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	for _, key := range keys {
		if err := rekeyIndex.Set(ctx, key); err != nil {
			return err
		}
	}
	return nil
}
