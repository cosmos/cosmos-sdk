package tx_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"cosmossdk.io/log/v2"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/codec/testutil"
	"github.com/cosmos/cosmos-sdk/std"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	"github.com/cosmos/cosmos-sdk/x/auth/tx"
)

// blockClient serves a single block with the given txs.
type blockClient struct {
	client.MockClient
	txs []cmttypes.Tx
}

func (c blockClient) Block(_ context.Context, height *int64) (*coretypes.ResultBlock, error) {
	return &coretypes.ResultBlock{Block: cmttypes.MakeBlock(*height, c.txs, nil, nil)}, nil
}

func TestGetBlockWithTxsPagination(t *testing.T) {
	interfaceRegistry := testutil.CodecOptions{}.NewInterfaceRegistry()
	std.RegisterInterfaces(interfaceRegistry)
	txConfig := tx.NewTxConfig(codec.NewProtoCodec(interfaceRegistry), tx.DefaultSignModes)

	memos := []string{"tx0", "tx1", "tx2"}
	blockTxs := make([]cmttypes.Tx, len(memos))
	for i, memo := range memos {
		builder := txConfig.NewTxBuilder()
		builder.SetMemo(memo)
		bz, err := txConfig.TxEncoder()(builder.GetTx())
		require.NoError(t, err)
		blockTxs[i] = bz
	}

	clientCtx := client.Context{}.WithTxConfig(txConfig).WithClient(blockClient{txs: blockTxs})
	srv := tx.NewTxServer(clientCtx, nil, interfaceRegistry)
	ctx := sdk.NewContext(nil, cmtproto.Header{Height: 1}, false, log.NewNopLogger())

	tests := []struct {
		name       string
		pagination *query.PageRequest
		want       []string
	}{
		{"no pagination", nil, []string{"tx0", "tx1", "tx2"}},
		{"explicit limit", &query.PageRequest{Limit: 2}, []string{"tx0", "tx1"}},
		{"offset without limit", &query.PageRequest{Offset: 1}, []string{"tx1", "tx2"}},
		{"count_total without limit", &query.PageRequest{CountTotal: true}, []string{"tx0", "tx1", "tx2"}},
		{"reverse", &query.PageRequest{Reverse: true}, []string{"tx2", "tx1", "tx0"}},
		{"reverse with limit", &query.PageRequest{Reverse: true, Limit: 2}, []string{"tx2", "tx1"}},
		{"reverse with offset", &query.PageRequest{Reverse: true, Offset: 1}, []string{"tx1", "tx0"}},
		{"reverse with offset and limit", &query.PageRequest{Reverse: true, Offset: 1, Limit: 1}, []string{"tx1"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := srv.GetBlockWithTxs(ctx, &txtypes.GetBlockWithTxsRequest{Height: 1, Pagination: tc.pagination})
			require.NoError(t, err)

			got := make([]string, len(res.Txs))
			for i, theTx := range res.Txs {
				got[i] = theTx.Body.Memo
			}
			require.Equal(t, tc.want, got)
			require.Equal(t, uint64(len(memos)), res.Pagination.Total)
		})
	}
}

// searchingNode is a node whose tx searches last until release is closed.
type searchingNode struct {
	client.MockClient
	searches *atomic.Int64
	release  chan struct{}
}

func (n searchingNode) TxSearch(context.Context, string, bool, *int, *int, string) (*coretypes.ResultTxSearch, error) {
	n.searches.Add(1)
	<-n.release
	return &coretypes.ResultTxSearch{}, nil
}

func TestGetTxsEventBoundsSearches(t *testing.T) {
	node := searchingNode{searches: new(atomic.Int64), release: make(chan struct{})}
	srv := tx.NewTxServer(client.Context{}.WithClient(node), nil, nil)
	search := func(query string) error {
		_, err := srv.GetTxsEvent(context.Background(), &txtypes.GetTxsEventRequest{Query: query})
		return err
	}

	// each query is asked twice, the second caller shares the first's search
	errs := make(chan error)
	for i := range tx.MaxTxSearches {
		for range 2 {
			go func() { errs <- search(fmt.Sprint("tx.height=", i)) }()
		}
	}
	require.Eventually(t, func() bool { return node.searches.Load() == tx.MaxTxSearches }, time.Second, time.Millisecond)
	require.Equal(t, codes.ResourceExhausted, status.Code(search("tx.height>0")))

	close(node.release)
	for range 2 * tx.MaxTxSearches {
		require.NoError(t, <-errs)
	}
	require.NoError(t, search("tx.height>0"))
}
