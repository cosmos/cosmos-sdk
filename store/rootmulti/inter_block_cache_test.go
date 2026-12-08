package rootmulti_test

import (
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

type panickingUnwrapManager struct {
	*cache.CommitKVStoreCacheManager
}

func (panickingUnwrapManager) Unwrap(types.StoreKey) types.CommitKVStore {
	panic("rootmulti must not unwrap through the cache manager")
}

var interBlockCaches = []struct {
	name     string
	newCache func() types.MultiStorePersistentCache
}{
	{name: "none"},
	{
		name: "default",
		newCache: func() types.MultiStorePersistentCache {
			return cache.NewCommitKVStoreCacheManager(cache.DefaultCommitKVStoreCacheSize)
		},
	},
	{
		name: "custom",
		newCache: func() types.MultiStorePersistentCache {
			return panickingUnwrapManager{cache.NewCommitKVStoreCacheManager(cache.DefaultCommitKVStoreCacheSize)}
		},
	},
}

type InterBlockCacheSuite struct {
	suite.Suite

	storeKey *types.KVStoreKey
	key      []byte
	newCache func() types.MultiStorePersistentCache
}

func TestInterBlockCacheSuite(t *testing.T) {
	suite.Run(t, new(InterBlockCacheSuite))
}

func (s *InterBlockCacheSuite) SetupTest() {
	s.storeKey = types.NewKVStoreKey("store")
	s.key = []byte("key")
	s.newCache = nil
}

func (s *InterBlockCacheSuite) newStore() *rootmulti.Store {
	store := rootmulti.NewStore(dbm.NewMemDB(), log.NewNopLogger())
	store.MountStoreWithDB(s.storeKey, types.StoreTypeIAVL, nil)
	if s.newCache != nil {
		store.SetInterBlockCache(s.newCache())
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
				source := s.newStore()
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
		for _, ibc := range interBlockCaches {
			s.Run(tc.name+"/cache="+ibc.name, func() {
				s.newCache = ibc.newCache
				store := s.newStore()
				tc.malleate(store)
				if ibc.newCache != nil {
					s.Require().IsType(&cache.CommitKVStoreCache{}, store.GetKVStore(s.storeKey))
				}
				s.Require().Equal(tc.expected, s.get(store))
				s.Require().Equal(tc.queried, s.query(store))
			})
		}
	}
}

func (s *InterBlockCacheSuite) TestCommittedDeletionUnmountsStore() {
	for _, ibc := range interBlockCaches {
		s.Run("cache="+ibc.name, func() {
			s.newCache = ibc.newCache
			store := s.newStore()
			s.commit(store, 1)
			upgrades := &types.StoreUpgrades{Deleted: []string{s.storeKey.Name()}}
			s.Require().NoError(store.LoadLatestVersionAndUpgrade(upgrades))
			store.Commit()
			s.Require().PanicsWithValue("store does not exist for key: store", func() { store.GetStore(s.storeKey) })
		})
	}
}
