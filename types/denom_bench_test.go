package types_test

import (
	"testing"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

var benchDenoms = []string{
	"uatom",
	"stake",
	"ibc/7F1D3FCF4AE79E1554D670D1AD949A9BA4E4A3C76C63093E17E446A46061A7A2",
	"factory/cosmos1ghekyjucln7y67ntx7cf27m9dpuxxemn4c8g4r/mytoken",
}

func BenchmarkValidateDenom(b *testing.B) {
	for _, denom := range benchDenoms {
		b.Run(denom[:min(len(denom), 12)], func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := sdk.ValidateDenom(denom); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkCoinsValidate(b *testing.B) {
	coins := sdk.NewCoins(
		sdk.NewCoin("ibc/7F1D3FCF4AE79E1554D670D1AD949A9BA4E4A3C76C63093E17E446A46061A7A2", math.NewInt(5)),
		sdk.NewCoin("stake", math.NewInt(10)),
		sdk.NewCoin("uatom", math.NewInt(1000)),
	)
	b.ReportAllocs()
	for b.Loop() {
		if err := coins.Validate(); err != nil {
			b.Fatal(err)
		}
	}
}
