package query

import (
	"context"
	"errors"
	"fmt"
	"testing"

	db "github.com/cosmos/cosmos-db"
	"github.com/stretchr/testify/require"

	"cosmossdk.io/collections"
	"cosmossdk.io/core/store"
)

func TestCollectionPagination(t *testing.T) {
	sk, ctx := deps()
	sb := collections.NewSchemaBuilder(sk)
	m := collections.NewMap(sb, collections.NewPrefix(0), "_", collections.Uint64Key, collections.Uint64Value)
	dummyErr := errors.New("dummy error")

	for i := uint64(0); i < 300; i++ {
		require.NoError(t, m.Set(ctx, i, i))
	}

	createResults := func(from, to uint64) []collections.KeyValue[uint64, uint64] {
		var res []collections.KeyValue[uint64, uint64]
		if from <= to {
			for i := from; i <= to; i++ {
				res = append(res, collections.KeyValue[uint64, uint64]{
					Key:   i,
					Value: i,
				})
			}
		} else {
			for i := from; i >= to; i-- {
				res = append(res, collections.KeyValue[uint64, uint64]{
					Key:   i,
					Value: i,
				})
			}
		}
		return res
	}

	encodeKey := func(key uint64) []byte {
		b, err := encodeCollKey[uint64, uint64](m, key)
		require.NoError(t, err)
		return b
	}

	type test struct {
		req        *PageRequest
		expResp    *PageResponse
		filter     func(key, value uint64) (bool, error)
		expResults []collections.KeyValue[uint64, uint64]
		wantErr    error
	}

	tcs := map[string]test{
		"nil pagination": {
			req: nil,
			expResp: &PageResponse{
				NextKey: encodeKey(100),
				Total:   300,
			},
			expResults: createResults(0, 99),
		},
		"with key and limit": {
			req: &PageRequest{
				Key:   encodeKey(100),
				Limit: 149,
			},
			expResp: &PageResponse{
				NextKey: encodeKey(249),
			},
			expResults: createResults(100, 248),
		},
		"with reverse": {
			req: &PageRequest{
				Reverse: true,
			},
			expResp: &PageResponse{
				NextKey: encodeKey(199),
				Total:   300,
			},
			expResults: createResults(299, 200),
		},
		"with key and reverse": {
			req: &PageRequest{
				Key:     encodeKey(199),
				Reverse: true,
			},
			expResp: &PageResponse{
				NextKey: encodeKey(99),
			},
			expResults: createResults(199, 100),
		},
		"with offset and count total": {
			req: &PageRequest{
				Offset:     50,
				Limit:      100,
				CountTotal: true,
			},
			expResp: &PageResponse{
				NextKey: encodeKey(150),
				Total:   300,
			},
			expResults: createResults(50, 149),
		},
		"filtered no key": {
			req: &PageRequest{
				Limit: 3,
			},
			expResp: &PageResponse{
				NextKey: encodeKey(5),
			},
			filter: func(key, value uint64) (bool, error) {
				return key%2 == 0, nil
			},
			expResults: []collections.KeyValue[uint64, uint64]{
				{Key: 0, Value: 0},
				{Key: 2, Value: 2},
				{Key: 4, Value: 4},
			},
		},
		"filtered with key": {
			req: &PageRequest{
				Key:   encodeKey(2),
				Limit: 3,
			},
			expResp: &PageResponse{
				NextKey: encodeKey(8),
			},
			filter: func(key, value uint64) (bool, error) {
				return key%2 == 0, nil
			},
			expResults: []collections.KeyValue[uint64, uint64]{
				{Key: 2, Value: 2},
				{Key: 4, Value: 4},
				{Key: 6, Value: 6},
			},
		},
		"filtered with key and empty next key in response": {
			req: &PageRequest{
				Key: encodeKey(295),
			},
			expResp: &PageResponse{
				NextKey: nil,
			},
			filter: func(key, value uint64) (bool, error) {
				return key%5 == 0, nil
			},
			expResults: []collections.KeyValue[uint64, uint64]{
				{Key: 295, Value: 295},
			},
		},
		"filtered with offset": {
			req: &PageRequest{
				Offset:     3,
				Limit:      3,
				CountTotal: true,
			},
			expResp: &PageResponse{
				NextKey: encodeKey(12),
				Total:   150,
			},
			filter: func(key, value uint64) (bool, error) {
				return key%2 == 0, nil
			},
			expResults: []collections.KeyValue[uint64, uint64]{
				{Key: 6, Value: 6},
				{Key: 8, Value: 8},
				{Key: 10, Value: 10},
			},
		},
		"filtered no key with error": {
			req: &PageRequest{
				Limit: 3,
			},
			expResp: &PageResponse{
				NextKey: encodeKey(5),
			},
			filter: func(key, value uint64) (bool, error) {
				return false, dummyErr
			},
			wantErr: dummyErr,
		},
	}

	for name, tc := range tcs {
		t.Run(name, func(t *testing.T) {
			gotResults, gotResponse, err := CollectionFilteredPaginate(
				ctx,
				m,
				tc.req,
				tc.filter,
				func(key, value uint64) (collections.KeyValue[uint64, uint64], error) {
					return collections.KeyValue[uint64, uint64]{Key: key, Value: value}, nil
				},
			)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.expResults, gotResults)
			require.Equal(t, tc.expResp, gotResponse)
		})
	}
}

