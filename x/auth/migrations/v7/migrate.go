package v7

import (
	"context"

	"cosmossdk.io/collections"

	"github.com/cosmos/cosmos-sdk/x/auth/types"
)

// Migrate from v6 to v7. This includes the addition of the SigVerifyCostMlDsa65 field.
func Migrate(ctx context.Context, params collections.Item[types.Params]) error {
	p, err := params.Get(ctx)
	if err != nil {
		return err
	}

	// Not validated: params added by later versions are still unset here.
	p.SigVerifyCostMlDsa65 = types.DefaultSigVerifyCostMlDsa65
	return params.Set(ctx, p)
}
