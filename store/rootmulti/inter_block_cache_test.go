package rootmulti_test

import (
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	dbm "github.com/cosmos/cosmos-db"
	"github.com/stretchr/testify/suite"

	"cosmossdk.io/log/v2"

	"github.com/cosmos/cosmos-sdk/store/v2/cache"
	"github.com/cosmos/cosmos-sdk/store/v2/iavl"
	"github.com/cosmos/cosmos-sdk/store/v2/mem"
	"github.com/cosmos/cosmos-sdk/store/v2/rootmulti"
	"github.com/cosmos/cosmos-sdk/store/v2/snapshots"
	snapshottypes "github.com/cosmos/cosmos-sdk/store/v2/snapshots/types"
	"github.com/cosmos/cosmos-sdk/store/v2/transient"
	"github.com/cosmos/cosmos-sdk/store/v2/types"
)

type countingUnwrapManager struct {
	*cache.CommitKVStoreCacheManager
	unwraps *atomic.Int32
}

func (m countingUnwrapManager) Unwrap(key types.StoreKey) types.CommitKVStore {
	m.unwraps.Add(1)
	return m.CommitKVStoreCacheManager.Unwrap(key)
}

var interBlockCaches = []struct {
	name     string
	newCache func(unwraps *atomic.Int32) types.MultiStorePersistentCache
}{
	{name: "none"},
	{
		name: "default",
		newCache: func(*atomic.Int32) types.MultiStorePersistentCache {
			return cache.NewCommitKVStoreCacheManager(cache.DefaultCommitKVStoreCacheSize)
		},
	},
	{
		name: "custom",
		newCache: func(unwraps *atomic.Int32) types.MultiStorePersistentCache {
			return countingUnwrapManager{cache.NewCommitKVStoreCacheManager(cache.DefaultCommitKVStoreCacheSize), unwraps}
		},
	},
}

type InterBlockCacheSuite struct {
	suite.Suite

	storeKey     *types.KVStoreKey
	transientKey *types.TransientStoreKey
	memKey       *types.MemoryStoreKey
	key          []byte
	newCache     func(unwraps *atomic.Int32) types.MultiStorePersistentCache
	unwraps      atomic.Int32
}

func TestInterBlockCacheSuite(t *testing.T) {
	suite.Run(t, new(InterBlockCacheSuite))
}

func (s *InterBlockCacheSuite) SetupTest() {
	s.storeKey = types.NewKVStoreKey("store")
	s.transientKey = types.NewTransientStoreKey("transient")
	s.memKey = types.NewMemoryStoreKey("memory")
	s.key = []byte("key")
	s.newCache = nil
}

// runWithCaches runs fn once per inter-block cache and fails if rootmulti unwrapped through the manager.
func (s *InterBlockCacheSuite) runWithCaches(name string, fn func(cached bool)) {
	for _, ibc := range interBlockCaches {
		s.Run(name+"cache="+ibc.name, func() {
			s.newCache = ibc.newCache
			s.unwraps.Store(0)
			fn(ibc.newCache != nil)
			s.Require().Zero(s.unwraps.Load(), "rootmulti must not unwrap through the cache manager")
		})
	}
}

func (s *InterBlockCacheSuite) newStore() *rootmulti.Store {
	store := rootmulti.NewStore(dbm.NewMemDB(), log.NewNopLogger())
	store.MountStoreWithDB(s.storeKey, types.StoreTypeIAVL, nil)
	store.MountStoreWithDB(s.transientKey, types.StoreTypeTransient, nil)
	store.MountStoreWithDB(s.memKey, types.StoreTypeMemory, nil)
	if s.newCache != nil {
		store.SetInterBlockCache(s.newCache(&s.unwraps))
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
		s.runWithCaches(tc.name+"/", func(cached bool) {
			store := s.newStore()
			tc.malleate(store)
			if cached {
				s.Require().IsType(&cache.CommitKVStoreCache{}, store.GetKVStore(s.storeKey))
			}
			s.Require().IsType(&iavl.Store{}, store.GetStore(s.storeKey))
			s.Require().Equal(tc.expected, s.get(store))
			s.Require().Equal(tc.queried, s.query(store))
		})
	}
}

// A reload racing these lookups is reliably caught only under -race.
// Stops at the name lookup: iavl.Store.Query still reads the live MutableTree during Commit.
func lookupStoreByName(store *rootmulti.Store, storeName string, stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		default:
		}
		store.GetStoreByName(storeName)
	}
}

func queryLatest(store *rootmulti.Store, stop <-chan struct{}, queries *atomic.Int64) error {
	for {
		select {
		case <-stop:
			return nil
		default:
		}
		// gRPC rejects queries until a version is committed or restored.
		if version := store.LastCommitID().Version; version > 0 {
			if _, err := store.CacheMultiStoreWithVersion(version); err != nil {
				return err
			}
			queries.Add(1)
		}
	}
}