// Keys where one is a prefix of another. Reverse key pagination must not
// return the longer key again when the resume key is the shorter one.
func TestCollectionReverseKeyPaginationExtendingKeys(t *testing.T) {
	sk, ctx := deps()
	sb := collections.NewSchemaBuilder(sk)
	m := collections.NewMap(sb, collections.NewPrefix(0), "_", collections.StringKey, collections.StringValue)

	for _, key := range []string{"a", "a1", "b", "b2", "c", "c3", "d", "d4"} {
		require.NoError(t, m.Set(ctx, key, key))
	}

	cases := []struct {
		name   string
		filter func(key, value string) (bool, error)
		want   []string
	}{
		{
			name: "all",
			want: []string{"d4", "d", "c3", "c", "b2", "b", "a1", "a"},
		},
		{
			name: "reject shorter keys",
			filter: func(key, value string) (bool, error) {
				return len(key) > 1, nil
			},
			want: []string{"d4", "c3", "b2", "a1"},
		},
	}

	for _, countTotal := range []bool{false, true} {
		for pageSize := uint64(1); pageSize <= 8; pageSize++ {
			for _, tc := range cases {
				t.Run(fmt.Sprintf("%s/pageSize=%d/countTotal=%t", tc.name, pageSize, countTotal), func(t *testing.T) {
					got := collectReverseStringPages(t, ctx, m, pageSize, countTotal, tc.filter)
					require.Equal(t, tc.want, got)
				})
			}
		}
	}
}

// Addresses where one is a byte prefix of another, each holding denoms that
// extend one another. Reverse pagination under one address must return only
// that address's denoms, once each.
func TestCollectionReverseKeyPaginationPairPrefix(t *testing.T) {
	sk, ctx := deps()
	sb := collections.NewSchemaBuilder(sk)
	m := collections.NewMap(
		sb,
		collections.NewPrefix(0),
		"_",
		collections.PairKeyCodec(collections.BytesKey, collections.StringKey),
		collections.StringValue,
	)

	addrs := [][]byte{{0x01}, {0x01, 0x02}, {0x02}}
	denoms := []string{"atom", "btc", "btc9", "btc99", "eth", "ethx"}
	for _, addr := range addrs {
		for _, denom := range denoms {
			require.NoError(t, m.Set(ctx, collections.Join(addr, denom), denom))
		}
	}

	want := []string{"ethx", "eth", "btc99", "btc9", "btc", "atom"}
	for _, addr := range addrs {
		for pageSize := uint64(1); pageSize <= 7; pageSize++ {
			t.Run(fmt.Sprintf("0x%x/pageSize=%d", addr, pageSize), func(t *testing.T) {
				got := collectReversePairDenomPages(t, ctx, m, addr, pageSize)
				require.Equal(t, want, got)
			})
		}
	}
}

