package types_test

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/require"

	signingv1beta1 "cosmossdk.io/api/cosmos/tx/signing/v1beta1"

	"github.com/cosmos/cosmos-sdk/codec"
	codectestutil "github.com/cosmos/cosmos-sdk/codec/testutil"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	cryptocodec "github.com/cosmos/cosmos-sdk/crypto/codec"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	kmultisig "github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1eth"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256r1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/crypto/types/multisig"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	"github.com/cosmos/cosmos-sdk/x/auth/types"
	txsigning "github.com/cosmos/cosmos-sdk/x/tx/signing"
)

const (
	rotateChainID = "test-chain"
	rotateAccNum  = uint64(7)
	rotateSeq     = uint64(3)
)

var rotateAddr = sdk.AccAddress("rotated_account_____").String()

func rotateHandlerMap() *txsigning.HandlerMap {
	registry := codectestutil.CodecOptions{}.NewInterfaceRegistry()
	cryptocodec.RegisterInterfaces(registry)
	return authtx.NewTxConfig(codec.NewProtoCodec(registry), authtx.DefaultSignModes).SignModeHandler()
}

func rotateCtx() sdk.Context {
	return testutil.DefaultContext(storetypes.NewKVStoreKey("k"), storetypes.NewTransientStoreKey("t")).
		WithChainID(rotateChainID).WithGasMeter(storetypes.NewInfiniteGasMeter())
}

// signProof signs the proof doc for new key pk with priv in mode. For a
// multisig pk, priv is one of its members.
func signProof(t *testing.T, hm *txsigning.HandlerMap, pk cryptotypes.PubKey, priv cryptotypes.PrivKey, mode signing.SignMode) signing.SignatureData {
	t.Helper()
	txData, signerData, err := types.RotatePubKeyProofTxData(rotateChainID, rotateAccNum, rotateAddr, pk, rotateSeq)
	require.NoError(t, err)
	bz, err := hm.GetSignBytes(rotateCtx(), signingv1beta1.SignMode(mode), signerData, txData)
	require.NoError(t, err)
	sig, err := priv.Sign(bz)
	require.NoError(t, err)
	return &signing.SingleSignatureData{SignMode: mode, Signature: sig}
}

func encodeProof(t *testing.T, data signing.SignatureData) []byte {
	t.Helper()
	bz, err := signing.SignatureDataToProto(data).Marshal()
	require.NoError(t, err)
	return bz
}

func multiSig(n int, sigs map[int]signing.SignatureData) *signing.MultiSignatureData {
	m := multisig.NewMultisig(n)
	for i := range n {
		if sig, ok := sigs[i]; ok {
			multisig.AddSignature(m, sig, i)
		}
	}
	return m
}

func TestRotatePubKeyProofSignBytes(t *testing.T) {
	hm := rotateHandlerMap()
	pk := secp256k1.GenPrivKeyFromSecret([]byte("rotate")).PubKey()
	txData, signerData, err := types.RotatePubKeyProofTxData(rotateChainID, rotateAccNum, rotateAddr, pk, rotateSeq)
	require.NoError(t, err)
	require.Equal(t, sdk.AccAddress(pk.Address()).String(), signerData.Address)
	require.Zero(t, signerData.AccountNumber)
	require.Zero(t, signerData.Sequence)

	direct, err := hm.GetSignBytes(rotateCtx(), signingv1beta1.SignMode_SIGN_MODE_DIRECT, signerData, txData)
	require.NoError(t, err)
	require.Equal(t, "0ab8010ab5010a292f636f736d6f732e617574682e763162657461312e526f746174655075624b657950726f6f66446f631287010a0a746573742d636861696e10071a2d636f736d6f7331776668686763743576346a393763747276646868326d6e35746130343768366c61306764746622460a1f2f636f736d6f732e63727970746f2e736563703235366b312e5075624b657912230a2102d9c7bf7890401a5d972dae7b6ff3852f7c8e5c27d488e0c7dff53b4417ed9ff82803120212001a0a746573742d636861696e", hex.EncodeToString(direct))

	amino, err := hm.GetSignBytes(rotateCtx(), signingv1beta1.SignMode_SIGN_MODE_LEGACY_AMINO_JSON, signerData, txData)
	require.NoError(t, err)
	require.Equal(t, `{"account_number":"0","chain_id":"test-chain","fee":{"amount":[],"gas":"0"},"memo":"","msgs":[{"type":"cosmos-sdk/RotatePubKeyProofDoc","value":{"account_number":"7","address":"cosmos1wfhhgct5v4j97ctrvdhh2mn5ta047h6la0gdtf","chain_id":"test-chain","new_pub_key":{"type":"tendermint/PubKeySecp256k1","value":"AtnHv3iQQBpdly2ue2/zhS98jlwn1Ijgx9/1O0QX7Z/4"},"sequence":"3"}}],"sequence":"0"}`, string(amino))

	_, err = hm.GetSignBytes(rotateCtx(), signingv1beta1.SignMode_SIGN_MODE_DIRECT_AUX, signerData, txData)
	require.Error(t, err)
}

