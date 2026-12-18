package simulation

import (
	"context"

	"github.com/cosmos/cosmos-sdk/testutil/simsx"
	"github.com/cosmos/cosmos-sdk/x/auth/types"
)

func MsgUpdateParamsFactory() simsx.SimMsgFactoryFn[*types.MsgUpdateParams] {
	return func(_ context.Context, testData *simsx.ChainDataSource, reporter simsx.SimulationReporter) ([]simsx.SimAccount, *types.MsgUpdateParams) {
		r := testData.Rand()
		params := types.DefaultParams()
		params.MaxMemoCharacters = r.Uint64InRange(1, 1000)
		params.TxSigLimit = r.Uint64InRange(1, 1000)
		params.TxSizeCostPerByte = r.Uint64InRange(1, 1000)
		params.SigVerifyCostED25519 = r.Uint64InRange(1, 1000)
		params.SigVerifyCostSecp256k1 = r.Uint64InRange(1, 1000)
		params.PubKeyRotationEnabled = r.Intn(2) == 0
		params.PubKeyRotationCost = r.Uint64InRange(1000, 100000)

		return nil, &types.MsgUpdateParams{
			Authority: testData.ModuleAccountAddress(reporter, "gov"),
			Params:    params,
		}
	}
}
