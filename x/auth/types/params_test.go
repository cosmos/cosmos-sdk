package types_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/x/auth/types"
)

func TestParamsEqual(t *testing.T) {
	p1 := types.DefaultParams()
	p2 := types.DefaultParams()
	require.Equal(t, p1, p2)

	p1.TxSigLimit += 10
	require.NotEqual(t, p1, p2)
}

func TestSigVerifyCostMlDsa65(t *testing.T) {
	p := types.DefaultParams()
	require.Equal(t, types.DefaultSigVerifyCostMlDsa65, p.SigVerifyCostMlDsa65)
	require.Positive(t, p.SigVerifyCostMlDsa65)
}

func TestParams_Validate(t *testing.T) {
	tests := []struct {
		name    string
		params  types.Params
		wantErr error
	}{
		{"default params", types.DefaultParams(), nil},
		{"invalid tx signature limit", types.NewParams(types.DefaultMaxMemoCharacters, 0, types.DefaultTxSizeCostPerByte,
			types.DefaultSigVerifyCostED25519, types.DefaultSigVerifyCostSecp256k1, types.DefaultSigVerifyCostMlDsa65), fmt.Errorf("invalid tx signature limit: 0")},
		{"invalid ED25519 signature verification cost", types.NewParams(types.DefaultMaxMemoCharacters, types.DefaultTxSigLimit, types.DefaultTxSizeCostPerByte,
			0, types.DefaultSigVerifyCostSecp256k1, types.DefaultSigVerifyCostMlDsa65), fmt.Errorf("invalid ED25519 signature verification cost: 0")},
		{"invalid SECP256k1 signature verification cost", types.NewParams(types.DefaultMaxMemoCharacters, types.DefaultTxSigLimit, types.DefaultTxSizeCostPerByte,
			types.DefaultSigVerifyCostED25519, 0, types.DefaultSigVerifyCostMlDsa65), fmt.Errorf("invalid SECP256k1 signature verification cost: 0")},
		{"invalid ML-DSA-65 signature verification cost", types.NewParams(types.DefaultMaxMemoCharacters, types.DefaultTxSigLimit, types.DefaultTxSizeCostPerByte,
			types.DefaultSigVerifyCostED25519, types.DefaultSigVerifyCostSecp256k1, 0), fmt.Errorf("invalid ML-DSA-65 signature verification cost: 0")},
		{"invalid max memo characters", types.NewParams(0, types.DefaultTxSigLimit, types.DefaultTxSizeCostPerByte,
			types.DefaultSigVerifyCostED25519, types.DefaultSigVerifyCostSecp256k1, types.DefaultSigVerifyCostMlDsa65), fmt.Errorf("invalid max memo characters: 0")},
		{"invalid tx size cost per byte", types.NewParams(types.DefaultMaxMemoCharacters, types.DefaultTxSigLimit, 0,
			types.DefaultSigVerifyCostED25519, types.DefaultSigVerifyCostSecp256k1, types.DefaultSigVerifyCostMlDsa65), fmt.Errorf("invalid tx size cost per byte: 0")},
		{"invalid pubkey rotation cost", func() types.Params {
			p := types.DefaultParams()
			p.PubKeyRotationCost = 0
			return p
		}(), fmt.Errorf("invalid pubkey rotation cost: 0")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.params.Validate()
			if tt.wantErr == nil {
				require.NoError(t, got)
				return
			}

			require.NotEmpty(t, tt.params.String())
			require.Equal(t, tt.wantErr, got)
		})
	}
}

func TestPubKeyRotationParamDefaults(t *testing.T) {
	p := types.DefaultParams()
	require.False(t, p.PubKeyRotationEnabled)
	require.Equal(t, uint64(50000), p.PubKeyRotationCost)

	// A zero cost, as in genesis exported before the param existed, takes the
	// default; a set cost is kept.
	p.PubKeyRotationCost = 0
	require.Equal(t, types.DefaultParams(), p.WithGenesisDefaults())
	p.PubKeyRotationCost = 7
	require.Equal(t, uint64(7), p.WithGenesisDefaults().PubKeyRotationCost)
}
