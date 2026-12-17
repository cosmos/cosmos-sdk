package tx

import (
	"fmt"
	"reflect"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// ReviewPolicy defines caller-supplied limits for the outer transaction.
// An empty allowed-message list denies every message. A zero gas limit
// permits only a zero-gas transaction; an empty fee limit permits no fee.
// This is an optional preflight, not an ante-handler or authorization check.
// It does not inspect nested messages (such as authz or governance payloads).
// Callers must explicitly review such messages and recheck the final payload.
type ReviewPolicy struct {
	AllowedMessageTypes []string
	MaxMessages         int
	MaxGas              uint64
	MaxFee              sdk.Coins
}

// ReviewableTx exposes the fields needed for an offline outer-transaction check.
type ReviewableTx interface {
	GetMsgs() []sdk.Msg
	GetGas() uint64
	GetFee() sdk.Coins
}

// CheckReviewPolicy validates the outer message types, message count, gas
// and fee against a caller's explicit limits. It neither signs nor broadcasts.
// Passing this check does not establish that execution is safe or authorized.
func CheckReviewPolicy(tx ReviewableTx, policy ReviewPolicy) error {
	if isNilReviewValue(tx) {
		return fmt.Errorf("missing transaction")
	}
	if policy.MaxMessages <= 0 || !policy.MaxFee.IsValid() {
		return fmt.Errorf("invalid review policy")
	}
	allowed := make(map[string]struct{}, len(policy.AllowedMessageTypes))
	for _, url := range policy.AllowedMessageTypes {
		if url == "" || url[0] != '/' || len(url) == 1 {
			return fmt.Errorf("invalid allowed message type %q", url)
		}
		allowed[url] = struct{}{}
	}
	msgs := tx.GetMsgs()
	if len(msgs) == 0 || len(msgs) > policy.MaxMessages {
		return fmt.Errorf("message count %d outside review limit %d", len(msgs), policy.MaxMessages)
	}
	for i, msg := range msgs {
		if isNilReviewValue(msg) {
			return fmt.Errorf("missing message at index %d", i)
		}
		url := sdk.MsgTypeURL(msg)
		if _, ok := allowed[url]; !ok {
			return fmt.Errorf("message %d has disallowed type %q", i, url)
		}
	}
	if gas := tx.GetGas(); gas > policy.MaxGas {
		return fmt.Errorf("gas %d exceeds review limit %d", gas, policy.MaxGas)
	}
	fee := tx.GetFee()
	if !fee.IsValid() {
		return fmt.Errorf("invalid transaction fee")
	}
	for _, coin := range fee {
		if coin.Amount.GT(policy.MaxFee.AmountOf(coin.Denom)) {
			return fmt.Errorf("fee in %s exceeds review limit", coin.Denom)
		}
	}
	return nil
}

func isNilReviewValue(value interface{}) bool {
	if value == nil {
		return true
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Ptr, reflect.Slice:
		return v.IsNil()
	default:
		return false
	}
}
