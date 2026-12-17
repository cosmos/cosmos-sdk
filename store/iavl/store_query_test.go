package iavl

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/iavl"
	"github.com/stretchr/testify/suite"

	"cosmossdk.io/log/v2"

	"github.com/cosmos/cosmos-sdk/store/v2/internal/kv"
	"github.com/cosmos/cosmos-sdk/store/v2/types"
)

const (
	emptyVersion  = int64(1)
	firstVersion  = int64(2)
	latestVersion = int64(3)
)

type QueryTestSuite struct {
	suite.Suite

	disableFastNode bool

	db    dbm.DB
	store *Store
	roots map[int64][]byte
}

func TestQueryTestSuite(t *testing.T) {
	suite.Run(t, &QueryTestSuite{})
	suite.Run(t, &QueryTestSuite{disableFastNode: true})
}

// SetupTest saves three versions and leaves unsaved writes in the working
// tree, as BaseApp does between FinalizeBlock and Commit.
func (s *QueryTestSuite) SetupTest() {
	s.db = dbm.NewMemDB()
	s.store = s.loadStore(s.db, 0)
	s.roots = make(map[int64][]byte)

	s.commit()

	s.store.Set([]byte("key1"), []byte("first"))
	s.store.Set([]byte("key2"), []byte("first"))
	s.store.Set([]byte("other"), []byte("first"))
	s.store.Set([]byte{0xFF, 0x01}, []byte("first"))
	s.commit()

	s.store.Set([]byte("key1"), []byte("latest"))
	s.store.Delete([]byte("key2"))
	s.store.Set([]byte("key3"), []byte("latest"))
	s.Require().Equal(latestVersion, s.commit())

	s.store.Set([]byte("key1"), []byte("unsaved"))
	s.store.Delete([]byte("key3"))
	s.store.Set([]byte("key4"), []byte("unsaved"))
}

func (s *QueryTestSuite) loadStore(db dbm.DB, version int64) *Store {
	store, err := LoadStore(db, log.NewNopLogger(), types.NewKVStoreKey("test"), types.CommitID{Version: version}, cacheSize, s.disableFastNode)
	s.Require().NoError(err)
	return store.(*Store)
}

func (s *QueryTestSuite) commit() int64 {
	cid := s.store.Commit()
	s.roots[cid.Version] = cid.Hash
	return cid.Version
}

func (s *QueryTestSuite) pairs(keyValues ...string) []byte {
	var p kv.Pairs
	for i := 0; i < len(keyValues); i += 2 {
		p.Pairs = append(p.Pairs, kv.Pair{Key: []byte(keyValues[i]), Value: []byte(keyValues[i+1])})
	}
	bz, err := p.Marshal()
	s.Require().NoError(err)
	return bz
}

type failingDB struct {
	dbm.DB

	getErr error
}

func (db *failingDB) Get(key []byte) ([]byte, error) {
	if db.getErr != nil {
		return nil, db.getErr
	}
	return db.DB.Get(key)
}

// pruneAfterCheckTree prunes a version right after reporting it exists, as a background pruner can between Query's check and its read.
type pruneAfterCheckTree struct {
	Tree
}

func (t *pruneAfterCheckTree) VersionExists(version int64) bool {
	exists := t.Tree.VersionExists(version)
	if exists {
		if err := t.DeleteVersionsTo(version); err != nil {
			panic(err)
		}
	}
	return exists
}

type reusingDB struct {
	dbm.DB
}

func (db *reusingDB) Iterator(start, end []byte) (dbm.Iterator, error) {
	it, err := db.DB.Iterator(start, end)
	if err != nil {
		return nil, err
	}
	return &reusingIterator{Iterator: it}, nil
}

func (db *reusingDB) ReverseIterator(start, end []byte) (dbm.Iterator, error) {
	it, err := db.DB.ReverseIterator(start, end)
	if err != nil {
		return nil, err
	}
	return &reusingIterator{Iterator: it}, nil
}

// reusingIterator hands out one key and one value buffer and scribbles over them on Next, as disk-backed iterators may.
type reusingIterator struct {
	dbm.Iterator

	key, value []byte
}

func (it *reusingIterator) Key() []byte {
	it.key = append(it.key[:0], it.Iterator.Key()...)
	return it.key
}

func (it *reusingIterator) Value() []byte {
	it.value = append(it.value[:0], it.Iterator.Value()...)
	return it.value
}

func (it *reusingIterator) Next() {
	for _, buf := range [][]byte{it.key, it.value} {
		for i := range buf {
			buf[i] = 'X'
		}
	}
	it.Iterator.Next()
}

type queryTestCase struct {
	name      string
	req       types.RequestQuery
	expHeight int64
	expValue  []byte
	expLog    string
	expErr    error
}

