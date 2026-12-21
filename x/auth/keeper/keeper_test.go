package keeper_test

import (
	"testing"

	"github.com/stretchr/testify/suite"

	"cosmossdk.io/core/header"

	"github.com/cosmos/cosmos-sdk/baseapp"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/runtime"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"
	"github.com/cosmos/cosmos-sdk/x/auth"
	authcodec "github.com/cosmos/cosmos-sdk/x/auth/codec"
	"github.com/cosmos/cosmos-sdk/x/auth/keeper"
	"github.com/cosmos/cosmos-sdk/x/auth/types"
)

const (
	holder     = "holder"
	multiPerm  = "multiple permissions account"
	randomPerm = "random permission"
)

var (
	multiPermAcc  = types.NewEmptyModuleAccount(multiPerm, types.Burner, types.Minter, types.Staking)
	randomPermAcc = types.NewEmptyModuleAccount(randomPerm, "random")
)

func getMaccPerms() map[string][]string {
	return map[string][]string{
		"fee_collector":          nil,
		"mint":                   {"minter"},
		"bonded_tokens_pool":     {"burner", "staking"},
		"not_bonded_tokens_pool": {"burner", "staking"},
		multiPerm:                {"burner", "minter", "staking"},
		randomPerm:               {"random"},
	}
}

type KeeperTestSuite struct {
	suite.Suite

	ctx sdk.Context

	queryClient   types.QueryClient
	accountKeeper keeper.AccountKeeper
	msgServer     types.MsgServer
	encCfg        moduletestutil.TestEncodingConfig
}

func (suite *KeeperTestSuite) SetupTest() {
	suite.encCfg = moduletestutil.MakeTestEncodingConfig(auth.AppModuleBasic{})

	key := storetypes.NewKVStoreKey(types.StoreKey)
	storeService := runtime.NewKVStoreService(key)
	testCtx := testutil.DefaultContextWithDB(suite.T(), key, storetypes.NewTransientStoreKey("transient_test"))
	suite.ctx = testCtx.Ctx.WithHeaderInfo(header.Info{})

	suite.accountKeeper = keeper.NewAccountKeeper(
		suite.encCfg.Codec,
		storeService,
		types.ProtoBaseAccount,
		getMaccPerms(),
		authcodec.NewBech32Codec("cosmos"),
		"cosmos",
		types.NewModuleAddress("gov").String(),
	)
	suite.msgServer = keeper.NewMsgServerImpl(suite.accountKeeper)
	queryHelper := baseapp.NewQueryServerTestHelper(suite.ctx, suite.encCfg.InterfaceRegistry)
	types.RegisterQueryServer(queryHelper, keeper.NewQueryServer(suite.accountKeeper))
	suite.queryClient = types.NewQueryClient(queryHelper)
}

func TestKeeperTestSuite(t *testing.T) {
	suite.Run(t, new(KeeperTestSuite))
}

func (suite *KeeperTestSuite) TestSupply_ValidatePermissions() {
	err := suite.accountKeeper.ValidatePermissions(multiPermAcc)
	suite.Require().NoError(err)

	err = suite.accountKeeper.ValidatePermissions(randomPermAcc)
	suite.Require().NoError(err)

	// unregistered permissions
	otherAcc := types.NewEmptyModuleAccount("other", "other")
	err = suite.accountKeeper.ValidatePermissions(otherAcc)
	suite.Require().Error(err)
}

