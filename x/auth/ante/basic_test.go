package ante_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	kmultisig "github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256r1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/crypto/types/multisig"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/testutil/testdata"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	"github.com/cosmos/cosmos-sdk/x/auth/types"
)

func TestValidateBasic(t *testing.T) {
	suite := SetupTestSuite(t, true)
	suite.txBuilder = suite.clientCtx.TxConfig.NewTxBuilder()

	// keys and addresses
	priv1, _, addr1 := testdata.KeyTestPubAddr()

	// msg and signatures
	msg := testdata.NewTestMsg(addr1)
	feeAmount := testdata.NewTestFeeAmount()
	gasLimit := testdata.NewTestGasLimit()
	require.NoError(t, suite.txBuilder.SetMsgs(msg))
	suite.txBuilder.SetFeeAmount(feeAmount)
	suite.txBuilder.SetGasLimit(gasLimit)

	privs, accNums, accSeqs := []cryptotypes.PrivKey{}, []uint64{}, []uint64{}
	invalidTx, err := suite.CreateTestTx(suite.ctx, privs, accNums, accSeqs, suite.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
	require.NoError(t, err)

	vbd := ante.NewValidateBasicDecorator()
	antehandler := sdk.ChainAnteDecorators(vbd)
	_, err = antehandler(suite.ctx, invalidTx, false)

	require.ErrorIs(t, err, sdkerrors.ErrNoSignatures, "Did not error on invalid tx")

	privs, accNums, accSeqs = []cryptotypes.PrivKey{priv1}, []uint64{0}, []uint64{0}
	validTx, err := suite.CreateTestTx(suite.ctx, privs, accNums, accSeqs, suite.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
	require.NoError(t, err)

	_, err = antehandler(suite.ctx, validTx, false)
	require.NoError(t, err, "ValidateBasicDecorator returned error on valid tx. err: %v", err)

	// test decorator skips on recheck
	suite.ctx = suite.ctx.WithIsReCheckTx(true)

	// decorator should skip processing invalidTx on recheck and thus return nil-error
	_, err = antehandler(suite.ctx, invalidTx, false)

	require.NoError(t, err, "ValidateBasicDecorator ran on ReCheck")
}

func TestValidateMemo(t *testing.T) {
	suite := SetupTestSuite(t, true)
	suite.txBuilder = suite.clientCtx.TxConfig.NewTxBuilder()

	// keys and addresses
	priv1, _, addr1 := testdata.KeyTestPubAddr()

	// msg and signatures
	msg := testdata.NewTestMsg(addr1)
	feeAmount := testdata.NewTestFeeAmount()
	gasLimit := testdata.NewTestGasLimit()
	require.NoError(t, suite.txBuilder.SetMsgs(msg))
	suite.txBuilder.SetFeeAmount(feeAmount)
	suite.txBuilder.SetGasLimit(gasLimit)

	privs, accNums, accSeqs := []cryptotypes.PrivKey{priv1}, []uint64{0}, []uint64{0}
	suite.txBuilder.SetMemo(strings.Repeat("01234567890", 500))
	invalidTx, err := suite.CreateTestTx(suite.ctx, privs, accNums, accSeqs, suite.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
	require.NoError(t, err)

	// require that long memos get rejected
	vmd := ante.NewValidateMemoDecorator(suite.accountKeeper)
	antehandler := sdk.ChainAnteDecorators(vmd)
	_, err = antehandler(suite.ctx, invalidTx, false)

	require.ErrorIs(t, err, sdkerrors.ErrMemoTooLarge, "Did not error on tx with high memo")

	suite.txBuilder.SetMemo(strings.Repeat("01234567890", 10))
	validTx, err := suite.CreateTestTx(suite.ctx, privs, accNums, accSeqs, suite.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
	require.NoError(t, err)

	// require small memos pass ValidateMemo Decorator
	_, err = antehandler(suite.ctx, validTx, false)
	require.NoError(t, err, "ValidateMemoDecorator returned error on valid tx. err: %v", err)
}

func TestConsumeGasForTxSize(t *testing.T) {
	suite := SetupTestSuite(t, true)
	antehandler := sdk.ChainAnteDecorators(ante.NewConsumeGasForTxSizeDecorator(suite.accountKeeper))

	sign := func(priv cryptotypes.PrivKey) *signing.SingleSignatureData {
		sig, err := priv.Sign([]byte("msg"))
		require.NoError(t, err)
		return &signing.SingleSignatureData{SignMode: signing.SignMode_SIGN_MODE_DIRECT, Signature: sig}
	}
	secpPriv, _, _ := testdata.KeyTestPubAddr()
	r1Priv, err := secp256r1.GenPrivKey()
	require.NoError(t, err)
	mlPrivs := make([]cryptotypes.PrivKey, 3)
	mlPubs := make([]cryptotypes.PubKey, 3)
	mlMultiSigData := multisig.NewMultisig(3)
	for i := range mlPrivs {
		sk, err := mldsa65.GenPrivKey()
		require.NoError(t, err)
		mlPrivs[i], mlPubs[i] = &sk, sk.PubKey()
		multisig.AddSignature(mlMultiSigData, sign(mlPrivs[i]), i)
	}

	testCases := []struct {
		name       string
		pubkey     cryptotypes.PubKey
		sigData    signing.SignatureData
		simData    signing.SignatureData
		txSigLimit uint64 // 0 keeps the default
	}{
		{"secp256k1", secpPriv.PubKey(), sign(secpPriv), nil, 0},
		{"secp256k1, incomplete multisig data", secpPriv.PubKey(), sign(secpPriv), multisig.NewMultisig(2), 0},
		{"secp256r1", r1Priv.PubKey(), sign(r1Priv), nil, 0},
		{"ml-dsa-65", mlPubs[0], sign(mlPrivs[0]), nil, 0},
		// a TxSigLimit of 1 makes the member signatures outweigh the TxSigLimit estimate
		{"ml-dsa-65 multisig", kmultisig.NewLegacyAminoPubKey(3, mlPubs), mlMultiSigData, multisig.NewMultisig(3), 1},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			params := types.DefaultParams()
			if tc.txSigLimit != 0 {
				params.TxSigLimit = tc.txSigLimit
			}
			require.NoError(t, suite.accountKeeper.Params.Set(suite.ctx, params))

			suite.txBuilder = suite.clientCtx.TxConfig.NewTxBuilder()
			require.NoError(t, suite.txBuilder.SetMsgs(testdata.NewTestMsg(sdk.AccAddress(tc.pubkey.Address()))))
			suite.txBuilder.SetFeeAmount(testdata.NewTestFeeAmount())
			suite.txBuilder.SetGasLimit(testdata.NewTestGasLimit())
			suite.txBuilder.SetMemo(strings.Repeat("01234567890", 10))
			require.NoError(t, suite.txBuilder.SetSignatures(signing.SignatureV2{PubKey: tc.pubkey, Data: tc.sigData}))
			tx := suite.txBuilder.GetTx()
			txBytes, err := suite.clientCtx.TxConfig.TxEncoder()(tx)
			require.NoError(t, err)

			// track how much gas is necessary to retrieve parameters
			paramsCtx := suite.ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
			suite.accountKeeper.GetParams(paramsCtx)
			expectedGas := storetypes.Gas(len(txBytes))*params.TxSizeCostPerByte + paramsCtx.GasMeter().GasConsumed()

			ctx := suite.ctx.WithTxBytes(txBytes).WithGasMeter(storetypes.NewInfiniteGasMeter())
			_, err = antehandler(ctx, tx, false)
			require.NoError(t, err)
			require.Equal(t, expectedGas, ctx.GasMeter().GasConsumed(), "Decorator did not consume the correct amount of gas")

			// simulation must not underestimate gas of this decorator even with nil signatures
			require.NoError(t, suite.txBuilder.SetSignatures(signing.SignatureV2{PubKey: tc.pubkey, Data: tc.simData}))
			simTx := suite.txBuilder.GetTx()
			simTxBytes, err := suite.clientCtx.TxConfig.TxEncoder()(simTx)
			require.NoError(t, err)
			require.Less(t, len(simTxBytes), len(txBytes), "simulated tx still has signatures")

			simCtx := suite.ctx.WithTxBytes(simTxBytes).WithGasMeter(storetypes.NewInfiniteGasMeter())
			_, err = antehandler(simCtx, simTx, true)
			require.NoError(t, err)
			require.GreaterOrEqual(t, simCtx.GasMeter().GasConsumed(), expectedGas, "Simulate mode underestimates gas on AnteDecorator")
		})
	}
	require.NoError(t, suite.accountKeeper.Params.Set(suite.ctx, types.DefaultParams()))
}

// TestConsumeGasForTxSizeSimulateKeyType checks that simulate sizes a missing signature for the signer's stored
// pubkey, else the tx pubkey, so it doesn't underestimate an ML-DSA-65 signature.
func TestConsumeGasForTxSizeSimulateKeyType(t *testing.T) {
	suite := SetupTestSuite(t, true)
	antehandler := sdk.ChainAnteDecorators(ante.NewConsumeGasForTxSizeDecorator(suite.accountKeeper))
	_, secpPub, _ := testdata.KeyTestPubAddr()

	testCases := []struct {
		name     string
		storeKey bool
		simPub   func(mlPub cryptotypes.PubKey) cryptotypes.PubKey
	}{
		{"stored key, nil tx pubkey", true, func(cryptotypes.PubKey) cryptotypes.PubKey { return nil }},
		{"stored key wins over tx pubkey", true, func(cryptotypes.PubKey) cryptotypes.PubKey { return secpPub }},
		{"no stored key, tx pubkey", false, func(pk cryptotypes.PubKey) cryptotypes.PubKey { return pk }},
	}
	for i, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			sk, err := mldsa65.GenPrivKey()
			require.NoError(t, err)
			addr := sdk.AccAddress(sk.PubKey().Address())
			acc := suite.accountKeeper.NewAccountWithAddress(suite.ctx, addr)
			require.NoError(t, acc.SetAccountNumber(uint64(i+1000)))
			if tc.storeKey {
				require.NoError(t, acc.SetPubKey(sk.PubKey()))
			}
			suite.accountKeeper.SetAccount(suite.ctx, acc)

			suite.txBuilder = suite.clientCtx.TxConfig.NewTxBuilder()
			require.NoError(t, suite.txBuilder.SetMsgs(testdata.NewTestMsg(addr)))
			suite.txBuilder.SetFeeAmount(testdata.NewTestFeeAmount())
			suite.txBuilder.SetGasLimit(testdata.NewTestGasLimit())
			tx, err := suite.CreateTestTx(suite.ctx, []cryptotypes.PrivKey{&sk}, []uint64{0}, []uint64{0}, suite.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
			require.NoError(t, err)
			txBytes, err := suite.clientCtx.TxConfig.TxEncoder()(tx)
			require.NoError(t, err)

			ctx := suite.ctx.WithTxBytes(txBytes).WithGasMeter(storetypes.NewInfiniteGasMeter())
			_, err = antehandler(ctx, tx, false)
			require.NoError(t, err)
			gas := ctx.GasMeter().GasConsumed()

			txBuilder, err := suite.clientCtx.TxConfig.WrapTxBuilder(tx)
			require.NoError(t, err)
			require.NoError(t, txBuilder.SetSignatures(signing.SignatureV2{PubKey: tc.simPub(sk.PubKey())}))
			simTxBytes, err := suite.clientCtx.TxConfig.TxEncoder()(txBuilder.GetTx())
			require.NoError(t, err)

			simCtx := suite.ctx.WithTxBytes(simTxBytes).WithGasMeter(storetypes.NewInfiniteGasMeter())
			_, err = antehandler(simCtx, txBuilder.GetTx(), true)
			require.NoError(t, err)
			require.GreaterOrEqual(t, simCtx.GasMeter().GasConsumed(), gas)
		})
	}
}

