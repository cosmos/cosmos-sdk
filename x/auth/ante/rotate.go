package ante

import (
	errorsmod "cosmossdk.io/errors"

	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/auth/types"
	txsigning "github.com/cosmos/cosmos-sdk/x/tx/signing"
)

// RotatePubKeyDecorator rejects a tx that contains MsgRotatePubKey with other
// messages or is unordered. For a tx whose only message is MsgRotatePubKey, it
// authorizes the msg server to run that message once, so it cannot run nested
// or be replayed with the tx's context. Every ante chain must include it, or
// every rotation fails.
type RotatePubKeyDecorator struct {
	signModeHandler *txsigning.HandlerMap
	sigGasConsumer  SignatureVerificationGasConsumer
}

// NewRotatePubKeyDecorator returns a RotatePubKeyDecorator. The msg server
// charges and verifies rotation proofs with signModeHandler and sigGasConsumer,
// which should be the ones the ante chain verifies signatures with.
func NewRotatePubKeyDecorator(signModeHandler *txsigning.HandlerMap, sigGasConsumer SignatureVerificationGasConsumer) RotatePubKeyDecorator {
	if sigGasConsumer == nil {
		sigGasConsumer = DefaultSigVerificationGasConsumer
	}
	return RotatePubKeyDecorator{signModeHandler: signModeHandler, sigGasConsumer: sigGasConsumer}
}

func (d RotatePubKeyDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	msgs := tx.GetMsgs()
	for _, m := range msgs {
		msg, ok := m.(*types.MsgRotatePubKey)
		if !ok {
			continue
		}
		if len(msgs) != 1 {
			return ctx, errorsmod.Wrap(types.ErrRotateNotTopLevel, "tx contains other messages")
		}
		if utx, ok := tx.(sdk.TxWithUnordered); ok && utx.GetUnordered() {
			return ctx, errorsmod.Wrap(sdkerrors.ErrInvalidRequest, "pubkey rotation cannot be an unordered tx")
		}
		ctx = types.WithRotateAuthorization(ctx, msg, d.signModeHandler, d.sigGasConsumer)
	}
	return next(ctx, tx, simulate)
}
