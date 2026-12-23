//go:build system_test

package systemtests

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/sjson"

	"github.com/cosmos/cosmos-sdk/tools/systemtests"
)

// TestVoteExtensionsEnabled runs a multi-validator chain with vote extensions
// enabled from height 2. The simapp ExtendVote handler puts the block time in
// the extension and VerifyVoteExtension rejects a zero time, so the chain only
// keeps producing blocks if ExtendVote runs on a context that carries the block
// time. If it does not, every extension is rejected, no block gets +2/3
// precommits and the chain halts.
func TestVoteExtensionsEnabled(t *testing.T) {
	const enableHeight = 2

	sut := systemtests.Sut
	sut.ResetChain(t)
	require.GreaterOrEqual(t, sut.NodesCount(), 2, "vote extensions need more than one validator")

	sut.ModifyGenesisJSON(t, func(genesis []byte) []byte {
		state, err := sjson.Set(string(genesis), "consensus.params.abci.vote_extensions_enable_height", strconv.Itoa(enableHeight))
		require.NoError(t, err)
		return []byte(state)
	})
	sut.StartChain(t)

	// blocks well past the enable height need extensions that every validator accepts
	sut.AwaitNBlocks(t, enableHeight+4)
	require.Greater(t, sut.CurrentHeight(), int64(enableHeight+2))
}
