package types

import (
	mldsa "github.com/cometbft/cometbft/crypto/mldsa65"
	"google.golang.org/protobuf/encoding/protowire"
	protov2 "google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	txv1beta1 "cosmossdk.io/api/cosmos/tx/v1beta1"
	errorsmod "cosmossdk.io/errors"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	kmultisig "github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256r1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
	txsigning "github.com/cosmos/cosmos-sdk/x/tx/signing"
)

// Limits on the shape of a signature tree that the ante handler accepts, which
// also bound a rotation's new key and its proof. A multisig may contain
// multisigs, but those may not. Changing them changes which txs are valid.
const (
	MaxSignatureTreeDepth   = 2
	MaxSignatureTreeBreadth = 32
)

// SignatureVerificationGasConsumer consumes gas for verifying a signature and
// rejects pubkey types the app does not support.
type SignatureVerificationGasConsumer = func(meter storetypes.GasMeter, sig signing.SignatureV2, params Params) error

var _ codectypes.UnpackInterfacesMessage = (*MsgRotatePubKey)(nil)

// UnpackInterfaces implements codectypes.UnpackInterfacesMessage.
func (m *MsgRotatePubKey) UnpackInterfaces(unpacker codectypes.AnyUnpacker) error {
	var pk cryptotypes.PubKey
	return unpacker.UnpackAny(m.NewPubKey, &pk)
}

// ValidateRotatePubKey checks that next may replace current as an account's
// pubkey: it must be a type DefaultSigVerificationGasConsumer accepts, within
// the limits the ante handler can sign for, and differ from current. It must
// run before anything calls next.Address(), which panics on malformed keys.
func ValidateRotatePubKey(current, next cryptotypes.PubKey, params Params) error {
	if err := validateRotateKeyType(next, 0); err != nil {
		return err
	}
	if n := CountSubKeys(next); uint64(n) > params.TxSigLimit {
		return errorsmod.Wrapf(ErrInvalidNewPubKey, "%d subkeys exceed the tx sig limit %d", n, params.TxSigLimit)
	}
	if current != nil && next.Equals(current) {
		return errorsmod.Wrap(ErrInvalidNewPubKey, "new pubkey equals the current pubkey")
	}
	return nil
}

// validateRotateKeyType checks pk's type and key length. depth is the number
// of multisigs enclosing pk.
func validateRotateKeyType(pk cryptotypes.PubKey, depth int) error {
	malformed := false
	switch pk := pk.(type) {
	case *secp256k1.PubKey:
		malformed = pk == nil || len(pk.Key) != secp256k1.PubKeySize
	case *ed25519.PubKey:
		malformed = pk == nil || len(pk.Key) != ed25519.PubKeySize
	case *mldsa65.PubKey:
		malformed = pk == nil || len(pk.Key) != mldsa.PubKeySize
	case *secp256r1.PubKey:
		malformed = pk == nil || pk.Key == nil
		// LegacyAminoPubKey.Address amino-encodes its subkeys with a codec that
		// does not register secp256r1.
		if depth > 0 {
			return errorsmod.Wrap(ErrInvalidNewPubKey, "secp256r1 is not supported as a multisig subkey")
		}
	case *kmultisig.LegacyAminoPubKey:
		switch {
		case pk == nil:
			malformed = true
		case depth >= MaxSignatureTreeDepth:
			return errorsmod.Wrapf(ErrInvalidNewPubKey, "multisig nested deeper than %d levels", MaxSignatureTreeDepth)
		case len(pk.PubKeys) > MaxSignatureTreeBreadth:
			return errorsmod.Wrapf(ErrInvalidNewPubKey, "multisig has more than %d subkeys", MaxSignatureTreeBreadth)
		case pk.Threshold == 0 || int(pk.Threshold) > len(pk.PubKeys):
			return errorsmod.Wrapf(ErrInvalidNewPubKey, "multisig threshold %d not in [1, %d]", pk.Threshold, len(pk.PubKeys))
		}
		// GetPubKeys panics on a nil or not unpacked Any.
		for _, a := range pk.PubKeys {
			var sub cryptotypes.PubKey
			if a != nil {
				sub, _ = a.GetCachedValue().(cryptotypes.PubKey)
			}
			if err := validateRotateKeyType(sub, depth+1); err != nil {
				return err
			}
		}
	default:
		return errorsmod.Wrapf(ErrInvalidNewPubKey, "unsupported pubkey type %T", pk)
	}
	if malformed {
		return errorsmod.Wrapf(ErrInvalidNewPubKey, "malformed %T", pk)
	}
	return nil
}

// CountSubKeys counts the leaf keys of pub, or returns 0 for a nil key.
func CountSubKeys(pub cryptotypes.PubKey) int {
	if pub == nil {
		return 0
	}
	v, ok := pub.(*kmultisig.LegacyAminoPubKey)
	if !ok {
		return 1
	}
	numKeys := 0
	for _, subkey := range v.GetPubKeys() {
		numKeys += CountSubKeys(subkey)
	}
	return numKeys
}