func (suite *KeeperTestSuite) TestInitGenesis() {
	suite.SetupTest() // reset

	// Check if params are set
	genState := types.GenesisState{
		Params: types.Params{
			MaxMemoCharacters:      types.DefaultMaxMemoCharacters + 1,
			TxSigLimit:             types.DefaultTxSigLimit + 1,
			TxSizeCostPerByte:      types.DefaultTxSizeCostPerByte + 1,
			SigVerifyCostED25519:   types.DefaultSigVerifyCostED25519 + 1,
			SigVerifyCostSecp256k1: types.DefaultSigVerifyCostSecp256k1 + 1,
		},
	}

	ctx := suite.ctx
	suite.accountKeeper.InitGenesis(ctx, genState)

	params := suite.accountKeeper.GetParams(ctx)
	suite.Require().Equal(genState.Params.MaxMemoCharacters, params.MaxMemoCharacters, "MaxMemoCharacters")
	suite.Require().Equal(genState.Params.TxSigLimit, params.TxSigLimit, "TxSigLimit")
	suite.Require().Equal(genState.Params.TxSizeCostPerByte, params.TxSizeCostPerByte, "TxSizeCostPerByte")
	suite.Require().Equal(genState.Params.SigVerifyCostED25519, params.SigVerifyCostED25519, "SigVerifyCostED25519")
	suite.Require().Equal(genState.Params.SigVerifyCostSecp256k1, params.SigVerifyCostSecp256k1, "SigVerifyCostSecp256k1")

	suite.SetupTest() // reset
	ctx = suite.ctx
	// Fix duplicate account numbers
	pubKey1 := ed25519.GenPrivKey().PubKey()
	pubKey2 := ed25519.GenPrivKey().PubKey()
	accts := []sdk.AccountI{
		&types.BaseAccount{
			Address:       sdk.AccAddress(pubKey1.Address()).String(),
			PubKey:        codectypes.UnsafePackAny(pubKey1),
			AccountNumber: 0,
			Sequence:      5,
		},
		&types.ModuleAccount{
			BaseAccount: &types.BaseAccount{
				Address:       types.NewModuleAddress("testing").String(),
				PubKey:        nil,
				AccountNumber: 0,
				Sequence:      6,
			},
			Name:        "testing",
			Permissions: nil,
		},
		&types.BaseAccount{
			Address:       sdk.AccAddress(pubKey2.Address()).String(),
			PubKey:        codectypes.UnsafePackAny(pubKey2),
			AccountNumber: 5,
			Sequence:      7,
		},
	}
	genState = types.GenesisState{
		Params:   types.DefaultParams(),
		Accounts: nil,
	}
	for _, acct := range accts {
		genState.Accounts = append(genState.Accounts, codectypes.UnsafePackAny(acct))
	}

	suite.accountKeeper.InitGenesis(ctx, genState)

	keeperAccts := suite.accountKeeper.GetAllAccounts(ctx)
	// len(accts)+1 because we initialize fee_collector account after the genState accounts
	suite.Require().Equal(len(keeperAccts), len(accts)+1, "number of accounts in the keeper vs in genesis state")
	for _, genAcct := range accts {
		genAcctAddr := genAcct.GetAddress()
		var keeperAcct sdk.AccountI
		for _, kacct := range keeperAccts {
			if genAcctAddr.Equals(kacct.GetAddress()) {
				keeperAcct = kacct
				break
			}
		}
		suite.Require().NotNilf(keeperAcct, "genesis account %s not in keeper accounts", genAcctAddr)
		suite.Require().Equal(genAcct.GetPubKey(), keeperAcct.GetPubKey())
		suite.Require().Equal(genAcct.GetSequence(), keeperAcct.GetSequence())
	}

	// fee_collector module account should be created during InitGenesis
	feeCollector := suite.accountKeeper.GetModuleAccount(ctx, "fee_collector")
	suite.Require().NotNil(feeCollector)
	// Hash-based IDs always have top bit set
	suite.Require().NotZero(feeCollector.GetAccountNumber()&(uint64(1)<<63), "fee_collector account number should have top bit set")

	// NextAccountNumber should produce a hash-based ID (top bit set) for any account
	acc := types.NewBaseAccountWithAddress(sdk.AccAddress(pubKey1.Address()))
	nextNum := suite.accountKeeper.NextAccountNumber(ctx, acc)
	suite.Require().NotZero(nextNum&(uint64(1)<<63), "NextAccountNumber should produce hash-based ID with top bit set")

	// NextAccountNumber is deterministic: same context + same account => same ID
	nextNum2 := suite.accountKeeper.NextAccountNumber(ctx, acc)
	suite.Require().Equal(nextNum, nextNum2, "NextAccountNumber should be deterministic")

	// Different accounts in the same context get different IDs
	acc2 := types.NewBaseAccountWithAddress(sdk.AccAddress(pubKey2.Address()))
	nextNum3 := suite.accountKeeper.NextAccountNumber(ctx, acc2)
	suite.Require().NotEqual(nextNum, nextNum3, "different addresses should produce different IDs")

	suite.SetupTest() // reset
	ctx = suite.ctx
	// one zero account still gets set via genesis
	genState = types.GenesisState{
		Params: types.DefaultParams(),
		Accounts: []*codectypes.Any{
			codectypes.UnsafePackAny(&types.BaseAccount{
				Address:       sdk.AccAddress(pubKey1.Address()).String(),
				PubKey:        codectypes.UnsafePackAny(pubKey1),
				AccountNumber: 0,
				Sequence:      5,
			}),
		},
	}

	suite.accountKeeper.InitGenesis(ctx, genState)

	keeperAccts = suite.accountKeeper.GetAllAccounts(ctx)
	// len(genState.Accounts)+1 because we initialize fee_collector after the genState accounts
	suite.Require().Equal(len(keeperAccts), len(genState.Accounts)+1, "number of accounts in the keeper vs in genesis state")

	// Genesis account retains its explicit account number
	suite.Require().Equal(0, int(suite.accountKeeper.GetAccount(ctx, sdk.AccAddress(pubKey1.Address())).GetAccountNumber()))
	// fee_collector gets a hash-based ID
	feeCollector = suite.accountKeeper.GetModuleAccount(ctx, "fee_collector")
	suite.Require().NotNil(feeCollector)
	suite.Require().NotZero(feeCollector.GetAccountNumber()&(uint64(1)<<63), "fee_collector should have hash-based ID")
}

