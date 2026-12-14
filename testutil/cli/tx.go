package cli

import (
	"fmt"
	"strings"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/testutil"
	"github.com/cosmos/cosmos-sdk/testutil/network"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authcli "github.com/cosmos/cosmos-sdk/x/auth/client/cli"
)

// maxTxWaitBlocks bounds how many blocks GetTxResponse waits for a transaction
// to be committed and indexed.
const maxTxWaitBlocks = 10

// CheckTxCode verifies that the transaction result returns a specific code.
// It waits until the transaction is committed and indexed, then checks its code.
func CheckTxCode(network *network.Network, clientCtx client.Context, txHash string, expectedCode uint32) error {
	response, err := GetTxResponse(network, clientCtx, txHash)
	if err != nil {
		return err
	}

	if response.Code != expectedCode {
		return fmt.Errorf("expected code %d, got %d", expectedCode, response.Code)
	}

	return nil
}

// GetTxResponse returns the response of a transaction from its hash.
// A transaction broadcast in sync mode is not guaranteed to land in the next
// block, so it waits block by block until the transaction can be queried, up
// to maxTxWaitBlocks blocks.
func GetTxResponse(network *network.Network, clientCtx client.Context, txHash string) (sdk.TxResponse, error) {
	out, err := waitForTx(network.WaitForNextBlock, func() (testutil.BufferWriter, error) {
		cmd := authcli.QueryTxCmd()
		return ExecTestCLICmd(clientCtx, cmd, []string{txHash, fmt.Sprintf("--%s=json", flags.FlagOutput)})
	})
	if err != nil {
		return sdk.TxResponse{}, fmt.Errorf("tx %s: %w", txHash, err)
	}

	var response sdk.TxResponse
	if err := clientCtx.Codec.UnmarshalJSON(out.Bytes(), &response); err != nil {
		return sdk.TxResponse{}, err
	}

	return response, nil
}

// waitForTx calls waitForNextBlock and then queryTx until queryTx succeeds,
// up to maxTxWaitBlocks times. Only a "not found" query error is retried.
func waitForTx(waitForNextBlock func() error, queryTx func() (testutil.BufferWriter, error)) (testutil.BufferWriter, error) {
	var queryErr error
	for range maxTxWaitBlocks {
		if err := waitForNextBlock(); err != nil {
			return nil, fmt.Errorf("failed to wait for next block: %w", err)
		}

		out, err := queryTx()
		if err == nil {
			return out, nil
		}

		// CometBFT reports a tx that is not yet committed and indexed as "not found".
		if !strings.Contains(err.Error(), "not found") {
			return nil, err
		}
		queryErr = err
	}

	return nil, fmt.Errorf("not committed after %d blocks: %w", maxTxWaitBlocks, queryErr)
}