func TestVerifyRotatePubKeyProof(t *testing.T) {
	hm := rotateHandlerMap()
	k1 := secp256k1.GenPrivKey()
	mlPriv, err := mldsa65.GenPrivKey()
	require.NoError(t, err)
	k2 := &mlPriv
	k3 := ed25519.GenPrivKey()
	msig := kmultisig.NewLegacyAminoPubKey(2, []cryptotypes.PubKey{k1.PubKey(), k2.PubKey(), k3.PubKey()})
	inner := kmultisig.NewLegacyAminoPubKey(2, []cryptotypes.PubKey{k2.PubKey(), k3.PubKey()})
	nested := kmultisig.NewLegacyAminoPubKey(1, []cryptotypes.PubKey{k1.PubKey(), inner})
	oneOfOne := kmultisig.NewLegacyAminoPubKey(1, []cryptotypes.PubKey{k1.PubKey()})

	direct, amino := signing.SignMode_SIGN_MODE_DIRECT, signing.SignMode_SIGN_MODE_LEGACY_AMINO_JSON
	msigProof := multiSig(3, map[int]signing.SignatureData{
		0: signProof(t, hm, msig, k1, direct),
		1: signProof(t, hm, msig, k2, amino),
	})
	deep := signing.SignatureData(signProof(t, hm, oneOfOne, k1, direct))
	for range 3 {
		deep = multiSig(1, map[int]signing.SignatureData{0: deep})
	}
	setBit := multiSig(1, nil)
	setBit.BitArray.SetIndex(0, true)
	unsetNode, err := (&signing.SignatureDescriptor_Data{Sum: &signing.SignatureDescriptor_Data_Multi_{
		Multi: &signing.SignatureDescriptor_Data_Multi{Bitarray: setBit.BitArray, Signatures: []*signing.SignatureDescriptor_Data{{}}},
	}}).Marshal()
	require.NoError(t, err)

	testCases := []struct {
		name   string
		ctx    func(sdk.Context) sdk.Context
		pk     cryptotypes.PubKey
		proof  []byte
		accNum uint64
		addr   string
		seq    uint64
		ok     bool
	}{
		{name: "secp256k1 direct", pk: k1.PubKey(), proof: encodeProof(t, signProof(t, hm, k1.PubKey(), k1, direct)), ok: true},
		{name: "secp256k1 amino json", pk: k1.PubKey(), proof: encodeProof(t, signProof(t, hm, k1.PubKey(), k1, amino)), ok: true},
		{name: "mldsa65", pk: k2.PubKey(), proof: encodeProof(t, signProof(t, hm, k2.PubKey(), k2, direct)), ok: true},
		{name: "2-of-3 multisig, mixed modes", pk: msig, proof: encodeProof(t, msigProof), ok: true},
		{name: "nested multisig", pk: nested, proof: encodeProof(t, multiSig(2, map[int]signing.SignatureData{
			1: multiSig(2, map[int]signing.SignatureData{
				0: signProof(t, hm, nested, k2, amino),
				1: signProof(t, hm, nested, k3, direct),
			}),
		})), ok: true},
		{name: "empty proof", pk: k1.PubKey()},
		{name: "garbage proof", pk: k1.PubKey(), proof: []byte{0xff, 0xff, 0xff}},
		{name: "unset nested node", pk: oneOfOne, proof: unsetNode},
		{name: "single sig for multisig key", pk: msig, proof: encodeProof(t, signProof(t, hm, msig, k1, direct))},
		{name: "multi sig for leaf key", pk: k1.PubKey(), proof: encodeProof(t, multiSig(1, map[int]signing.SignatureData{0: signProof(t, hm, k1.PubKey(), k1, direct)}))},
		{name: "too deep", pk: oneOfOne, proof: encodeProof(t, deep)},
		{name: "bit array size mismatch", pk: msig, proof: encodeProof(t, multiSig(2, map[int]signing.SignatureData{0: signProof(t, hm, msig, k1, direct)}))},
		{name: "below threshold", pk: msig, proof: encodeProof(t, multiSig(3, map[int]signing.SignatureData{0: signProof(t, hm, msig, k1, direct)}))},
		{name: "direct aux", pk: k1.PubKey(), proof: encodeProof(t, &signing.SingleSignatureData{SignMode: signing.SignMode_SIGN_MODE_DIRECT_AUX, Signature: []byte{1}})},
		{name: "wrong signer", pk: k1.PubKey(), proof: encodeProof(t, signProof(t, hm, k1.PubKey(), k3, direct))},
		{name: "wrong chain", ctx: func(c sdk.Context) sdk.Context { return c.WithChainID("other") }, pk: k1.PubKey(), proof: encodeProof(t, signProof(t, hm, k1.PubKey(), k1, direct))},
		{name: "wrong account number", accNum: rotateAccNum + 1, pk: k1.PubKey(), proof: encodeProof(t, signProof(t, hm, k1.PubKey(), k1, direct))},
		{name: "wrong address", addr: sdk.AccAddress("other_account_______").String(), pk: k1.PubKey(), proof: encodeProof(t, signProof(t, hm, k1.PubKey(), k1, amino))},
		{name: "wrong sequence", seq: rotateSeq + 1, pk: msig, proof: encodeProof(t, msigProof)},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := rotateCtx()
			if tc.ctx != nil {
				ctx = tc.ctx(ctx)
			}
			accNum, addr, seq := rotateAccNum, rotateAddr, rotateSeq
			if tc.accNum != 0 {
				accNum = tc.accNum
			}
			if tc.addr != "" {
				addr = tc.addr
			}
			if tc.seq != 0 {
				seq = tc.seq
			}
			params := types.DefaultParams()
			var err error
			require.NotPanics(t, func() {
				err = types.VerifyRotatePubKeyProof(ctx, hm, ante.DefaultSigVerificationGasConsumer, params, accNum, addr, tc.pk, seq, tc.proof)
			})
			if !tc.ok {
				require.ErrorIs(t, err, types.ErrInvalidPubKeyProof)
				return
			}
			require.NoError(t, err)

			// The proof is charged exactly as the ante handler charges a signature by the key.
			var data signing.SignatureDescriptor_Data
			require.NoError(t, data.Unmarshal(tc.proof))
			meter := storetypes.NewInfiniteGasMeter()
			require.NoError(t, ante.DefaultSigVerificationGasConsumer(meter, signing.SignatureV2{PubKey: tc.pk, Data: signing.SignatureDataFromProto(&data)}, params))
			require.Equal(t, meter.GasConsumed(), ctx.GasMeter().GasConsumed())
			require.NotZero(t, meter.GasConsumed())
		})
	}
}