// A resume key that is not stored. Reverse pagination must return only the
// smaller keys, in reverse order, and not keys that extend the resume key.
func TestCollectionReverseKeyPaginationMissingResumeKey(t *testing.T) {
	sk, ctx := deps()
	sb := collections.NewSchemaBuilder(sk)
	m := collections.NewMap(sb, collections.NewPrefix(0), "_", collections.StringKey, collections.StringValue)

	// Same shape as the extending-keys set, with "c" itself absent.
	for _, key := range []string{"a", "a1", "b", "b2", "c3", "d", "d4"} {
		require.NoError(t, m.Set(ctx, key, key))
	}

	resume, err := encodeCollKey[string, string](m, "c")
	require.NoError(t, err)

	got, resp, err := CollectionFilteredPaginate(
		ctx,
		m,
		&PageRequest{
			Key:     resume,
			Limit:   10,
			Reverse: true,
		},
		nil,
		func(key, value string) (string, error) {
			return key, nil
		},
	)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, []string{"b2", "b", "a1", "a"}, got)
	require.Empty(t, resp.NextKey)
}

func collectReverseStringPages(
	t *testing.T,
	ctx context.Context,
	m collections.Map[string, string],
	pageSize uint64,
	countTotal bool,
	filter func(key, value string) (bool, error),
) []string {
	t.Helper()

	// A stuck next_key must fail the test instead of hanging.
	const maxPages = 16

	var (
		got []string
		key []byte
	)
	for page := 0; page < maxPages; page++ {
		results, resp, err := CollectionFilteredPaginate(
			ctx,
			m,
			&PageRequest{
				Key:        key,
				Limit:      pageSize,
				CountTotal: countTotal,
				Reverse:    true,
			},
			filter,
			func(key, value string) (string, error) {
				return key, nil
			},
		)
		require.NoError(t, err)
		require.NotNil(t, resp)
		got = append(got, results...)
		if len(resp.NextKey) == 0 {
			return got
		}
		key = resp.NextKey
	}

	t.Fatalf("reverse pagination did not finish within %d pages, got %v", maxPages, got)
	return nil
}

func collectReversePairDenomPages(
	t *testing.T,
	ctx context.Context,
	m collections.Map[collections.Pair[[]byte, string], string],
	addr []byte,
	pageSize uint64,
) []string {
	t.Helper()

	// A stuck next_key must fail the test instead of hanging.
	const maxPages = 16

	var (
		got []string
		key []byte
	)
	for page := 0; page < maxPages; page++ {
		results, resp, err := CollectionFilteredPaginate(
			ctx,
			m,
			&PageRequest{
				Key:     key,
				Limit:   pageSize,
				Reverse: true,
			},
			nil,
			func(pair collections.Pair[[]byte, string], _ string) (string, error) {
				require.Equal(t, addr, pair.K1())
				return pair.K2(), nil
			},
			WithCollectionPaginationPairPrefix[[]byte, string](addr),
		)
		require.NoError(t, err)
		require.NotNil(t, resp)
		got = append(got, results...)
		if len(resp.NextKey) == 0 {
			return got
		}
		key = resp.NextKey
	}

	t.Fatalf("reverse pagination did not finish within %d pages, got %v", maxPages, got)
	return nil
}

type testStore struct {
	db db.DB
}

func (t testStore) OpenKVStore(ctx context.Context) store.KVStore {
	return t
}

func (t testStore) Get(key []byte) ([]byte, error) {
	return t.db.Get(key)
}

func (t testStore) Has(key []byte) (bool, error) {
	return t.db.Has(key)
}

func (t testStore) Set(key, value []byte) error {
	return t.db.Set(key, value)
}

func (t testStore) Delete(key []byte) error {
	return t.db.Delete(key)
}

func (t testStore) Iterator(start, end []byte) (store.Iterator, error) {
	return t.db.Iterator(start, end)
}

func (t testStore) ReverseIterator(start, end []byte) (store.Iterator, error) {
	return t.db.ReverseIterator(start, end)
}

var _ store.KVStore = testStore{}

func deps() (store.KVStoreService, context.Context) {
	kv := db.NewMemDB()
	return &testStore{kv}, context.Background()
}