func TestTxTimeoutHeightDecorator(t *testing.T) {
	suite := SetupTestSuite(t, true)

	antehandler := sdk.ChainAnteDecorators(ante.NewTxTimeoutHeightDecorator())

	// keys and addresses
	priv1, _, addr1 := testdata.KeyTestPubAddr()

	currentTime := time.Now()

	// msg and signatures
	msg := testdata.NewTestMsg(addr1)
	feeAmount := testdata.NewTestFeeAmount()
	gasLimit := testdata.NewTestGasLimit()

	testCases := []struct {
		name             string
		timeout          uint64
		height           int64
		timeoutTimestamp time.Time
		timestamp        time.Time
		expectedErr      error
		checkTx          bool
		initialBlock     bool
	}{
		{"default value", 0, 10, time.Time{}, time.Time{}, nil, false, false},
		{"no timeout (greater height)", 15, 10, time.Time{}, time.Time{}, nil, false, false},
		{"no timeout (same height)", 10, 10, time.Time{}, time.Time{}, nil, false, false},
		{"timeout during CheckTx (same height)", 10, 10, time.Time{}, time.Time{}, sdkerrors.ErrTxTimeoutHeight, true, false},
		{"no timeout during initial block CheckTx (same height)", 10, 10, time.Time{}, time.Time{}, nil, true, true},
		{"timeout (smaller height)", 9, 10, time.Time{}, time.Time{}, sdkerrors.ErrTxTimeoutHeight, false, false},
		{"no timeout (timeout after timestamp)", 0, 20, currentTime.Add(time.Minute), currentTime, nil, false, false},
		{"no timeout (current time)", 0, 20, currentTime, currentTime, nil, false, false},
		{"timeout during CheckTx (current time)", 0, 20, currentTime, currentTime, sdkerrors.ErrTxTimeout, true, false},
		{"no timeout during initial block CheckTx (current time)", 0, 20, currentTime, currentTime, nil, true, true},
		{"timeout before timestamp", 0, 20, currentTime, currentTime.Add(time.Minute), sdkerrors.ErrTxTimeout, false, false},
		{"tx contain both timeouts, timeout (timeout before timestamp)", 15, 10, currentTime, currentTime.Add(time.Minute), sdkerrors.ErrTxTimeout, false, false},
		{"tx contain both timeout, no timeout", 15, 10, currentTime.Add(time.Minute), currentTime, nil, false, false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			suite.txBuilder = suite.clientCtx.TxConfig.NewTxBuilder()

			require.NoError(t, suite.txBuilder.SetMsgs(msg))

			suite.txBuilder.SetFeeAmount(feeAmount)
			suite.txBuilder.SetGasLimit(gasLimit)
			suite.txBuilder.SetMemo(strings.Repeat("01234567890", 10))
			suite.txBuilder.SetTimeoutHeight(tc.timeout)
			suite.txBuilder.SetTimeoutTimestamp(tc.timeoutTimestamp)

			privs, accNums, accSeqs := []cryptotypes.PrivKey{priv1}, []uint64{0}, []uint64{0}
			tx, err := suite.CreateTestTx(suite.ctx, privs, accNums, accSeqs, suite.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
			require.NoError(t, err)

			ctx := suite.ctx.WithBlockHeight(tc.height).WithBlockTime(tc.timestamp).WithIsCheckTx(tc.checkTx).WithIsInitialBlock(tc.initialBlock)
			_, err = antehandler(ctx, tx, true)
			require.ErrorIs(t, err, tc.expectedErr)
		})
	}
}