func (s *QueryTestSuite) testCases() []queryTestCase {
	firstPairs := s.pairs("key1", "first", "key2", "first")
	latestPairs := s.pairs("key1", "latest", "key3", "latest")

	return []queryTestCase{
		{
			name:      "key at an empty version",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key1"), Height: emptyVersion},
			expHeight: emptyVersion,
		},
		{
			name:      "key at an older version",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key1"), Height: firstVersion},
			expHeight: firstVersion,
			expValue:  []byte("first"),
		},
		{
			name:      "key removed by a later version",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key2"), Height: firstVersion},
			expHeight: firstVersion,
			expValue:  []byte("first"),
		},
		{
			name:      "key added by a later version",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key3"), Height: firstVersion},
			expHeight: firstVersion,
		},
		{
			name:      "key at the latest version",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key1"), Height: latestVersion},
			expHeight: latestVersion,
			expValue:  []byte("latest"),
		},
		{
			name:      "key with an unsaved removal",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key3"), Height: latestVersion},
			expHeight: latestVersion,
			expValue:  []byte("latest"),
		},
		{
			name:      "key with an unsaved addition",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key4"), Height: latestVersion},
			expHeight: latestVersion,
		},
		{
			name:      "key at height zero reads the version before the latest",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key1")},
			expHeight: firstVersion,
			expValue:  []byte("first"),
		},
		{
			name:      "key at a version not saved yet",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key1"), Height: latestVersion + 1},
			expHeight: latestVersion + 1,
			expLog:    iavl.ErrVersionDoesNotExist.Error(),
		},
		{
			name:      "existence proof at an older version",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key2"), Height: firstVersion, Prove: true},
			expHeight: firstVersion,
			expValue:  []byte("first"),
		},
		{
			name:      "existence proof at the latest version",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key3"), Height: latestVersion, Prove: true},
			expHeight: latestVersion,
			expValue:  []byte("latest"),
		},
		{
			name:      "absence proof at the latest version",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key4"), Height: latestVersion, Prove: true},
			expHeight: latestVersion,
		},
		{
			name:      "subspace at the latest version",
			req:       types.RequestQuery{Path: "/subspace", Data: []byte("key"), Height: latestVersion},
			expHeight: latestVersion,
			expValue:  latestPairs,
		},
		{
			name:      "subspace at an empty version",
			req:       types.RequestQuery{Path: "/subspace", Data: []byte("key"), Height: emptyVersion},
			expHeight: emptyVersion,
			expValue:  s.pairs(),
		},
		{
			name:      "subspace at an older version",
			req:       types.RequestQuery{Path: "/subspace", Data: []byte("key"), Height: firstVersion},
			expHeight: firstVersion,
			expValue:  firstPairs,
		},
		{
			name:      "subspace at a version not saved yet",
			req:       types.RequestQuery{Path: "/subspace", Data: []byte("key"), Height: latestVersion + 1},
			expHeight: latestVersion + 1,
			expLog:    iavl.ErrVersionDoesNotExist.Error(),
		},
		{
			name:      "subspace at height zero reads the version before the latest",
			req:       types.RequestQuery{Path: "/subspace", Data: []byte("key")},
			expHeight: firstVersion,
			expValue:  firstPairs,
		},
		{
			name:      "subspace with no end key",
			req:       types.RequestQuery{Path: "/subspace", Data: []byte{0xFF}, Height: latestVersion},
			expHeight: latestVersion,
			expValue:  s.pairs("\xff\x01", "first"),
		},
		{
			name:      "subspace with no match",
			req:       types.RequestQuery{Path: "/subspace", Data: []byte("none"), Height: latestVersion},
			expHeight: latestVersion,
			expValue:  s.pairs(),
		},
		{
			name:   "empty data",
			req:    types.RequestQuery{Path: "/key", Height: latestVersion},
			expErr: types.ErrTxDecode,
		},
		{
			name:   "unknown path",
			req:    types.RequestQuery{Path: "/unknown", Data: []byte("key1"), Height: latestVersion},
			expErr: types.ErrUnknownRequest,
		},
	}
}

