package keeper_test

import (
	"cosmossdk.io/collections"

	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
	"github.com/cosmos/cosmos-sdk/x/auth/keeper"
	"github.com/cosmos/cosmos-sdk/x/auth/types"
)

func (suite *KeeperTestSuite) rekeyIndexEntries() []collections.Pair[sdk.AccAddress, sdk.AccAddress] {
	iter, err := suite.accountKeeper.Accounts.Indexes.Rekey.Iterate(suite.ctx, nil)
	suite.Require().NoError(err)
	keys, err := iter.Keys()
	suite.Require().NoError(err)
	return keys
}

func (suite *KeeperTestSuite) setPubKey(addr sdk.AccAddress, pk cryptotypes.PubKey) {
	acc := suite.accountKeeper.GetAccount(suite.ctx, addr)
	suite.Require().NoError(acc.SetPubKey(pk))
	suite.accountKeeper.SetAccount(suite.ctx, acc)
}

func (suite *KeeperTestSuite) TestRekeyIndex() {
	ctx, ak := suite.ctx, suite.accountKeeper
	origPk := secp256k1.GenPrivKey().PubKey()
	newPk := secp256k1.GenPrivKey().PubKey()
	addr := sdk.AccAddress(origPk.Address())
	newAddr := sdk.AccAddress(newPk.Address())

	// No pubkey, then the natural key: not indexed.
	ak.SetAccount(ctx, ak.NewAccountWithAddress(ctx, addr))
	suite.Require().Empty(suite.rekeyIndexEntries())
	suite.setPubKey(addr, origPk)
	suite.Require().Empty(suite.rekeyIndexEntries())

	// Rotating away indexes the new key's natural address.
	suite.setPubKey(addr, newPk)
	suite.Require().Equal([]collections.Pair[sdk.AccAddress, sdk.AccAddress]{collections.Join(newAddr, addr)}, suite.rekeyIndexEntries())

	// Rotating to another key replaces the entry.
	otherPk := secp256k1.GenPrivKey().PubKey()
	suite.setPubKey(addr, otherPk)
	suite.Require().Equal([]collections.Pair[sdk.AccAddress, sdk.AccAddress]{collections.Join(sdk.AccAddress(otherPk.Address()), addr)}, suite.rekeyIndexEntries())

	// Rotating back to the natural key removes it.
	suite.setPubKey(addr, origPk)
	suite.Require().Empty(suite.rekeyIndexEntries())

	// Clearing the key of a rekeyed account removes it.
	suite.setPubKey(addr, newPk)
	suite.Require().Len(suite.rekeyIndexEntries(), 1)
	suite.setPubKey(addr, nil)
	suite.Require().Empty(suite.rekeyIndexEntries())

	// Removing a rekeyed account removes it.
	suite.setPubKey(addr, newPk)
	suite.Require().Len(suite.rekeyIndexEntries(), 1)
	ak.RemoveAccount(ctx, ak.GetAccount(ctx, addr))
	suite.Require().Empty(suite.rekeyIndexEntries())

	// A module credential never hashes to its account's address but is not indexed.
	cred, err := types.NewModuleCredential("test", []byte("derivation"))
	suite.Require().NoError(err)
	credAcc, err := types.NewBaseAccountWithPubKey(cred)
	suite.Require().NoError(err)
	credAcc.Address = sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address()).String()
	ak.SetAccount(ctx, ak.NewAccount(ctx, credAcc))
	suite.Require().Empty(suite.rekeyIndexEntries())
}

func (suite *KeeperTestSuite) TestInitGenesisRekeyIndexAndRotationParams() {
	pk := secp256k1.GenPrivKey().PubKey()
	addr := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	accs, err := types.PackAccounts(types.GenesisAccounts{types.NewBaseAccount(addr, pk, 0, 0)})
	suite.Require().NoError(err)

	params := types.DefaultParams()
	params.PubKeyRotationCost = 0
	suite.accountKeeper.InitGenesis(suite.ctx, types.GenesisState{Params: params, Accounts: accs})

	suite.Require().Equal(types.DefaultPubKeyRotationCost, suite.accountKeeper.GetParams(suite.ctx).PubKeyRotationCost)
	suite.Require().Equal([]collections.Pair[sdk.AccAddress, sdk.AccAddress]{collections.Join(sdk.AccAddress(pk.Address()), addr)}, suite.rekeyIndexEntries())
}

