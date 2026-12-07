package cli

import (
	"bytes"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/testutil"
)

func TestWaitForTx(t *testing.T) {
	notFound := errors.New("tx (ABCD) not found")
	queryFailed := errors.New("connection refused")
	blockFailed := errors.New("node stopped")

	testCases := []struct {
		name       string
		queryErrs  []error // query error per block; nil means the tx was found, past the end means not found
		blockErr   error
		expErr     error
		expQueries int
	}{
		{"found after not found", []error{notFound, notFound, nil}, nil, nil, 3},
		{"never found", nil, nil, notFound, maxTxWaitBlocks},
		{"other query error returns immediately", []error{queryFailed}, nil, queryFailed, 1},
		{"block wait error returns immediately", nil, blockFailed, blockFailed, 0},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			queries, blocks := 0, 0
			waitForNextBlock := func() error {
				blocks++
				return tc.blockErr
			}
			queryTx := func() (testutil.BufferWriter, error) {
				queries++
				if queries > len(tc.queryErrs) {
					return nil, notFound
				}
				if err := tc.queryErrs[queries-1]; err != nil {
					return nil, err
				}
				return bytes.NewBufferString("{}"), nil
			}

			out, err := waitForTx(waitForNextBlock, queryTx)
			require.Equal(t, tc.expQueries, queries)
			require.Equal(t, max(tc.expQueries, 1), blocks)
			if tc.expErr != nil {
				require.ErrorIs(t, err, tc.expErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "{}", out.String())
		})
	}
}
