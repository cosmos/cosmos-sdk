package keeper

import (
	"context"
	"errors"

	"cosmossdk.io/collections"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// NewAccountWithAddress implements AccountKeeperI.
func (ak AccountKeeper) NewAccountWithAddress(ctx context.Context, addr sdk.AccAddress) sdk.AccountI {
	acc := ak.proto()
	err := acc.SetAddress(addr)
	if err != nil {
		panic(err)
	}

	return ak.NewAccount(ctx, acc)
}

// NewAccount sets the next account number to a given account interface
func (ak AccountKeeper) NewAccount(ctx context.Context, acc sdk.AccountI) sdk.AccountI {
	if err := acc.SetAccountNumber(ak.NextAccountNumber(ctx, acc)); err != nil {
		panic(err)
	}

	return acc
}

// HasAccount implements AccountKeeperI.
func (ak AccountKeeper) HasAccount(ctx context.Context, addr sdk.AccAddress) bool {
	has, _ := ak.Accounts.Has(ctx, addr)
	return has
}

// GetAccount implements AccountKeeperI.
func (ak AccountKeeper) GetAccount(ctx context.Context, addr sdk.AccAddress) sdk.AccountI {
	acc, err := ak.Accounts.Get(ctx, addr)
	if err != nil && !errors.Is(err, collections.ErrNotFound) {
		panic(err)
	}
	if acc != nil {
		ak.withSequence(ctx, acc)
	}
	return acc
}

// IncrementSequence advances acc's sequence. An account whose pubkey is over
// 256 bytes, such as an ML-DSA-65 one, keeps it in Sequences, so a tx doesn't
// rewrite the whole account; its sequence is the higher of the two, as
// SetAccount still writes the account's.
func (ak AccountKeeper) IncrementSequence(ctx context.Context, acc sdk.AccountI) error {
	seq := acc.GetSequence() + 1
	if hasLargePubKey(acc) {
		return ak.Sequences.Set(ctx, acc.GetAddress(), seq)
	}
	if err := acc.SetSequence(seq); err != nil {
		return err
	}
	ak.SetAccount(ctx, acc)
	return nil
}

func hasLargePubKey(acc sdk.AccountI) bool {
	pk := acc.GetPubKey()
	return pk != nil && len(pk.Bytes()) > 256
}

// withSequence gives acc the sequence IncrementSequence keeps in Sequences.
func (ak AccountKeeper) withSequence(ctx context.Context, acc sdk.AccountI) {
	if !hasLargePubKey(acc) {
		return
	}
	seq, err := ak.Sequences.Get(ctx, acc.GetAddress())
	if errors.Is(err, collections.ErrNotFound) {
		return
	}
	if err != nil {
		panic(err)
	}
	if seq > acc.GetSequence() {
		if err := acc.SetSequence(seq); err != nil {
			panic(err)
		}
	}
}

// GetAllAccounts returns all accounts in the accountKeeper.
func (ak AccountKeeper) GetAllAccounts(ctx context.Context) (accounts []sdk.AccountI) {
	ak.IterateAccounts(ctx, func(acc sdk.AccountI) (stop bool) {
		accounts = append(accounts, acc)
		return false
	})

	return accounts
}

// SetAccount implements AccountKeeperI.
func (ak AccountKeeper) SetAccount(ctx context.Context, acc sdk.AccountI) {
	err := ak.Accounts.Set(ctx, acc.GetAddress(), acc)
	if err != nil {
		panic(err)
	}
}

// RemoveAccount removes an account from the account mapper store.
// NOTE: this will cause supply invariant violation if called
func (ak AccountKeeper) RemoveAccount(ctx context.Context, acc sdk.AccountI) {
	err := ak.Accounts.Remove(ctx, acc.GetAddress())
	if err != nil {
		panic(err)
	}
	if hasLargePubKey(acc) {
		if err := ak.Sequences.Remove(ctx, acc.GetAddress()); err != nil {
			panic(err)
		}
	}
}

// IterateAccounts iterates over all the stored accounts and performs a callback function.
// Stops iteration when callback returns true.
func (ak AccountKeeper) IterateAccounts(ctx context.Context, cb func(account sdk.AccountI) (stop bool)) {
	err := ak.Accounts.Walk(ctx, nil, func(_ sdk.AccAddress, value sdk.AccountI) (bool, error) {
		ak.withSequence(ctx, value)
		return cb(value), nil
	})
	if err != nil {
		panic(err)
	}
}
