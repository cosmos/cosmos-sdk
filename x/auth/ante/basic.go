package ante

import (
	"slices"
	"time"

	cmtmldsa65 "github.com/cometbft/cometbft/crypto/mldsa65"

	errorsmod "cosmossdk.io/errors"

	"github.com/cosmos/cosmos-sdk/codec/legacy"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	"github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/cosmos-sdk/x/auth/migrations/legacytx"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
)

// ValidateBasicDecorator will call tx.ValidateBasic and return any non-nil error.
// If ValidateBasic passes, decorator calls next AnteHandler in chain. Note,
// ValidateBasicDecorator decorator will not get executed on ReCheckTx since it
// is not dependent on application state.
type ValidateBasicDecorator struct{}

func NewValidateBasicDecorator() ValidateBasicDecorator {
	return ValidateBasicDecorator{}
}

func (vbd ValidateBasicDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	// no need to validate basic on recheck tx, call next antehandler
	if ctx.IsReCheckTx() {
		return next(ctx, tx, simulate)
	}

	if validateBasic, ok := tx.(sdk.HasValidateBasic); ok {
		if err := validateBasic.ValidateBasic(); err != nil {
			return ctx, err
		}
	}

	return next(ctx, tx, simulate)
}

// ValidateMemoDecorator will validate memo given the parameters passed in
// If memo is too large decorator returns with error, otherwise call next AnteHandler
// CONTRACT: Tx must implement TxWithMemo interface
type ValidateMemoDecorator struct {
	ak AccountKeeper
}

func NewValidateMemoDecorator(ak AccountKeeper) ValidateMemoDecorator {
	return ValidateMemoDecorator{
		ak: ak,
	}
}

func (vmd ValidateMemoDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	memoTx, ok := tx.(sdk.TxWithMemo)
	if !ok {
		return ctx, errorsmod.Wrap(sdkerrors.ErrTxDecode, "invalid transaction type")
	}

	memoLength := len(memoTx.GetMemo())
	if memoLength > 0 {
		params := vmd.ak.GetParams(ctx)
		if uint64(memoLength) > params.MaxMemoCharacters {
			return ctx, errorsmod.Wrapf(sdkerrors.ErrMemoTooLarge,
				"maximum number of characters is %d but received %d characters",
				params.MaxMemoCharacters, memoLength,
			)
		}
	}

	return next(ctx, tx, simulate)
}

// ConsumeTxSizeGasDecorator will take in parameters and consume gas proportional
// to the size of tx before calling next AnteHandler. Note, the gas costs will be
// slightly over estimated due to the fact that any given signing account may need
// to be retrieved from state.
//
// CONTRACT: If simulate=true, then signatures must either be completely filled
// in or empty.
// CONTRACT: To use this decorator, signatures of transaction must be represented
// as legacytx.StdSignature otherwise simulate mode will incorrectly estimate gas cost.
type ConsumeTxSizeGasDecorator struct {
	ak AccountKeeper
}

func NewConsumeGasForTxSizeDecorator(ak AccountKeeper) ConsumeTxSizeGasDecorator {
	return ConsumeTxSizeGasDecorator{
		ak: ak,
	}
}

func (cgts ConsumeTxSizeGasDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	sigTx, ok := tx.(authsigning.SigVerifiableTx)
	if !ok {
		return ctx, errorsmod.Wrap(sdkerrors.ErrTxDecode, "invalid tx type")
	}
	params := cgts.ak.GetParams(ctx)

	ctx.GasMeter().ConsumeGas(params.TxSizeCostPerByte*storetypes.Gas(len(ctx.TxBytes())), "txSize")

	// simulate gas cost for signatures in simulate mode
	if simulate {
		// in simulate mode, each element should be a nil signature
		sigs, err := sigTx.GetSignaturesV2()
		if err != nil {
			return ctx, err
		}
		n := len(sigs)

		signers, err := sigTx.GetSigners()
		if err != nil {
			return sdk.Context{}, err
		}

		for i, signer := range signers {
			// if signature is already filled in, no need to simulate gas cost
			if i < n && !isIncompleteSignature(sigs[i].Data) {
				continue
			}

			// size the missing signature for the stored pubkey, else the tx pubkey, else a secp256k1 placeholder
			pubkey := cryptotypes.PubKey(simSecp256k1Pubkey)
			if acc := cgts.ak.GetAccount(ctx, signer); acc != nil && acc.GetPubKey() != nil {
				pubkey = acc.GetPubKey()
			} else if i < n && sigs[i].PubKey != nil {
				pubkey = sigs[i].PubKey
			}

			ctx.GasMeter().ConsumeGas(params.TxSizeCostPerByte*simSigTxSize(pubkey, params.TxSigLimit), "txSize")
		}
	}

	return next(ctx, tx, simulate)
}