func (suite *KeeperTestSuite) TestAccountNumberIndex() {
	ctx, ak, require := suite.ctx, suite.accountKeeper, suite.Require()
	addr := sdk.AccAddress(ed25519.GenPrivKey().PubKey().Address())
	acc := ak.NewAccountWithAddress(ctx, addr)
	ak.SetAccount(ctx, acc)
	number := acc.GetAccountNumber()
	setGas := func() uint64 {
		before := ctx.GasMeter().GasConsumed()
		ak.SetAccount(ctx, acc)
		return ctx.GasMeter().GasConsumed() - before
	}
	byNumber := func(number uint64) sdk.AccAddress {
		addr, _ := ak.Accounts.Indexes.Number.MatchExact(ctx, number)
		return addr
	}

	// a write of the same number leaves the entry in place
	sameNumber := setGas()
	require.Equal(addr, byNumber(number))

	// a write of another number moves it
	require.NoError(acc.SetAccountNumber(number + 1))
	require.Greater(setGas(), sameNumber)
	require.Nil(byNumber(number))
	require.Equal(addr, byNumber(number+1))
}

func (suite *KeeperTestSuite) TestIncrementSequence() {
	ctx, ak, require := suite.ctx, suite.accountKeeper, suite.Require()
	mlDsa, err := mldsa65.GenPrivKey()
	require.NoError(err)

	for _, tc := range []struct {
		name   string
		pubKey cryptotypes.PubKey
		apart  bool // whether the sequence is kept apart from the account
	}{
		{"small pubkey", ed25519.GenPrivKey().PubKey(), false},
		{"large pubkey", mlDsa.PubKey(), true},
	} {
		suite.Run(tc.name, func() {
			addr := sdk.AccAddress(tc.pubKey.Address())
			acc := ak.NewAccountWithAddress(ctx, addr)
			require.NoError(acc.SetPubKey(tc.pubKey))
			ak.SetAccount(ctx, acc)

			require.NoError(ak.IncrementSequence(ctx, acc))
			require.Equal(uint64(1), acc.GetSequence())
			require.NoError(ak.IncrementSequence(ctx, ak.GetAccount(ctx, addr)))
			require.Equal(uint64(2), ak.GetAccount(ctx, addr).GetSequence())
			for _, a := range ak.GetAllAccounts(ctx) {
				if a.GetAddress().Equals(addr) {
					require.Equal(uint64(2), a.GetSequence())
				}
			}

			stored, err := ak.Accounts.Get(ctx, addr)
			require.NoError(err)
			require.Equal(tc.apart, stored.GetSequence() == 0)
			has, err := ak.Sequences.Has(ctx, addr)
			require.NoError(err)
			require.Equal(tc.apart, has)

			ak.RemoveAccount(ctx, ak.GetAccount(ctx, addr))
			has, err = ak.Sequences.Has(ctx, addr)
			require.NoError(err)
			require.False(has)
		})
	}
}
