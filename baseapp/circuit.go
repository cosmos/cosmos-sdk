package baseapp

import (
	"context"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
)

// CircuitBreaker is an interface that defines the methods for a circuit breaker.
type CircuitBreaker interface {
	IsAllowed(ctx context.Context, typeURL string) (bool, error)
}

// msgsWithGetMessages is implemented by wrappers such as authz MsgExec.
type msgsWithGetMessages interface {
	GetMessages() ([]sdk.Msg, error)
}

// msgsWithGetMsgs is implemented by wrappers such as gov v1 and group
// MsgSubmitProposal.
type msgsWithGetMsgs interface {
	GetMsgs() ([]sdk.Msg, error)
}

// CheckMsgsAllowed returns an error when cb disallows any of msgs, or any msg
// nested inside them. It opens every msg that exposes GetMessages or GetMsgs,
// including wrappers the breaker always allows, such as gov MsgSubmitProposal
// under x/safety.
//
// A breaker error is returned as is, so x/safety's refusal keeps its
// codespace and names the blocking pattern. A refusal without an error
// returns sdkerrors.ErrCircuitBreakerTripped, as the router does.
//
// It charges no gas: the breaker runs on an infinite gas meter, so a breaker
// that reads state on the caller's meter, such as contrib/x/circuit, leaves
// the gas of the tx, simulated or delivered, as it would be without the check.
//
// It asks cb about each type URL once per call, so a tx of many nested msgs
// of one type costs one breaker lookup, not one per msg.
//
// It descends as deep as the tx decoder unpacks Any values,
// codectypes.MaxUnpackAnyRecursionDepth, and adds no nesting rule of its own.
// Msgs built in process that nest deeper fail with sdkerrors.ErrInvalidRequest
// rather than pass unchecked.
func CheckMsgsAllowed(ctx context.Context, cb CircuitBreaker, msgs []sdk.Msg) error {
	sdkCtx := sdk.UnwrapSDKContext(ctx).WithGasMeter(storetypes.NewInfiniteGasMeter())
	return checkMsgsAllowed(sdkCtx, cb, msgs, 0, map[string]struct{}{})
}

// checkMsgsAllowed records each type URL cb allowed in allowed and skips the
// lookup for it after that. The walk writes no state, so the answer for a type
// URL cannot change within one call.
func checkMsgsAllowed(ctx context.Context, cb CircuitBreaker, msgs []sdk.Msg, depth int, allowed map[string]struct{}) error {
	if depth > codectypes.MaxUnpackAnyRecursionDepth {
		return sdkerrors.ErrInvalidRequest.Wrapf("nested msg depth exceeds limit %d", codectypes.MaxUnpackAnyRecursionDepth)
	}
	for _, msg := range msgs {
		typeURL := sdk.MsgTypeURL(msg)
		if _, ok := allowed[typeURL]; !ok {
			ok, err := cb.IsAllowed(ctx, typeURL)
			if err != nil {
				return err
			}
			if !ok {
				return sdkerrors.ErrCircuitBreakerTripped.Wrap(typeURL)
			}
			allowed[typeURL] = struct{}{}
		}

		inner, err := innerMsgs(msg)
		if err != nil {
			return err
		}
		if len(inner) == 0 {
			continue
		}
		if err := checkMsgsAllowed(ctx, cb, inner, depth+1, allowed); err != nil {
			return err
		}
	}
	return nil
}

// checkTxMsgsAllowed runs CheckMsgsAllowed with the router's circuit breaker
// on a branch of ctx with its own event manager, so the check writes no state
// and emits no events, and returns nil when no breaker is set. runTx calls it
// before the ante handler in every exec mode except ProcessProposal and
// FinalizeBlock.
func (app *BaseApp) checkTxMsgsAllowed(ctx sdk.Context, msgs []sdk.Msg) error {
	if app.msgServiceRouter == nil || app.msgServiceRouter.circuitBreaker == nil {
		return nil
	}
	branch, _ := app.cacheTxContext(ctx)
	return CheckMsgsAllowed(branch.WithEventManager(sdk.NewEventManager()), app.msgServiceRouter.circuitBreaker, msgs)
}

// innerMsgs returns the msgs a wrapper exposes through either GetMessages or
// GetMsgs, or nil when msg wraps nothing.
func innerMsgs(msg sdk.Msg) ([]sdk.Msg, error) {
	var inner []sdk.Msg
	if w, ok := msg.(msgsWithGetMessages); ok {
		msgs, err := w.GetMessages()
		if err != nil {
			return nil, err
		}
		inner = append(inner, msgs...)
	}
	if w, ok := msg.(msgsWithGetMsgs); ok {
		msgs, err := w.GetMsgs()
		if err != nil {
			return nil, err
		}
		inner = append(inner, msgs...)
	}
	return inner, nil
}