// checkQuery returns an error instead of failing so reader goroutines can use it.
func (s *QueryTestSuite) checkQuery(tc queryTestCase) error {
	req := tc.req
	res, err := s.store.Query(&req)
	if tc.expErr != nil {
		if !errors.Is(err, tc.expErr) {
			return fmt.Errorf("got error %q, want %w", fmt.Sprint(err), tc.expErr)
		}
		return nil
	}
	if err != nil {
		return err
	}
	sameValue := (res.Value == nil) == (tc.expValue == nil) && string(res.Value) == string(tc.expValue)
	if res.Height != tc.expHeight || !sameValue || res.Log != tc.expLog {
		return fmt.Errorf("got height %d value %q log %q, want height %d value %q log %q",
			res.Height, res.Value, res.Log, tc.expHeight, tc.expValue, tc.expLog)
	}
	if !tc.req.Prove {
		return nil
	}

	if res.ProofOps == nil || len(res.ProofOps.Ops) != 1 {
		return fmt.Errorf("got proof ops %v, want one", res.ProofOps)
	}
	op, err := types.CommitmentOpDecoder(res.ProofOps.Ops[0])
	if err != nil {
		return err
	}
	var args [][]byte
	if res.Value != nil {
		args = [][]byte{res.Value}
	}
	roots, err := op.Run(args)
	if err != nil {
		return err
	}
	if string(roots[0]) != string(s.roots[res.Height]) {
		return fmt.Errorf("proof root %X, want %X of version %d", roots[0], s.roots[res.Height], res.Height)
	}
	return nil
}

func (s *QueryTestSuite) runQueries(testCases []queryTestCase) {
	for _, tc := range testCases {
		s.Run(tc.name, func() {
			s.Require().NoError(s.checkQuery(tc))
		})
	}
}

func (s *QueryTestSuite) TestQuery() {
	s.runQueries(s.testCases())
}

func (s *QueryTestSuite) TestQueryBeforeFirstCommit() {
	s.store = s.loadStore(dbm.NewMemDB(), 0)
	s.store.Set([]byte("key1"), []byte("unsaved"))

	s.runQueries([]queryTestCase{
		{
			name:   "key",
			req:    types.RequestQuery{Path: "/key", Data: []byte("key1")},
			expLog: iavl.ErrVersionDoesNotExist.Error(),
		},
		{
			name:   "subspace",
			req:    types.RequestQuery{Path: "/subspace", Data: []byte("key")},
			expLog: iavl.ErrVersionDoesNotExist.Error(),
		},
	})
}

func (s *QueryTestSuite) TestQueryPinnedVersion() {
	pinned, err := s.store.GetImmutable(firstVersion)
	s.Require().NoError(err)
	s.store = pinned

	s.runQueries([]queryTestCase{
		{
			name:      "key at the pinned version",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key2"), Height: firstVersion},
			expHeight: firstVersion,
			expValue:  []byte("first"),
		},
		{
			name:      "key at height zero",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key2")},
			expHeight: firstVersion,
			expValue:  []byte("first"),
		},
		{
			name:      "key at another version",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key2"), Height: latestVersion},
			expHeight: latestVersion,
			expLog:    iavl.ErrVersionDoesNotExist.Error(),
		},
		{
			name:      "subspace at the pinned version",
			req:       types.RequestQuery{Path: "/subspace", Data: []byte("key"), Height: firstVersion},
			expHeight: firstVersion,
			expValue:  s.pairs("key1", "first", "key2", "first"),
		},
		{
			name:      "subspace at another version",
			req:       types.RequestQuery{Path: "/subspace", Data: []byte("key"), Height: latestVersion},
			expHeight: latestVersion,
			expLog:    iavl.ErrVersionDoesNotExist.Error(),
		},
	})
}

// loadStoreSyncPruning reopens s.db with pruning in the caller, so a pruned version is gone when DeleteVersionsTo returns.
func (s *QueryTestSuite) loadStoreSyncPruning() {
	store, err := LoadStoreWithOpts(s.db, log.NewNopLogger(), types.NewKVStoreKey("test"), types.CommitID{Version: latestVersion}, 0, cacheSize, s.disableFastNode, iavl.AsyncPruningOption(false))
	s.Require().NoError(err)
	s.store = store.(*Store)
}

func (s *QueryTestSuite) TestQueryPrunedVersion() {
	s.loadStoreSyncPruning()
	s.Require().NoError(s.store.DeleteVersionsTo(emptyVersion))

	s.runQueries([]queryTestCase{
		{
			name:      "key",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key1"), Height: emptyVersion},
			expHeight: emptyVersion,
			expLog:    iavl.ErrVersionDoesNotExist.Error(),
		},
		{
			name:      "subspace",
			req:       types.RequestQuery{Path: "/subspace", Data: []byte("key"), Height: emptyVersion},
			expHeight: emptyVersion,
			expLog:    iavl.ErrVersionDoesNotExist.Error(),
		},
		{
			name:      "key at a kept version",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key2"), Height: firstVersion},
			expHeight: firstVersion,
			expValue:  []byte("first"),
		},
	})
}

