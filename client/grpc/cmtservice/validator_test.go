package cmtservice

import (
	"context"
	"fmt"
	"testing"

	"github.com/cometbft/cometbft/crypto/ed25519"
	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/client"
	sdk "github.com/cosmos/cosmos-sdk/types"
	qtypes "github.com/cosmos/cosmos-sdk/types/query"
)

// validatorsNode pages a fixed validator set the way CometBFT's /validators
// endpoint does: page numbers start at 1 and per_page is capped at 100.
type validatorsNode struct {
	client.CometRPC

	height     int64
	validators []*cmttypes.Validator
}

func (n validatorsNode) Validators(_ context.Context, height *int64, pagePtr, perPagePtr *int) (*coretypes.ResultValidators, error) {
	if height != nil && *height != n.height {
		return nil, fmt.Errorf("unexpected height %d", *height)
	}

	perPage := *perPagePtr
	if perPage < 1 {
		perPage = 30
	} else if perPage > 100 {
		perPage = 100
	}

	total := len(n.validators)
	pages := (total + perPage - 1) / perPage
	page := *pagePtr
	if page < 1 || page > pages {
		return nil, fmt.Errorf("page should be within [1, %d] range, given %d", pages, page)
	}

	start := (page - 1) * perPage
	end := min(start+perPage, total)

	return &coretypes.ResultValidators{
		BlockHeight: n.height,
		Validators:  n.validators[start:end],
		Count:       end - start,
		Total:       total,
	}, nil
}

func (n validatorsNode) Status(context.Context) (*coretypes.ResultStatus, error) {
	return &coretypes.ResultStatus{SyncInfo: coretypes.SyncInfo{LatestBlockHeight: n.height}}, nil
}

func newValidatorsNode(n int) validatorsNode {
	vals := make([]*cmttypes.Validator, n)
	for i := range vals {
		vals[i] = cmttypes.NewValidator(ed25519.GenPrivKey().PubKey(), int64(i+1))
	}
	return validatorsNode{height: 10, validators: vals}
}

func TestGetLatestValidatorSetOffsetAndLimit(t *testing.T) {
	node := newValidatorsNode(250)
	srv := queryServer{clientCtx: client.Context{}.WithClient(node)}

	addrs := func(from, to int) []string {
		out := make([]string, 0, to-from)
		for _, v := range node.validators[from:to] {
			out = append(out, sdk.ConsAddress(v.Address).String())
		}
		return out
	}

	cases := []struct {
		name       string
		pagination *qtypes.PageRequest
		from, to   int
	}{
		{name: "no pagination", pagination: nil, from: 0, to: 100},
		{name: "offset aligned to limit", pagination: &qtypes.PageRequest{Offset: 100, Limit: 50}, from: 100, to: 150},
		{name: "offset not aligned to limit", pagination: &qtypes.PageRequest{Offset: 5, Limit: 10}, from: 5, to: 15},
		{name: "offset only", pagination: &qtypes.PageRequest{Offset: 150}, from: 150, to: 250},
		{name: "limit above cometbft page size", pagination: &qtypes.PageRequest{Limit: 200}, from: 0, to: 200},
		{name: "offset and limit above cometbft page size", pagination: &qtypes.PageRequest{Offset: 100, Limit: 150}, from: 100, to: 250},
		{name: "range crossing cometbft pages", pagination: &qtypes.PageRequest{Offset: 95, Limit: 10}, from: 95, to: 105},
		{name: "limit past the end", pagination: &qtypes.PageRequest{Offset: 240, Limit: 100}, from: 240, to: 250},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := srv.GetLatestValidatorSet(context.Background(), &GetLatestValidatorSetRequest{Pagination: tc.pagination})
			require.NoError(t, err)
			require.Equal(t, node.height, res.BlockHeight)
			require.Equal(t, uint64(250), res.Pagination.Total)

			got := make([]string, 0, len(res.Validators))
			for _, v := range res.Validators {
				got = append(got, v.Address)
			}
			require.Equal(t, addrs(tc.from, tc.to), got)
		})
	}
}

func TestGetValidatorSetByHeightOffsetAndLimit(t *testing.T) {
	node := newValidatorsNode(150)
	srv := queryServer{clientCtx: client.Context{}.WithClient(node)}

	res, err := srv.GetValidatorSetByHeight(context.Background(), &GetValidatorSetByHeightRequest{
		Height:     node.height,
		Pagination: &qtypes.PageRequest{Offset: 95, Limit: 10},
	})
	require.NoError(t, err)
	require.Equal(t, node.height, res.BlockHeight)
	require.Equal(t, uint64(150), res.Pagination.Total)
	require.Len(t, res.Validators, 10)
	for i, v := range res.Validators {
		require.Equal(t, sdk.ConsAddress(node.validators[95+i].Address).String(), v.Address)
	}
}
