package simulation

import (
	"context"
	"math/rand"

	signingv1beta1 "cosmossdk.io/api/cosmos/tx/signing/v1beta1"

	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	simtypes "github.com/cosmos/cosmos-sdk/types/simulation"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/cosmos/cosmos-sdk/x/simulation"
	txsigning "github.com/cosmos/cosmos-sdk/x/tx/signing"
)

const (
	OpWeightMsgRotatePubKey = "op_weight_msg_rotate_pub_key"

	DefaultWeightMsgRotatePubKey = 10

	// rotateTxGas is the gas limit of the simulated rotation tx. A rotation
	// from one ML-DSA-65 key to another carries two pubkeys and two signatures,
	// about 11 kB, so at the highest simulated TxSizeCostPerByte (1000) its tx
	// size gas alone exceeds simtestutil.DefaultGenTxGas.
	rotateTxGas = 2 * simtestutil.DefaultGenTxGas
)

// AccountKeeper defines the account keeper methods used by the auth
// simulation operations.
type AccountKeeper interface {
	GetAccount(ctx context.Context, addr sdk.AccAddress) sdk.AccountI
	GetParams(ctx context.Context) types.Params
}

// WeightedOperations returns the auth module operations with their weights.
func WeightedOperations(appParams simtypes.AppParams, txGen client.TxConfig, ak AccountKeeper) simulation.WeightedOperations {
	var weight int
	appParams.GetOrGenerate(OpWeightMsgRotatePubKey, &weight, nil, func(_ *rand.Rand) {
		weight = DefaultWeightMsgRotatePubKey
	})
	return simulation.WeightedOperations{
		simulation.NewWeightedOperation(weight, SimulateMsgRotatePubKey(txGen, ak, genRotatePrivKey)),
	}
}

// genRotatePrivKey generates a secp256k1 or ML-DSA-65 key from r.
func genRotatePrivKey(r *rand.Rand) (cryptotypes.PrivKey, error) {
	if r.Intn(2) == 0 {
		seed := make([]byte, 15)
		_, _ = r.Read(seed)
		return secp256k1.GenPrivKeyFromSecret(seed), nil
	}
	seed := make([]byte, 32)
	_, _ = r.Read(seed)
	priv, err := mldsa65.GenPrivKeyFromSeed(seed)
	return &priv, err
}

// SignRotatePubKeyProof returns priv's encoded proof, in signMode, that it
// agrees to become the key of the account at address.
func SignRotatePubKeyProof(
	ctx context.Context, handlerMap *txsigning.HandlerMap, signMode signing.SignMode,
	chainID string, accNum uint64, address string, priv cryptotypes.PrivKey, sequence uint64,
) ([]byte, error) {
	txData, signerData, err := types.RotatePubKeyProofTxData(chainID, accNum, address, priv.PubKey(), sequence)
	if err != nil {
		return nil, err
	}
	bz, err := handlerMap.GetSignBytes(ctx, signingv1beta1.SignMode(signMode), signerData, txData)
	if err != nil {
		return nil, err
	}
	sig, err := priv.Sign(bz)
	if err != nil {
		return nil, err
	}
	return signing.SignatureDataToProto(&signing.SingleSignatureData{SignMode: signMode, Signature: sig}).Marshal()
}

// SimulateMsgRotatePubKey rotates a random account to a key from genKey. On
// success it replaces the account's keys in accs, so later operations sign
// with the new key.
func SimulateMsgRotatePubKey(txGen client.TxConfig, ak AccountKeeper, genKey func(*rand.Rand) (cryptotypes.PrivKey, error)) simtypes.Operation {
	return func(
		r *rand.Rand, app *baseapp.BaseApp, ctx sdk.Context, accs []simtypes.Account, _ string,
	) (simtypes.OperationMsg, []simtypes.FutureOperation, error) {
		msgType := sdk.MsgTypeURL(&types.MsgRotatePubKey{})
		noOp := func(comment string, err error) (simtypes.OperationMsg, []simtypes.FutureOperation, error) {
			return simtypes.NoOpMsg(types.ModuleName, msgType, comment), nil, err
		}

		params := ak.GetParams(ctx)
		if !params.PubKeyRotationEnabled {
			return noOp("pubkey rotation disabled", nil)
		}
		simAccount, idx := simtypes.RandomAcc(r, accs)
		acc := ak.GetAccount(ctx, simAccount.Address)
		if acc == nil {
			return noOp("account not found", nil)
		}
		// The ante handler stores the signer's key if none is stored yet.
		if pk := acc.GetPubKey(); pk != nil && !pk.Equals(simAccount.PubKey) {
			return noOp("simulation key does not match the account pubkey", nil)
		}

		newPriv, err := genKey(r)
		if err != nil {
			return noOp("unable to generate new key", err)
		}
		newPkAny, err := codectypes.NewAnyWithValue(newPriv.PubKey())
		if err != nil {
			return noOp("unable to pack new pubkey", err)
		}
		signMode := signing.SignMode_SIGN_MODE_DIRECT
		if r.Intn(2) == 0 {
			signMode = signing.SignMode_SIGN_MODE_LEGACY_AMINO_JSON
		}
		proof, err := SignRotatePubKeyProof(ctx, txGen.SignModeHandler(), signMode, ctx.ChainID(),
			acc.GetAccountNumber(), simAccount.AddressBech32, newPriv, acc.GetSequence())
		if err != nil {
			return noOp("unable to sign proof", err)
		}

		msg := &types.MsgRotatePubKey{Address: simAccount.AddressBech32, NewPubKey: newPkAny, Proof: proof}
		tx, err := simtestutil.GenSignedMockTx(r, txGen, []sdk.Msg{msg}, nil, rotateTxGas, ctx.ChainID(),
			[]uint64{acc.GetAccountNumber()}, []uint64{acc.GetSequence()}, simAccount.PrivKey)
		if err != nil {
			return noOp("unable to generate mock tx", err)
		}
		if _, _, err := app.SimDeliver(txGen.TxEncoder(), tx); err != nil {
			return noOp("unable to deliver tx", err)
		}
		accs[idx].PrivKey = newPriv
		accs[idx].PubKey = newPriv.PubKey()
		return simtypes.NewOperationMsg(msg, true, ""), nil, nil
	}
}
