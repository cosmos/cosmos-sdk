package types

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	txsigning "github.com/cosmos/cosmos-sdk/x/tx/signing"
)

type rotateAuthorizationKey struct{}

// rotateAuthorization lets msg run once as its tx's top-level message. It
// carries the ante chain's sign mode handler and gas consumer for the proof.
type rotateAuthorization struct {
	msg             *MsgRotatePubKey
	signModeHandler *txsigning.HandlerMap
	sigGasConsumer  SignatureVerificationGasConsumer
	used            bool
}

// WithRotateAuthorization returns ctx carrying a one-time authorization for
// msg, the only message of the tx being run.
func WithRotateAuthorization(ctx sdk.Context, msg *MsgRotatePubKey, signModeHandler *txsigning.HandlerMap, sigGasConsumer SignatureVerificationGasConsumer) sdk.Context {
	return ctx.WithValue(rotateAuthorizationKey{}, &rotateAuthorization{msg: msg, signModeHandler: signModeHandler, sigGasConsumer: sigGasConsumer})
}

// UseRotateAuthorization consumes ctx's authorization for msg, identified by
// pointer, and returns the sign mode handler and gas consumer it carries. It
// fails with ErrRotateNotTopLevel if there is none or it was already used.
func UseRotateAuthorization(ctx sdk.Context, msg *MsgRotatePubKey) (*txsigning.HandlerMap, SignatureVerificationGasConsumer, error) {
	auth, ok := ctx.Value(rotateAuthorizationKey{}).(*rotateAuthorization)
	if !ok || auth.msg != msg || auth.used {
		return nil, nil, ErrRotateNotTopLevel
	}
	auth.used = true
	return auth.signModeHandler, auth.sigGasConsumer, nil
}