func (s *QueryTestSuite) TestQueryPrunedAfterVersionCheck() {
	for _, tc := range []queryTestCase{
		{
			name:      "key",
			req:       types.RequestQuery{Path: "/key", Data: []byte("key2"), Height: firstVersion},
			expHeight: firstVersion,
			expLog:    iavl.ErrVersionDoesNotExist.Error(),
		},
		{
			name:      "subspace",
			req:       types.RequestQuery{Path: "/subspace", Data: []byte("key"), Height: firstVersion},
			expHeight: firstVersion,
			expLog:    iavl.ErrVersionDoesNotExist.Error(),
		},
	} {
		s.Run(tc.name, func() {
			// Each case prunes its version for good, so it starts from fresh state.
			s.SetupTest()
			s.loadStoreSyncPruning()
			s.store.tree = &pruneAfterCheckTree{Tree: s.store.tree}
			s.Require().NoError(s.checkQuery(tc))
		})
	}
}

func (s *QueryTestSuite) TestQuerySubspaceFromReusedBuffers() {
	if s.disableFastNode {
		s.T().Skip("only the fast index iterates the DB directly")
	}
	s.store = s.loadStore(&reusingDB{DB: dbm.NewMemDB()}, 0)
	s.store.Set([]byte("key1"), []byte("first"))
	s.store.Set([]byte("key2"), []byte("second"))
	version := s.commit()

	s.runQueries([]queryTestCase{
		{
			name:      "subspace at the latest version",
			req:       types.RequestQuery{Path: "/subspace", Data: []byte("key"), Height: version},
			expHeight: version,
			expValue:  s.pairs("key1", "first", "key2", "second"),
		},
	})
}

func (s *QueryTestSuite) TestQueryReadError() {
	db := &failingDB{DB: dbm.NewMemDB()}
	s.store = s.loadStore(db, 0)
	s.store.Set([]byte("key1"), []byte("first"))
	version := s.commit()
	// iavl may serve its newest saved versions from memory; query one old enough to need the DB.
	s.commit()
	s.commit()
	db.getErr = errors.New("read failed")

	s.runQueries([]queryTestCase{
		{
			name:   "key",
			req:    types.RequestQuery{Path: "/key", Data: []byte("key1"), Height: version},
			expErr: db.getErr,
		},
		{
			name:   "subspace",
			req:    types.RequestQuery{Path: "/subspace", Data: []byte("key"), Height: version},
			expErr: db.getErr,
		},
	})
}

func (s *QueryTestSuite) TestQueryDuringCommit() {
	const commits = 200

	var (
		wg sync.WaitGroup
		// iavl's Set clears child pointers on saved nodes that versioned readers share,
		// so readers pause for the writes and run only alongside Commit.
		writing   sync.RWMutex
		committed atomic.Int64
		done      = make(chan struct{})
		errs      = make(chan error, 64)
	)
	// iavl reads the newest version from fast storage, which SaveVersion rewrites before
	// it bumps the version, so the versions with fixed expectations must not be the newest.
	committed.Store(s.commit())
	report := func(err error) {
		select {
		case errs <- err:
		default:
		}
	}
	read := func(check func() error) {
		wg.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
				}
				writing.RLock()
				err := check()
				writing.RUnlock()
				if err != nil {
					report(err)
					return
				}
			}
		})
	}

	for _, tc := range s.testCases() {
		// Height zero and versions above the latest follow the writer's commits.
		if tc.req.Height == 0 || tc.req.Height > latestVersion {
			continue
		}
		read(func() error {
			if err := s.checkQuery(tc); err != nil {
				return fmt.Errorf("%s: %w", tc.name, err)
			}
			return nil
		})
	}

	// BaseApp fills a zero height with the last committed height. What a read of the
	// latest version returns while the next one is being saved is up to iavl.
	for _, path := range []string{"/key", "/subspace"} {
		read(func() error {
			height := committed.Load()
			res, err := s.store.Query(&types.RequestQuery{Path: path, Data: []byte("key"), Height: height})
			if err != nil {
				return fmt.Errorf("%s at the last committed version: %w", path, err)
			}
			if res.Height != height || res.Log != "" {
				return fmt.Errorf("%s at the last committed version %d: got height %d log %q", path, height, res.Height, res.Log)
			}
			return nil
		})
	}

	for i := range commits {
		writing.Lock()
		s.store.Set([]byte("key1"), fmt.Appendf(nil, "commit%d", i))
		s.store.Set(fmt.Appendf(nil, "key5-%d", i), []byte("added"))
		if i > 0 {
			s.store.Delete(fmt.Appendf(nil, "key5-%d", i-1))
		}
		writing.Unlock()
		committed.Store(s.store.Commit().Version)
	}
	close(done)
	wg.Wait()

	close(errs)
	for err := range errs {
		s.Require().NoError(err)
	}
}
