package rootmulti_test

import (
	"fmt"
	"io"
	"testing"

	dbm "github.com/cosmos/cosmos-db"
	"github.com/stretchr/testify/suite"

	"cosmossdk.io/log/v2"

	"github.com/cosmos/cosmos-sdk/store/v2/cache"
	"github.com/cosmos/cosmos-sdk/store/v2/rootmulti"
	"github.com/cosmos/cosmos-sdk/store/v2/snapshots"
	snapshottypes "github.com/cosmos/cosmos-sdk/store/v2/snapshots/types"
	"github.com/cosmos/cosmos-sdk/store/v2/types"
)

type InterBlockCacheSuite struct {
	suite.Suite

	storeKey *types.KVStoreKey
	key      []byte
}

func TestInterBlockCacheSuite(t *testing.T) {
	suite.Run(t, new(InterBlockCacheSuite))
}

func (s *InterBlockCacheSuite) SetupTest() {
	s.storeKey = types.NewKVStoreKey("store")
	s.key = []byte("key")
}

func (s *InterBlockCacheSuite) newStore(withCache bool) *rootmulti.Store {
	store := rootmulti.NewStore(dbm.NewMemDB(), log.NewNopLogger())
	store.MountStoreWithDB(s.storeKey, types.StoreTypeIAVL, nil)
	if withCache {
		store.SetInterBlockCache(cache.NewCommitKVStoreCacheManager(cache.DefaultCommitKVStoreCacheSize))
	}
	s.Require().NoError(store.LoadLatestVersion())
	return store
}

func (s *InterBlockCacheSuite) get(store *rootmulti.Store) []byte {
	return store.GetKVStore(s.storeKey).Get(s.key)
}

func (s *InterBlockCacheSuite) query(store *rootmulti.Store) []byte {
	branch, err := store.CacheMultiStoreWithVersion(store.LastCommitID().Version)
	s.Require().NoError(err)
	return branch.GetKVStore(s.storeKey).Get(s.key)
}

func (s *InterBlockCacheSuite) commit(store *rootmulti.Store, value byte) {
	store.GetKVStore(s.storeKey).Set(s.key, []byte{value})
	store.Commit()
}

func (s *InterBlockCacheSuite) restore(source, target *rootmulti.Store) {
	version := uint64(source.LastCommitID().Version)
	chunks := make(chan io.ReadCloser, 100)
	snapshotErr := make(chan error, 1)
	go func() {
		writer := snapshots.NewStreamWriter(chunks)
		defer writer.Close()
		snapshotErr <- source.Snapshot(version, writer)
	}()

	reader, err := snapshots.NewStreamReader(chunks)
	s.Require().NoError(err)
	_, err = target.Restore(version, snapshottypes.CurrentFormat, reader)
	s.Require().NoError(err)
	s.Require().NoError(<-snapshotErr)
	s.Require().Equal(source.LastCommitID(), target.LastCommitID())
}

func (s *InterBlockCacheSuite) TestReloadedStoresDropCachedValues() {
	testCases := []struct {
		name string
		// malleate fills the cache, then replaces the stores under it.
		malleate func(store *rootmulti.Store)
		expected []byte
		// queried is read from the last committed version, which skips the inter-block cache.
		queried []byte
	}{
		{
			name: "restore",
			malleate: func(store *rootmulti.Store) {
				source := s.newStore(false)
				s.commit(source, 1)
				// A read of the still empty store caches the key as missing.
				s.Require().Nil(s.get(store))
				s.restore(source, store)
			},
			expected: []byte{1},
			queried:  []byte{1},
		},
		{
			name: "rollback",
			malleate: func(store *rootmulti.Store) {
				s.commit(store, 1)
				s.commit(store, 2)
				s.Require().NoError(store.RollbackToVersion(1))
			},
			expected: []byte{1},
			queried:  []byte{1},
		},
		{
			name: "load an older version",
			malleate: func(store *rootmulti.Store) {
				s.commit(store, 1)
				s.commit(store, 2)
				s.Require().NoError(store.LoadVersion(1))
			},
			expected: []byte{1},
			queried:  []byte{1},
		},
		{
			name: "failed load keeps the current stores",
			malleate: func(store *rootmulti.Store) {
				s.commit(store, 1)
				s.Require().Equal([]byte{1}, s.get(store))
				before := store.GetStore(s.storeKey)
				// A store mounted after the first load has no version yet, so the
				// reload fails while loading stores.
				store.MountStoreWithDB(types.NewKVStoreKey("other"), types.StoreTypeIAVL, nil)
				s.Require().Error(store.LoadLatestVersion())
				s.Require().Same(before, store.GetStore(s.storeKey))
			},
			expected: []byte{1},
			queried:  []byte{1},
		},
		{
			name: "upgrade deletes the store",
			malleate: func(store *rootmulti.Store) {
				s.commit(store, 1)
				upgrades := &types.StoreUpgrades{Deleted: []string{s.storeKey.Name()}}
				s.Require().NoError(store.LoadLatestVersionAndUpgrade(upgrades))
			},
			expected: nil,
			// The deletion is committed with the next block.
			queried: []byte{1},
		},
	}

	for _, tc := range testCases {
		for _, withCache := range []bool{false, true} {
			s.Run(fmt.Sprintf("%s/cache=%t", tc.name, withCache), func() {
				store := s.newStore(withCache)
				tc.malleate(store)
				s.Require().Equal(tc.expected, s.get(store))
				s.Require().Equal(tc.queried, s.query(store))
			})
		}
	}
}