// simSigTxSize estimates the bytes a missing signature for pubkey adds to a tx.
func simSigTxSize(pubkey cryptotypes.PubKey, txSigLimit uint64) storetypes.Gas {
	cost := stdSigTxSize(pubkey, len(simSecp256k1Sig))
	// If the pubkey is a multi-signature pubkey, then we estimate for the maximum
	// number of signers.
	if _, ok := pubkey.(*multisig.LegacyAminoPubKey); ok {
		cost *= txSigLimit
	}
	// Keys with larger signatures than secp256k1, such as ML-DSA-65, are sized for them.
	if size := simSigSize(pubkey); size > len(simSecp256k1Sig) {
		cost = max(cost, stdSigTxSize(pubkey, size))
	}
	return cost
}

// stdSigTxSize returns the encoded size of a legacytx.StdSignature with a sigSize byte signature.
func stdSigTxSize(pubkey cryptotypes.PubKey, sigSize int) storetypes.Gas {
	simSig := legacytx.StdSignature{ //nolint:staticcheck // SA1019: legacytx.StdSignature is deprecated
		Signature: make([]byte, sigSize),
		PubKey:    pubkey,
	}
	bz, err := legacy.Cdc.Marshal(simSig)
	if err != nil {
		// Amino doesn't register every key type (e.g. secp256r1), so fall back to the
		// secp256k1 placeholder, which has the same encoded length as secp256r1.
		simSig.PubKey = simSecp256k1Pubkey
		bz = legacy.Cdc.MustMarshal(simSig)
	}
	return storetypes.Gas(len(bz) + 6)
}

// simSigSize returns an upper bound on the size of a signature by pubkey, summing over multisig members.
func simSigSize(pubkey cryptotypes.PubKey) int {
	switch pk := pubkey.(type) {
	case *mldsa65.PubKey:
		return cmtmldsa65.SignatureSize
	case *multisig.LegacyAminoPubKey:
		size := 0
		for _, sub := range pk.GetPubKeys() {
			size += simSigSize(sub)
		}
		return size
	default:
		return len(simSecp256k1Sig)
	}
}

// isIncompleteSignature tests whether SignatureData is fully filled in for simulation purposes
func isIncompleteSignature(data signing.SignatureData) bool {
	if data == nil {
		return true
	}

	switch data := data.(type) {
	case *signing.SingleSignatureData:
		return len(data.Signature) == 0
	case *signing.MultiSignatureData:
		if len(data.Signatures) == 0 {
			return true
		}
		if slices.ContainsFunc(data.Signatures, isIncompleteSignature) {
			return true
		}
	}

	return false
}

type (
	// TxTimeoutHeightDecorator defines an AnteHandler decorator that checks for a
	// tx height timeout.
	TxTimeoutHeightDecorator struct{}

	// TxWithTimeoutHeight defines the interface a tx must implement in order for
	// TxHeightTimeoutDecorator to process the tx.
	TxWithTimeoutHeight interface {
		sdk.Tx

		GetTimeoutHeight() uint64
		GetTimeoutTimeStamp() time.Time
	}
)

// NewTxTimeoutHeightDecorator defines an AnteHandler decorator that checks for a
// tx height timeout.
func NewTxTimeoutHeightDecorator() TxTimeoutHeightDecorator {
	return TxTimeoutHeightDecorator{}
}

// AnteHandle implements an AnteHandler decorator for the TxTimeoutHeightDecorator
// type where the current block height is checked against the tx's height timeout.
// If a height timeout is provided (non-zero) and is less than the current block
// height, then an error is returned. During CheckTx, a timeout equal to the
// current height or block time is also rejected because the tx cannot execute
// before the next height, except when the first block has not committed yet.
func (txh TxTimeoutHeightDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	timeoutTx, ok := tx.(TxWithTimeoutHeight)
	if !ok {
		return ctx, errorsmod.Wrap(sdkerrors.ErrTxDecode, "expected tx to implement TxWithTimeoutHeight")
	}

	isInitialBlockCheck := ctx.IsCheckTx() && ctx.IsInitialBlock()
	timeoutHeight := timeoutTx.GetTimeoutHeight()
	blockHeight := uint64(ctx.BlockHeight())
	if timeoutHeight > 0 && (blockHeight > timeoutHeight || (ctx.IsCheckTx() && !isInitialBlockCheck && blockHeight == timeoutHeight)) {
		return ctx, errorsmod.Wrapf(
			sdkerrors.ErrTxTimeoutHeight, "block height: %d, timeout height: %d", ctx.BlockHeight(), timeoutHeight,
		)
	}

	timeoutTimestamp := timeoutTx.GetTimeoutTimeStamp()
	blockTime := ctx.BlockHeader().Time
	if !timeoutTimestamp.IsZero() && timeoutTimestamp.Unix() != 0 &&
		(timeoutTimestamp.Before(blockTime) || (ctx.IsCheckTx() && !isInitialBlockCheck && timeoutTimestamp.Equal(blockTime))) {
		return ctx, errorsmod.Wrapf(
			sdkerrors.ErrTxTimeout, "block time: %s, timeout timestamp: %s", blockTime, timeoutTimestamp.String(),
		)
	}

	return next(ctx, tx, simulate)
}