func TestValidateRotatePubKey(t *testing.T) {
	params := types.DefaultParams()
	secp := secp256k1.GenPrivKey().PubKey()
	ed := ed25519.GenPrivKey().PubKey()
	mlPriv, err := mldsa65.GenPrivKey()
	require.NoError(t, err)
	ml := mlPriv.PubKey()
	r1Priv, err := secp256r1.GenPrivKey()
	require.NoError(t, err)
	r1 := r1Priv.PubKey()
	modCred, err := types.NewModuleCredential("gov", []byte{1})
	require.NoError(t, err)

	keys := func(n int) []cryptotypes.PubKey {
		pks := make([]cryptotypes.PubKey, n)
		for i := range pks {
			pks[i] = secp256k1.GenPrivKey().PubKey()
		}
		return pks
	}
	ms := func(k int, pks ...cryptotypes.PubKey) cryptotypes.PubKey {
		return kmultisig.NewLegacyAminoPubKey(k, pks)
	}
	level2 := ms(1, secp, ms(1, ed, ml))
	packed := ms(1, secp).(*kmultisig.LegacyAminoPubKey).PubKeys
	unpacked := ms(1, secp).(*kmultisig.LegacyAminoPubKey)
	unpacked.PubKeys = []*codectypes.Any{{TypeUrl: "/cosmos.crypto.secp256k1.PubKey", Value: []byte{1}}}
	wide := params
	wide.TxSigLimit = 100

	testCases := []struct {
		name    string
		current cryptotypes.PubKey
		next    cryptotypes.PubKey
		params  types.Params
		ok      bool
	}{
		{name: "secp256k1", current: ed, next: secp, ok: true},
		{name: "ed25519", next: ed, ok: true},
		{name: "mldsa65", current: secp, next: ml, ok: true},
		{name: "secp256r1", next: r1, ok: true},
		{name: "mixed multisig", next: ms(2, secp, ed, ml), ok: true},
		{name: "2-level multisig", next: level2, ok: true},
		{name: "32 subkeys", next: ms(1, keys(32)...), params: wide, ok: true},
		{name: "nil", next: nil},
		{name: "typed nil", next: (*secp256k1.PubKey)(nil)},
		{name: "module credential", next: modCred},
		{name: "secp256k1eth", next: secp256k1eth.GenPrivKey().PubKey()},
		{name: "malformed secp256k1", next: &secp256k1.PubKey{Key: []byte{1, 2}}},
		{name: "malformed mldsa65", next: &mldsa65.PubKey{Key: []byte{1}}},
		{name: "malformed secp256r1", next: &secp256r1.PubKey{}},
		{name: "equals current", current: secp, next: &secp256k1.PubKey{Key: secp.Bytes()}},
		{name: "secp256r1 in multisig", next: ms(1, secp, r1)},
		{name: "3-level multisig", next: ms(1, ms(1, ms(1, secp)))},
		{name: "33 subkeys", next: ms(1, keys(33)...), params: wide},
		{name: "over tx sig limit", next: ms(1, keys(int(params.TxSigLimit)+1)...)},
		{name: "zero threshold", next: &kmultisig.LegacyAminoPubKey{PubKeys: packed}},
		{name: "threshold above subkeys", next: &kmultisig.LegacyAminoPubKey{Threshold: 2, PubKeys: packed}},
		{name: "not unpacked subkey", next: unpacked},
		{name: "nil subkey", next: &kmultisig.LegacyAminoPubKey{Threshold: 1, PubKeys: []*codectypes.Any{nil}}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := params
			if tc.params.TxSigLimit != 0 {
				p = tc.params
			}
			err := types.ValidateRotatePubKey(tc.current, tc.next, p)
			if !tc.ok {
				require.ErrorIs(t, err, types.ErrInvalidNewPubKey)
				return
			}
			require.NoError(t, err)
			require.NotPanics(t, func() { tc.next.Address() })
		})
	}
}