// RotatePubKeyProofTxData returns the tx and signer data whose sign bytes, in
// each proof signature's sign mode, the new key signs to prove possession: a
// tx whose only message is the RotatePubKeyProofDoc, with an empty fee and no
// signer infos, signed with account number and sequence 0.
func RotatePubKeyProofTxData(chainID string, accNum uint64, address string, newPubKey cryptotypes.PubKey, sequence uint64) (txsigning.TxData, txsigning.SignerData, error) {
	pkAny, err := codectypes.NewAnyWithValue(newPubKey)
	if err != nil {
		return txsigning.TxData{}, txsigning.SignerData{}, err
	}
	docAny, err := codectypes.NewAnyWithValue(&RotatePubKeyProofDoc{
		ChainId:       chainID,
		AccountNumber: accNum,
		Address:       address,
		NewPubKey:     pkAny,
		Sequence:      sequence,
	})
	if err != nil {
		return txsigning.TxData{}, txsigning.SignerData{}, err
	}
	body := &txv1beta1.TxBody{Messages: []*anypb.Any{{TypeUrl: docAny.TypeUrl, Value: docAny.Value}}}
	authInfo := &txv1beta1.AuthInfo{Fee: &txv1beta1.Fee{}}
	opts := protov2.MarshalOptions{Deterministic: true}
	bodyBz, err := opts.Marshal(body)
	if err != nil {
		return txsigning.TxData{}, txsigning.SignerData{}, err
	}
	authInfoBz, err := opts.Marshal(authInfo)
	if err != nil {
		return txsigning.TxData{}, txsigning.SignerData{}, err
	}
	return txsigning.TxData{Body: body, AuthInfo: authInfo, BodyBytes: bodyBz, AuthInfoBytes: authInfoBz},
		txsigning.SignerData{
			Address: sdk.AccAddress(newPubKey.Address()).String(),
			ChainID: chainID,
			PubKey:  &anypb.Any{TypeUrl: pkAny.TypeUrl, Value: pkAny.Value},
		}, nil
}

// VerifyRotatePubKeyProof checks that proof, the proto encoding of a
// SignatureDescriptor.Data, is newPubKey's signature over the proof doc for
// the account on ctx's chain. It charges the proof to consumeGas as one
// signature by newPubKey before verifying it. newPubKey must have passed
// ValidateRotatePubKey.
func VerifyRotatePubKeyProof(
	ctx sdk.Context, handlerMap *txsigning.HandlerMap, consumeGas SignatureVerificationGasConsumer, params Params,
	accNum uint64, address string, newPubKey cryptotypes.PubKey, sequence uint64, proof []byte,
) error {
	// The gogo decoder has no recursion limit.
	if !proofNestingOK(proof, 2*MaxSignatureTreeDepth) {
		return errorsmod.Wrap(ErrInvalidPubKeyProof, "malformed or too deeply nested proof")
	}
	var data signing.SignatureDescriptor_Data
	if err := data.Unmarshal(proof); err != nil {
		return errorsmod.Wrap(ErrInvalidPubKeyProof, err.Error())
	}
	// SignatureDataFromProto panics on an unset oneof, and the gas consumer and
	// multisig verifier assume the signature tree matches the key tree.
	if err := checkProofShape(&data, newPubKey); err != nil {
		return err
	}
	sigData := signing.SignatureDataFromProto(&data)
	if err := consumeGas(ctx.GasMeter(), signing.SignatureV2{PubKey: newPubKey, Data: sigData, Sequence: sequence}, params); err != nil {
		return err
	}
	txData, signerData, err := RotatePubKeyProofTxData(ctx.ChainID(), accNum, address, newPubKey, sequence)
	if err != nil {
		return err
	}
	if err := authsigning.VerifySignature(ctx, newPubKey, signerData, sigData, handlerMap, txData); err != nil {
		return errorsmod.Wrap(ErrInvalidPubKeyProof, err.Error())
	}
	return nil
}

// proofNestingOK reports whether the encoded SignatureDescriptor.Data bz is
// well-formed wire data that nests at most hops messages through field 2,
// which alternates between Data.multi and Multi.signatures.
func proofNestingOK(bz []byte, hops int) bool {
	for len(bz) > 0 {
		num, typ, n := protowire.ConsumeTag(bz)
		if n < 0 {
			return false
		}
		bz = bz[n:]
		if num == 2 && typ == protowire.BytesType {
			v, m := protowire.ConsumeBytes(bz)
			if m < 0 || hops == 0 || !proofNestingOK(v, hops-1) {
				return false
			}
		}
		if n = protowire.ConsumeFieldValue(num, typ, bz); n < 0 {
			return false
		}
		bz = bz[n:]
	}
	return true
}

// checkProofShape checks that every node of data is set, single signatures
// pair with leaf keys, and multisignatures pair with multisig keys whose bit
// array matches the subkeys and the signatures present.
func checkProofShape(data *signing.SignatureDescriptor_Data, pk cryptotypes.PubKey) error {
	msig, isMulti := pk.(*kmultisig.LegacyAminoPubKey)
	switch sum := data.GetSum().(type) {
	case *signing.SignatureDescriptor_Data_Single_:
		if sum.Single == nil || isMulti {
			return errorsmod.Wrap(ErrInvalidPubKeyProof, "single signature requires a single key")
		}
		return nil
	case *signing.SignatureDescriptor_Data_Multi_:
		if sum.Multi == nil || !isMulti {
			return errorsmod.Wrap(ErrInvalidPubKeyProof, "multisignature requires a multisig key")
		}
		subKeys, bits, sigs := msig.GetPubKeys(), sum.Multi.Bitarray, sum.Multi.Signatures
		if bits.Count() != len(subKeys) {
			return errorsmod.Wrapf(ErrInvalidPubKeyProof, "bit array size must be %d", len(subKeys))
		}
		j := 0
		for i, sub := range subKeys {
			if !bits.GetIndex(i) {
				continue
			}
			if j == len(sigs) {
				return errorsmod.Wrap(ErrInvalidPubKeyProof, "fewer signatures than bits set")
			}
			if err := checkProofShape(sigs[j], sub); err != nil {
				return err
			}
			j++
		}
		if j != len(sigs) {
			return errorsmod.Wrap(ErrInvalidPubKeyProof, "more signatures than bits set")
		}
		return nil
	default:
		return errorsmod.Wrap(ErrInvalidPubKeyProof, "empty signature data")
	}
}