func (suite *KeeperTestSuite) TestGRPCQueryRekeyedAccounts() {
	ctx, ak := suite.ctx, suite.accountKeeper
	pk := secp256k1.GenPrivKey().PubKey()
	natural := sdk.AccAddress(pk.Address())

	// The account at the key's natural address is not listed.
	ak.SetAccount(ctx, ak.NewAccount(ctx, types.NewBaseAccount(natural, pk, 0, 0)))
	var want []string
	for range 3 {
		addr := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
		ak.SetAccount(ctx, ak.NewAccount(ctx, types.NewBaseAccount(addr, pk, 0, 0)))
		want = append(want, addr.String())
	}
	// An account rekeyed to another key is not listed.
	other := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	ak.SetAccount(ctx, ak.NewAccount(ctx, types.NewBaseAccount(other, secp256k1.GenPrivKey().PubKey(), 0, 0)))

	res, err := suite.queryClient.RekeyedAccounts(ctx, &types.QueryRekeyedAccountsRequest{Address: natural.String()})
	suite.Require().NoError(err)
	suite.Require().ElementsMatch(want, res.Accounts)

	page1, err := suite.queryClient.RekeyedAccounts(ctx, &types.QueryRekeyedAccountsRequest{Address: natural.String(), Pagination: &query.PageRequest{Limit: 2, CountTotal: true}})
	suite.Require().NoError(err)
	suite.Require().Len(page1.Accounts, 2)
	suite.Require().Equal(uint64(3), page1.Pagination.Total)
	page2, err := suite.queryClient.RekeyedAccounts(ctx, &types.QueryRekeyedAccountsRequest{Address: natural.String(), Pagination: &query.PageRequest{Key: page1.Pagination.NextKey}})
	suite.Require().NoError(err)
	suite.Require().ElementsMatch(want, append(page1.Accounts, page2.Accounts...))

	res, err = suite.queryClient.RekeyedAccounts(ctx, &types.QueryRekeyedAccountsRequest{Address: other.String()})
	suite.Require().NoError(err)
	suite.Require().Empty(res.Accounts)

	_, err = suite.queryClient.RekeyedAccounts(ctx, &types.QueryRekeyedAccountsRequest{})
	suite.Require().ErrorContains(err, "address cannot be empty")
	_, err = suite.queryClient.RekeyedAccounts(ctx, &types.QueryRekeyedAccountsRequest{Address: "invalid"})
	suite.Require().Error(err)
}

func (suite *KeeperTestSuite) TestMigrate7to8() {
	ctx, ak := suite.ctx, suite.accountKeeper

	// v7 state: rotation params unset and an account whose stored pubkey does
	// not hash to its address, but no index entry.
	params := types.DefaultParams()
	params.PubKeyRotationEnabled, params.PubKeyRotationCost = true, 0
	suite.Require().NoError(ak.Params.Set(ctx, params))
	pk := secp256k1.GenPrivKey().PubKey()
	addr := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	ak.SetAccount(ctx, ak.NewAccount(ctx, types.NewBaseAccount(addr, pk, 0, 0)))
	suite.Require().NoError(ak.Accounts.Indexes.Rekey.Clear(ctx, nil))

	suite.Require().NoError(keeper.NewMigrator(ak, nil).Migrate7to8(ctx))

	suite.Require().Equal(types.DefaultParams(), ak.GetParams(ctx))
	res, err := suite.queryClient.RekeyedAccounts(ctx, &types.QueryRekeyedAccountsRequest{Address: sdk.AccAddress(pk.Address()).String()})
	suite.Require().NoError(err)
	suite.Require().Equal([]string{addr.String()}, res.Accounts)
}
