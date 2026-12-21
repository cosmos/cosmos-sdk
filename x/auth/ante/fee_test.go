package ante_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"cosmossdk.io/math"

	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/testutil/testdata"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
)

func TestDeductFeeDecorator_ZeroGas(t *testing.T) {
	s := SetupTestSuite(t, true)
	s.txBuilder = s.clientCtx.TxConfig.NewTxBuilder()

	mfd := ante.NewDeductFeeDecorator(s.accountKeeper, s.bankKeeper, s.feeGrantKeeper, nil)
	antehandler := sdk.ChainAnteDecorators(mfd)

	// keys and addresses
	accs := s.CreateTestAccounts(1)

	// msg and signatures
	msg := testdata.NewTestMsg(accs[0].acc.GetAddress())
	require.NoError(t, s.txBuilder.SetMsgs(msg))

	// set zero gas
	s.txBuilder.SetGasLimit(0)

	privs, accNums, accSeqs := []cryptotypes.PrivKey{accs[0].priv}, []uint64{0}, []uint64{0}
	tx, err := s.CreateTestTx(s.ctx, privs, accNums, accSeqs, s.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
	require.NoError(t, err)

	// Set IsCheckTx to true
	s.ctx = s.ctx.WithIsCheckTx(true)

	_, err = antehandler(s.ctx, tx, false)
	require.Error(t, err)

	// zero gas is accepted in simulation mode
	_, err = antehandler(s.ctx, tx, true)
	require.NoError(t, err)
}

func TestEnsureMempoolFees(t *testing.T) {
	s := SetupTestSuite(t, true) // setup
	s.txBuilder = s.clientCtx.TxConfig.NewTxBuilder()

	mfd := ante.NewDeductFeeDecorator(s.accountKeeper, s.bankKeeper, s.feeGrantKeeper, nil)
	antehandler := sdk.ChainAnteDecorators(mfd)

	// keys and addresses
	accs := s.CreateTestAccounts(1)

	// msg and signatures
	msg := testdata.NewTestMsg(accs[0].acc.GetAddress())
	feeAmount := testdata.NewTestFeeAmount()
	gasLimit := uint64(15)
	require.NoError(t, s.txBuilder.SetMsgs(msg))
	s.txBuilder.SetFeeAmount(feeAmount)
	s.txBuilder.SetGasLimit(gasLimit)

	s.bankKeeper.EXPECT().SendCoinsFromAccountToModule(gomock.Any(), accs[0].acc.GetAddress(), authtypes.FeeCollectorName, feeAmount).Return(nil).Times(3)

	privs, accNums, accSeqs := []cryptotypes.PrivKey{accs[0].priv}, []uint64{0}, []uint64{0}
	tx, err := s.CreateTestTx(s.ctx, privs, accNums, accSeqs, s.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
	require.NoError(t, err)

	// Set high gas price so standard test fee fails
	atomPrice := sdk.NewDecCoinFromDec("atom", math.LegacyNewDec(20))
	highGasPrice := []sdk.DecCoin{atomPrice}
	s.ctx = s.ctx.WithMinGasPrices(highGasPrice)

	// Set IsCheckTx to true
	s.ctx = s.ctx.WithIsCheckTx(true)

	// antehandler errors with insufficient fees
	_, err = antehandler(s.ctx, tx, false)
	require.NotNil(t, err, "Decorator should have errored on too low fee for local gasPrice")

	// antehandler should not error since we do not check minGasPrice in simulation mode
	cacheCtx, _ := s.ctx.CacheContext()
	_, err = antehandler(cacheCtx, tx, true)
	require.Nil(t, err, "Decorator should not have errored in simulation mode")

	// Set IsCheckTx to false
	s.ctx = s.ctx.WithIsCheckTx(false)

	// antehandler should not error since we do not check minGasPrice in DeliverTx
	_, err = antehandler(s.ctx, tx, false)
	require.Nil(t, err, "MempoolFeeDecorator returned error in DeliverTx")

	// Set IsCheckTx back to true for testing sufficient mempool fee
	s.ctx = s.ctx.WithIsCheckTx(true)

	atomPrice = sdk.NewDecCoinFromDec("atom", math.LegacyNewDec(1).Quo(math.LegacyNewDec(100000)))
	lowGasPrice := []sdk.DecCoin{atomPrice}
	s.ctx = s.ctx.WithMinGasPrices(lowGasPrice)

	newCtx, err := antehandler(s.ctx, tx, false)
	require.Nil(t, err, "Decorator should not have errored on fee higher than local gasPrice")
	// Priority is the smallest gas price amount in any denom. Since we have only 1 gas price
	// of 10atom, the priority here is 10.
	require.Equal(t, int64(10), newCtx.Priority())
}

func TestDeductFees(t *testing.T) {
	s := SetupTestSuite(t, false)
	s.txBuilder = s.clientCtx.TxConfig.NewTxBuilder()

	// keys and addresses
	accs := s.CreateTestAccounts(1)

	// msg and signatures
	msg := testdata.NewTestMsg(accs[0].acc.GetAddress())
	feeAmount := testdata.NewTestFeeAmount()
	gasLimit := testdata.NewTestGasLimit()
	require.NoError(t, s.txBuilder.SetMsgs(msg))
	s.txBuilder.SetFeeAmount(feeAmount)
	s.txBuilder.SetGasLimit(gasLimit)

	privs, accNums, accSeqs := []cryptotypes.PrivKey{accs[0].priv}, []uint64{0}, []uint64{0}
	tx, err := s.CreateTestTx(s.ctx, privs, accNums, accSeqs, s.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
	require.NoError(t, err)

	dfd := ante.NewDeductFeeDecorator(s.accountKeeper, s.bankKeeper, nil, nil)
	antehandler := sdk.ChainAnteDecorators(dfd)
	s.bankKeeper.EXPECT().SendCoinsFromAccountToModule(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(sdkerrors.ErrInsufficientFunds)

	_, err = antehandler(s.ctx, tx, false)

	require.NotNil(t, err, "Tx did not error when fee payer had insufficient funds")

	s.bankKeeper.EXPECT().SendCoinsFromAccountToModule(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
	_, err = antehandler(s.ctx, tx, false)

	require.Nil(t, err, "Tx errored after account has been set with sufficient funds")
}

// restoreFeeRecipientModule resets the package-level fee recipient after the
// test so that WithFeeRecipientModule calls do not leak into other tests.
func restoreFeeRecipientModule(t *testing.T) {
	t.Helper()
	orig := ante.FeeRecipientModule
	t.Cleanup(func() { ante.FeeRecipientModule = orig })
}

func TestDeductFees_WithFeeRecipientModule(t *testing.T) {
	restoreFeeRecipientModule(t)
	tests := []struct {
		name            string
		recipientModule string
		expRecipient    string
	}{
		{
			name:            "default sends to fee_collector",
			recipientModule: "",
			expRecipient:    authtypes.FeeCollectorName,
		},
		{
			name:            "overridden module receives fees",
			recipientModule: "mint",
			expRecipient:    "mint",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := SetupTestSuite(t, false)
			s.txBuilder = s.clientCtx.TxConfig.NewTxBuilder()

			accs := s.CreateTestAccounts(1)

			msg := testdata.NewTestMsg(accs[0].acc.GetAddress())
			feeAmount := testdata.NewTestFeeAmount()
			gasLimit := testdata.NewTestGasLimit()
			require.NoError(t, s.txBuilder.SetMsgs(msg))
			s.txBuilder.SetFeeAmount(feeAmount)
			s.txBuilder.SetGasLimit(gasLimit)

			privs, accNums, accSeqs := []cryptotypes.PrivKey{accs[0].priv}, []uint64{0}, []uint64{0}
			tx, err := s.CreateTestTx(s.ctx, privs, accNums, accSeqs, s.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
			require.NoError(t, err)

			dfd := ante.NewDeductFeeDecorator(s.accountKeeper, s.bankKeeper, nil, nil)
			if tc.recipientModule != "" {
				dfd = dfd.WithFeeRecipientModule(tc.recipientModule)
			}
			antehandler := sdk.ChainAnteDecorators(dfd)

			// Expect SendCoinsFromAccountToModule to be called with the correct recipient
			s.bankKeeper.EXPECT().SendCoinsFromAccountToModule(
				gomock.Any(), accs[0].acc.GetAddress(), tc.expRecipient, feeAmount,
			).Return(nil)

			_, err = antehandler(s.ctx, tx, false)
			require.NoError(t, err)
		})
	}
}

// A decorator configured with a custom fee recipient must keep using it even
// when another DeductFeeDecorator is constructed afterwards.
func TestDeductFees_RecipientNotClobberedByLaterDecorator(t *testing.T) {
	restoreFeeRecipientModule(t)
	s := SetupTestSuite(t, false)
	s.txBuilder = s.clientCtx.TxConfig.NewTxBuilder()
	accs := s.CreateTestAccounts(1)

	msg := testdata.NewTestMsg(accs[0].acc.GetAddress())
	feeAmount := testdata.NewTestFeeAmount()
	require.NoError(t, s.txBuilder.SetMsgs(msg))
	s.txBuilder.SetFeeAmount(feeAmount)
	s.txBuilder.SetGasLimit(testdata.NewTestGasLimit())
	tx, err := s.CreateTestTx(s.ctx, []cryptotypes.PrivKey{accs[0].priv}, []uint64{0}, []uint64{0}, s.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
	require.NoError(t, err)

	custom := ante.NewDeductFeeDecorator(s.accountKeeper, s.bankKeeper, nil, nil).WithFeeRecipientModule("mint")
	// e.g. a second ante chain built by the app, redirected somewhere else so
	// the package-level recipient no longer points at "mint".
	_ = ante.NewDeductFeeDecorator(s.accountKeeper, s.bankKeeper, nil, nil).WithFeeRecipientModule("distribution")
	require.Equal(t, "distribution", ante.FeeRecipientModule)

	s.bankKeeper.EXPECT().SendCoinsFromAccountToModule(gomock.Any(), accs[0].acc.GetAddress(), "mint", feeAmount).Return(nil)

	_, err = sdk.ChainAnteDecorators(custom)(s.ctx, tx, false)
	require.NoError(t, err)
}

func TestFeeRecipients(t *testing.T) {
	restoreFeeRecipientModule(t)
	s := SetupTestSuite(t, false)
	newDfd := func() ante.DeductFeeDecorator {
		return ante.NewDeductFeeDecorator(s.accountKeeper, s.bankKeeper, nil, nil)
	}

	// Decorators that are built but not installed are not recorded, whether they
	// were built for a replaced ante handler or for another app in the process.
	registry := ante.NewFeeRecipients()
	_ = newDfd()
	_ = ante.NewFeeRecipients().Install(newDfd())
	registry.Install(newDfd().WithFeeRecipientModule("poa-test"))
	require.Equal(t, []string{"poa-test"}, registry.Modules())

	// A redirected copy does not redirect the original: installing both
	// records both recipients.
	registry = ante.NewFeeRecipients()
	base := newDfd()
	redirected := base.WithFeeRecipientModule("poa-test")
	registry.Install(redirected)
	registry.Install(base)
	require.Equal(t, []string{authtypes.FeeCollectorName, "poa-test"}, registry.Modules())

	// A nil registry is a no-op.
	var nilRegistry *ante.FeeRecipients
	require.NotPanics(t, func() { _ = nilRegistry.Install(base) })
	require.Empty(t, nilRegistry.Modules())
}

func TestNewAnteHandlerRecordsFeeRecipient(t *testing.T) {
	s := SetupTestSuite(t, false)
	registry := ante.NewFeeRecipients()
	_, err := ante.NewAnteHandler(ante.HandlerOptions{
		AccountKeeper:   s.accountKeeper,
		BankKeeper:      s.bankKeeper,
		SignModeHandler: s.clientCtx.TxConfig.SignModeHandler(),
		FeeRecipients:   registry,
	})
	require.NoError(t, err)
	require.Equal(t, []string{authtypes.FeeCollectorName}, registry.Modules())
}
