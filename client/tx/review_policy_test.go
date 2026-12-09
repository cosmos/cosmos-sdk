package tx_test

import (
	"testing"

	clienttx "github.com/cosmos/cosmos-sdk/client/tx"
	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

type policyFixture struct {
	msgs []sdk.Msg
	gas  uint64
	fee  sdk.Coins
}

func (f policyFixture) GetMsgs() []sdk.Msg { return f.msgs }
func (f policyFixture) GetGas() uint64     { return f.gas }
func (f policyFixture) GetFee() sdk.Coins  { return f.fee }

func TestCheckReviewPolicy(t *testing.T) {
	send := &banktypes.MsgSend{}
	policy := clienttx.ReviewPolicy{
		AllowedMessageTypes: []string{sdk.MsgTypeURL(send)},
		MaxMessages:         1,
		MaxGas:              200,
		MaxFee:              sdk.NewCoins(sdk.NewInt64Coin("stake", 10)),
	}
	valid := policyFixture{[]sdk.Msg{send}, 200, sdk.NewCoins(sdk.NewInt64Coin("stake", 10))}
	tests := []struct {
		name string
		tx   policyFixture
		ok   bool
	}{
		{"exact limits", valid, true},
		{"unknown message", policyFixture{[]sdk.Msg{&banktypes.MsgMultiSend{}}, 0, nil}, false},
		{"too many messages", policyFixture{[]sdk.Msg{send, send}, 0, nil}, false},
		{"no messages", policyFixture{}, false},
		{"typed nil message", policyFixture{[]sdk.Msg{(*banktypes.MsgSend)(nil)}, 0, nil}, false},
		{"excess gas", policyFixture{[]sdk.Msg{send}, 201, nil}, false},
		{"excess fee", policyFixture{[]sdk.Msg{send}, 0, sdk.NewCoins(sdk.NewInt64Coin("stake", 11))}, false},
		{"unapproved fee denomination", policyFixture{[]sdk.Msg{send}, 0, sdk.NewCoins(sdk.NewInt64Coin("other", 1))}, false},
		{"zero fee", policyFixture{[]sdk.Msg{send}, 0, nil}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := clienttx.CheckReviewPolicy(tt.tx, policy)
			if (err == nil) != tt.ok {
				t.Fatalf("unexpected policy result: %v", err)
			}
		})
	}
	if err := clienttx.CheckReviewPolicy(nil, policy); err == nil {
		t.Fatal("nil transaction accepted")
	}
	if err := clienttx.CheckReviewPolicy(valid, clienttx.ReviewPolicy{}); err == nil {
		t.Fatal("empty policy accepted")
	}
}