func (s *InterBlockCacheSuite) TestQueryDuringReload() {
	testCases := []struct {
		name string
		// malleate runs before queries start, as a node loads its stores before serving gRPC.
		malleate func(store *rootmulti.Store)
		// reload replaces or removes stores while queries run.
		reload func(store *rootmulti.Store)
	}{
		{
			name: "commit removes a store deleted by an upgrade",
			malleate: func(store *rootmulti.Store) {
				s.commit(store, 1)
				upgrades := &types.StoreUpgrades{Deleted: []string{s.storeKey.Name()}}
				s.Require().NoError(store.LoadLatestVersionAndUpgrade(upgrades))
			},
			reload: func(store *rootmulti.Store) { store.Commit() },
		},
		{
			name:     "restore",
			malleate: func(*rootmulti.Store) {},
			reload: func(store *rootmulti.Store) {
				source := s.newStore()
				s.commit(source, 1)
				s.restore(source, store)
			},
		},
	}

	for _, tc := range testCases {
		s.runWithCaches(tc.name+"/", func(bool) {
			store := s.newStore()
			tc.malleate(store)

			var queries atomic.Int64
			stop := make(chan struct{})
			var lookups sync.WaitGroup
			stopQueries := sync.OnceFunc(func() {
				close(stop)
				lookups.Wait()
			})
			defer stopQueries()
			// A loop of name lookups alone keeps other synchronization from hiding the race.
			lookups.Go(func() { lookupStoreByName(store, s.storeKey.Name(), stop) })
			queryErr := make(chan error, 1)
			go func() { queryErr <- queryLatest(store, stop, &queries) }()
			queriedPast := func(n int64) func() bool {
				return func() bool { return queries.Load() > n || len(queryErr) > 0 }
			}

			if store.LastCommitID().Version > 0 {
				s.Require().Eventually(queriedPast(0), 10*time.Second, time.Millisecond, "no query ran before the reload")
			}
			tc.reload(store)
			s.Require().Eventually(queriedPast(queries.Load()), 10*time.Second, time.Millisecond, "no query ran after the reload")
			stopQueries()
			s.Require().NoError(<-queryErr)
		})
	}
}

func (s *InterBlockCacheSuite) TestOnlyIAVLStoresCached() {
	s.runWithCaches("", func(bool) {
		store := s.newStore()
		s.Require().IsType(&transient.Store{}, store.GetKVStore(s.transientKey))
		s.Require().IsType(&mem.Store{}, store.GetKVStore(s.memKey))

		store.GetKVStore(s.transientKey).Set(s.key, []byte{1})
		store.Commit()
		s.Require().Nil(store.GetKVStore(s.transientKey).Get(s.key))
	})
}

func (s *InterBlockCacheSuite) TestVersionOperationsReachIAVL() {
	testCases := []struct {
		name     string
		malleate func(store *rootmulti.Store)
		verify   func(store *rootmulti.Store)
	}{
		{
			name: "prune",
			malleate: func(store *rootmulti.Store) {
				s.commit(store, 1)
				s.commit(store, 2)
				s.commit(store, 3)
				s.Require().NoError(store.PruneStores(2))
			},
			verify: func(store *rootmulti.Store) {
				// IAVL deletes pruned versions asynchronously.
				s.Require().Eventually(func() bool {
					_, err := store.CacheMultiStoreWithVersion(2)
					return err != nil
				}, 10*time.Second, 10*time.Millisecond, "version 2 was not pruned")
				s.Require().Equal([]byte{3}, s.query(store))
			},
		},
		{
			name: "set initial version",
			malleate: func(store *rootmulti.Store) {
				s.Require().NoError(store.SetInitialVersion(5))
				s.commit(store, 1)
			},
			verify: func(store *rootmulti.Store) {
				s.Require().Equal(int64(5), store.LastCommitID().Version)
				s.Require().Equal([]byte{1}, s.query(store))
			},
		},
	}

	for _, tc := range testCases {
		s.runWithCaches(tc.name+"/", func(bool) {
			store := s.newStore()
			tc.malleate(store)
			tc.verify(store)
		})
	}
}

func (s *InterBlockCacheSuite) TestCommittedDeletionUnmountsStore() {
	s.runWithCaches("", func(bool) {
		store := s.newStore()
		s.commit(store, 1)
		upgrades := &types.StoreUpgrades{Deleted: []string{s.storeKey.Name()}}
		s.Require().NoError(store.LoadLatestVersionAndUpgrade(upgrades))
		store.Commit()
		s.Require().PanicsWithValue("store does not exist for key: store", func() { store.GetStore(s.storeKey) })
	})
}
